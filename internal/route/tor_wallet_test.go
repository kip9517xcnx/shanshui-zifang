package route_test

import (
	"context"
	"encoding/json"
	"io"
	"net"
	"net/http"
	"os"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/shanshuiapi/shanshui-zifang/internal/wallet"
)

// The control run uses the same SSH and wallet code with a forwarding-only Tor stand-in.
// The real-component run additionally checks the exit with the Tor Project.
type forwardingHop struct {
	chain.Dialer
	done chan struct{}
}

func (h *forwardingHop) Done() <-chan struct{} { return h.done }
func (h *forwardingHop) Close()                { close(h.done) }

func TestPublicWalletThroughSSHTor(t *testing.T) {
	if os.Getenv("SHANSHUI_TEST_TOR_DIR") == "" {
		t.Skip("set SHANSHUI_TEST_TOR_DIR for a public Tor circuit")
	}
	checkRoutedWallet(t, nil)
}
func TestPublicWalletThroughSSHControl(t *testing.T) {
	if os.Getenv("SHANSHUI_WALLET_PUBLIC_TEST") != "1" {
		t.Skip("opt-in public wallet checks")
	}
	checkRoutedWallet(t, func(_ context.Context, _ string, base chain.Dialer, _ bool, progress func(int, string)) (route.TorClient, error) {
		progress(100, "test forwarding hop")
		return &forwardingHop{base, make(chan struct{})}, nil
	})
}

type observedWalletLink struct {
	*route.Session
	market atomic.Int32
}

func (l *observedWalletLink) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	c, err := l.Session.DialContext(ctx, network, address)
	if err == nil && address == "coins.llama.fi:443" {
		l.market.Add(1)
	}
	return c, err
}
func checkRoutedWallet(t *testing.T, starter route.TorStarter) {
	t.Helper()
	f := route.StartSSHTestTorRoute(t, starter)
	link := &observedWalletLink{Session: f.Session}
	exit := func() {
		t.Helper()
		if starter != nil {
			return
		}
		client := http.Client{Transport: &http.Transport{DialContext: link.DialContext, DisableKeepAlives: true}, Timeout: 25 * time.Second}
		res, err := client.Get("https://check.torproject.org/api/ip")
		if err != nil {
			t.Fatal(err)
		}
		defer res.Body.Close()
		var result struct{ IsTor bool }
		if err = json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&result); err != nil || !result.IsTor {
			t.Fatalf("exit check failed: HTTP %d, %v", res.StatusCode, err)
		}
	}
	exit()
	svc := wallet.NewService(t.TempDir(), func(_, _ string) (wallet.Link, func(), error) { return link, func() {}, nil }, func(n wallet.ScanNotice) {
		if n.Message != "" {
			t.Log(n.Message)
		}
	})
	defer svc.Close()
	exec := func(q wallet.Command) any {
		t.Helper()
		v, err := svc.Execute(t.Context(), q)
		if err != nil {
			t.Fatal(err)
		}
		return v
	}
	words, err := wallet.Generate()
	if err != nil {
		t.Fatal(err)
	}
	exec(wallet.Command{Action: "create", Name: "临时验收", Words: words, Password: "test-only-wallet-password"})
	exec(wallet.Command{Action: "bind", RouteID: "test-route"})
	refresh := wallet.Command{Action: "refresh", Network: "ethereum"}
	check := func(after int64, previousMarket int32) int64 {
		t.Helper()
		exec(refresh)
		deadline := time.Now().Add(155 * time.Second)
		var v wallet.View
		for time.Now().Before(deadline) {
			v = exec(wallet.Command{Action: "view"}).(wallet.View)
			b := v.Snapshot.Balances["native"]
			if b.At > after && v.Estimates["native"].At > 0 && link.market.Load() > previousMarket {
				return b.At
			}
			time.Sleep(250 * time.Millisecond)
		}
		t.Fatalf("missing new routed balance/market: route=%s balanceAt=%d quoteAt=%d market connections=%d", v.RouteState, v.Snapshot.Balances["native"].At, v.Estimates["native"].At, link.market.Load())
		return 0
	}
	balanceAt := check(0, 0)
	if f.Forwards() == 0 {
		t.Fatal("SSH A did not forward any connection")
	}
	t.Log("wallet received an Ethereum balance and a USD estimate through the bound route")
	f.Disconnect()
	until := time.Now().Add(8 * time.Second)
	for f.Status().State == "ready" && time.Now().Before(until) {
		time.Sleep(20 * time.Millisecond)
	}
	if _, err := svc.Execute(t.Context(), refresh); err == nil {
		t.Fatal("offline wallet accepted a network refresh")
	}
	count := f.Forwards()
	market := link.market.Load()
	for i := 0; i < 2; i++ {
		ctx, cancel := context.WithTimeout(t.Context(), time.Second)
		for _, addr := range []string{"ethereum-rpc.publicnode.com:443", "coins.llama.fi:443"} {
			if c, err := link.DialContext(ctx, "tcp", addr); err == nil {
				c.Close()
				t.Fatal("offline route connected to", addr)
			}
		}
		cancel()
		time.Sleep(500 * time.Millisecond)
	}
	if f.Forwards() != count || link.market.Load() != market || exec(wallet.Command{Action: "view"}).(wallet.View).Snapshot.Balances["native"].At != balanceAt {
		t.Fatal("wallet traffic or new balance during outage")
	}
	t.Log("disconnecting SSH A blocked RPC and prices; cached balance preserved")
	f.Reconnect()
	f.WaitReady(t)
	exit()
	check(balanceAt, market)
	if f.Forwards() <= count {
		t.Fatal("recovery skipped SSH A")
	}
	t.Log("same open wallet received a fresh balance and reconnected to the price source via SSH A")
}
