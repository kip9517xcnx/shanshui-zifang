package wallet

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"
)

func TestMarketEstimatesOverRoute(t *testing.T) {
	now := time.Now().Unix()
	const unknown = "0x0000000000000000000000000000000000000011"
	const other = "0x0000000000000000000000000000000000000022"
	eth := networks[0]
	eth.Assets = append(slices.Clone(eth.Assets), Asset{Symbol: "USDT", Contract: unknown, Decimals: 6}, Asset{Symbol: "BIG", Contract: other, Decimals: 18})
	custom := CustomNetwork{Name: "Ethereum", Native: "ETH", ChainID: 42161}.network()
	custom.Assets = append(custom.Assets, Asset{Symbol: "USDT", Contract: unknown, Decimals: 18})
	bsc := networks[6]
	ids := marketIDs([]Network{eth, bsc, custom, networks[3], networks[2], networks[1]})
	wantIDs := []string{tetherMarket, "1:" + unknown, "1:" + other, "42161:" + nativeAddress, "42161:" + unknown, "56:" + bscUSDT.key(), "coingecko:binancecoin", "coingecko:ethereum", "coingecko:tron"}
	if len(marketIDs([]Network{networks[3], networks[5]})) != 0 || !slices.Equal(ids, wantIDs) {
		t.Fatal("unexpected markets in price request", ids)
	}
	if marketID(custom, custom.native()) == marketID(eth, eth.native()) || marketID(custom, custom.Assets[1]) == marketID(eth, eth.Assets[2]) {
		t.Fatal("identity depends on a user label")
	}
	var fxMissing, spotDown, hold atomic.Bool
	started := make(chan struct{}, 2)
	release := make(chan struct{})
	var calls atomic.Int32
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if hold.Load() {
			started <- struct{}{}
			select {
			case <-release:
			case <-r.Context().Done():
				return
			}
		}
		if r.Method != "GET" || r.ContentLength > 0 || r.Header.Get("Cookie") != "" {
			t.Error("unexpected market request data")
		}
		switch r.Host {
		case "data-api.binance.vision":
			if r.URL.Path != "/api/v3/ticker/24hr" || r.URL.Query().Get("symbols") != "[\"BNBUSDT\",\"ETHUSDT\",\"TRXUSDT\"]" || len(r.URL.Query()) != 2 {
				t.Errorf("unexpected spot query: %s", r.URL)
			}
			if spotDown.Load() {
				http.Error(w, "unavailable", 503)
				return
			}
			emit(w, []map[string]any{{"symbol": "ETHUSDT", "lastPrice": "3000", "closeTime": now * 1000}})
		case "coins.llama.fi":
			if r.URL.Path != "/prices/current/"+strings.Join(ids, ",") || r.URL.RawQuery != "" {
				t.Errorf("unexpected reference query: %s", r.URL)
			}
			coin := func(p float64, at int64, conf float64) map[string]any {
				return map[string]any{"price": p, "timestamp": at, "confidence": conf}
			}
			fxAt := now
			if fxMissing.Load() {
				fxAt -= 3600
			}
			emit(w, map[string]any{"coins": map[string]any{
				tetherMarket: coin(.998, fxAt, 1), "coingecko:ethereum": coin(2900, now, 1),
				"1:" + unknown: coin(1, now, .1), "1:" + other: coin(1.25, now, .99),
				marketID(custom, custom.native()): coin(2, now, .99), marketID(custom, custom.Assets[1]): coin(.971, now, .99),
				marketID(bsc, bscUSDT): coin(.95, now, .99), "coingecko:tron": coin(.25, now-3600, 1),
			}})
		default:
			t.Errorf("unexpected host: %s", r.Host)
		}
	}))
	defer srv.Close()
	endpoint, _ := url.Parse(srv.URL)
	mgr, stop := testRoute(t, func(dest string) (net.Conn, error) {
		if dest != "coins.llama.fi:443" && dest != "data-api.binance.vision:443" {
			return nil, fmt.Errorf("unexpected market destination %q", dest)
		}
		return net.DialTimeout("tcp", endpoint.Host, time.Second)
	})
	s := NewSession(t.TempDir(), bridge(mgr))
	defer s.Close()
	if err := s.attach("test-route"); err != nil {
		t.Fatal(err)
	}
	waitRoute(t, s.link)
	transport := s.client.Transport.(*http.Transport)
	transport.TLSClientConfig.RootCAs = srv.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	transport.TLSClientConfig.ServerName = "example.com" // Certificate from httptest.NewTLSServer.
	w := &monitor{s: s}
	catalog := []Network{eth, bsc, custom, networks[3], networks[2], networks[1]}
	poll := func() {
		s.mu.Lock()
		w.pollMarket(t.Context(), catalog)
		s.mu.Unlock()
		w.priceTasks.Wait()
	}
	poll()
	poll()
	if calls.Load() != 2 {
		t.Fatalf("expected one routed request per source within the refresh interval, got %d", calls.Load())
	}
	snap := map[string]Balance{"native": {Value: "0.5"}, ethUSDT.key(): {Value: "100"}, unknown: {Value: "100"}, other: {Value: "9007199254740993.012"}}
	values := s.market.estimates(eth, snap, now*1000)
	if values["native"].USD != "1497.00" || values["native"].AssetUSDT != "3000" || values["native"].USDTUSD != "0.998" || values[ethUSDT.key()].USD != "99.80" || values[other].USD != "11258999068426241.27" || len(values) != 3 {
		t.Fatal("unexpected ETH market estimates", values)
	}
	if v := s.market.estimates(custom, snap, now*1000); v[unknown].USD != "97.10" || v["native"].USD != "1.00" {
		t.Fatal("wrong chain/contract", v)
	}
	bridgeID := bscUSDT.key()
	if v := s.market.estimates(bsc, map[string]Balance{bridgeID: {Value: "100"}}, now*1000); v[bridgeID].USD != "95.00" {
		t.Fatal("bridged USDT treated as issuer USDT", v)
	}
	snap[ethUSDT.key()] = Balance{Value: "0"}
	delete(snap, "native")
	v := s.market.estimates(eth, snap, now*1000)
	if v[ethUSDT.key()].USD != "0.00" || v["native"].USD != "" || len(s.market.estimates(networks[3], snap, now*1000)) != 0 || len(s.market.estimates(eth, snap, now*1000+marketMaxAge.Milliseconds()+1)) != 0 {
		t.Fatal("missing, zero, testnet or expired balance confused", v)
	}
	if _, ok := s.market.quotes["coingecko:tron"]; ok {
		t.Fatal("stale asset reference accepted")
	}
	snap[ethUSDT.key()] = Balance{Value: "0.009"}
	if estimate := s.market.estimates(eth, snap, now*1000)[ethUSDT.key()]; !estimate.UnderCent {
		t.Fatal("subcent holding displayed as a full cent")
	}
	spotDown.Store(true)
	w.prioritize(true)
	poll()
	snap["native"] = Balance{Value: "1"}
	if v := s.market.estimates(eth, snap, now*1000); v["native"].USD != "2900.00" {
		t.Fatal("incorrect implied cross rate", v)
	}
	fxMissing.Store(true)
	if got := fetchMarket(t.Context(), s.client, ids); got != nil {
		t.Fatal("used stale USDT/USD")
	}
	fxMissing.Store(false)
	hold.Store(true)
	w.prioritize(true)
	s.mu.Lock()
	client := s.client
	w.pollMarket(t.Context(), catalog)
	s.mu.Unlock()
	for range 2 {
		select {
		case <-started:
		case <-time.After(3 * time.Second):
			close(release)
			t.Fatal("price update did not start")
		}
	}
	stop()
	before := calls.Load()
	if got := fetchMarket(t.Context(), client, ids); got != nil || calls.Load() != before {
		t.Error("quote requests succeeded without the bound proxy")
	}
	s.mu.Lock()
	s.detach()
	s.mu.Unlock()
	close(release)
	w.priceTasks.Wait()
	if len(s.market.estimates(eth, snap, now*1000)) != 0 {
		t.Fatal("detached request repopulated the cache")
	}
}

func TestPublicWalletMarket(t *testing.T) {
	if os.Getenv("SHANSHUI_WALLET_PUBLIC_TEST") != "1" {
		t.Skip("opt-in public quote service checks")
	}
	ns := slices.Clone(networks)
	for i, n := range ns {
		ns[i].Assets = append(slices.Clone(n.Assets), suggestions[n.ID]...)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 40*time.Second)
	defer cancel()
	q := fetchMarket(ctx, publicClient(t), marketIDs(ns))
	for _, n := range ns {
		if n.Test {
			continue
		}
		for _, a := range n.Assets {
			if _, ok := q[marketID(n, a)]; !ok {
				t.Errorf("no fresh %s/%s market reference", n.ID, a.Symbol)
			}
		}
	}
}
