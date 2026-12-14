package wallet

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

// This test proxy receives the hostname in the SOCKS request. The synthetic
// wallet.invalid destinations cannot work with the machine's DNS or a direct dial.
func testRoute(t *testing.T, connect func(string) (net.Conn, error)) (*route.Manager, func()) {
	t.Helper()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var once sync.Once
	stop := func() { once.Do(func() { ln.Close() }) }
	t.Cleanup(stop)
	go func() {
		for {
			conn, e := ln.Accept()
			if e != nil {
				return
			}
			go func() {
				defer conn.Close()
				var header [4]byte
				if _, e := io.ReadFull(conn, header[:2]); e != nil {
					return
				}
				if _, e := io.CopyN(io.Discard, conn, int64(header[1])); e != nil {
					return
				}
				conn.Write([]byte{5, 0})
				if _, e := io.ReadFull(conn, header[:]); e != nil {
					return
				}
				if header != [4]byte{5, 1, 0, 3} {
					return
				}
				if _, e := io.ReadFull(conn, header[:1]); e != nil {
					return
				}
				name := make([]byte, header[0])
				if _, e := io.ReadFull(conn, name); e != nil {
					return
				}
				if _, e := io.ReadFull(conn, header[:2]); e != nil {
					return
				}
				remote, e := connect(net.JoinHostPort(string(name), fmt.Sprint(binary.BigEndian.Uint16(header[:2]))))
				if e != nil {
					conn.Write([]byte{5, 1, 0, 1, 0, 0, 0, 0, 0, 0})
					return
				}
				defer remote.Close()
				conn.Write([]byte{5, 0, 0, 1, 0, 0, 0, 0, 0, 0})
				done := make(chan struct{})
				go func() { io.Copy(remote, conn); remote.Close(); close(done) }()
				io.Copy(conn, remote)
				conn.Close()
				<-done
			}()
		}
	}()
	m := route.NewManager(nil)
	addr := ln.Addr().(*net.TCPAddr)
	m.SetSnapshot(route.NewSnapshot(nil, []route.Proxy{{ID: "test-proxy", Type: route.ProxyTypeSOCKS5, Host: "127.0.0.1", Port: addr.Port}}, []route.Route{{ID: "test-route", Hops: []route.RouteHop{{Kind: route.HopProxy, ID: "test-proxy"}}}}, nil, nil))
	t.Cleanup(m.CloseAll)
	return m, stop
}
func bridge(m *route.Manager) Connect {
	return func(key, id string) (Link, func(), error) {
		s, e := m.Acquire(key, id, nil)
		return s, func() { m.Release(key) }, e
	}
}
func waitRoute(t *testing.T, s Link) {
	t.Helper()
	until := time.Now().Add(4 * time.Second)
	for time.Now().Before(until) {
		if s.Status().State == string(route.StateReady) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("test route did not become ready")
}
func publicClient(t *testing.T) *http.Client {
	m, _ := testRoute(t, func(dest string) (net.Conn, error) { return net.DialTimeout("tcp", dest, 6*time.Second) })
	s, _, err := bridge(m)("wallet:test", "test-route")
	if err != nil {
		t.Fatal(err)
	}
	waitRoute(t, s)
	c, err := routedClient(s)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

const publicWords = "abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon abandon about"

func TestPublicWalletReadOnly(t *testing.T) {
	if os.Getenv("SHANSHUI_WALLET_PUBLIC_TEST") != "1" {
		t.Skip("opt-in public node and indexer checks")
	}
	client := publicClient(t)
	s, err := importSecret(publicWords, "")
	if err != nil {
		t.Fatal(err)
	}
	addrs, err := s.addresses()
	if err != nil {
		t.Fatal(err)
	}
	for _, netw := range networks {
		t.Run(netw.ID, func(t *testing.T) {
			t.Parallel()
			ctx, cancel := context.WithTimeout(t.Context(), 65*time.Second)
			defer cancel()
			c := node{netw, client}
			for _, a := range suggestions[netw.ID] {
				got, err := c.inspectToken(ctx, a.Contract)
				if err != nil || got.Decimals != a.Decimals {
					t.Errorf("%s token precision %d, want %d: %v", a.Symbol, got.Decimals, a.Decimals, err)
				}
				c.Assets = append(append([]Asset{}, c.Assets...), a)
			}
			if netw.ID == "bsc" || netw.ID == "polygon" {
				tx, err := c.pricedTransfer(ctx, 0, 21000, common.Address{}, new(big.Int), nil)
				if err != nil || tx.GasFeeCap().Sign() <= 0 {
					t.Errorf("fee schedule: %v", err)
				}
			}
			from := addrs.forNetwork(netw)
			if netw.Tron {
				r, err := c.tronResources(ctx, from)
				if err != nil || r.Energy > r.EnergyLimit || r.At == 0 {
					t.Errorf("TRON account resources: %+v, %v", r, err)
				}
			}
			if err := c.verify(ctx); err != nil {
				t.Errorf("chain ID: %v", err)
			}
			for _, a := range netw.Assets {
				if netw.Tron && a.Contract == "" {
					_, err := c.account(ctx, from)
					if err != nil {
						t.Errorf("account: %v", err)
					}
				} else if netw.Tron {
					_, err := c.tokenBalance(ctx, from, a)
					if err != nil {
						t.Errorf("TRC20 balance: %v", err)
					}
				} else {
					_, err := c.evmBalance(ctx, from, a)
					if err != nil {
						t.Errorf("%s balance: %v", a.Symbol, err)
					}
				}
			}
			if netw.isBase() {
				for _, method := range []string{"getL1FeeUpperBound(uint256)", "getOperatorFee(uint256)"} {
					sel := hex.EncodeToString(crypto.Keccak256([]byte(method))[:4])
					if _, err := c.callUint(ctx, "0x420000000000000000000000000000000000000F", abiCall(sel, []byte{100})); err != nil {
						t.Errorf("Base fee oracle %s: %v", method, err)
					}
				}
			}
			if netw.Tron {
				if _, err := c.feeParams(ctx); err != nil {
					t.Errorf("fee parameters: %v", err)
				}
			}
			if _, err := c.history(ctx, from); err != nil {
				t.Errorf("history: %v", err)
			}
		})
	}
}
func fixtureClient(t *testing.T, handler http.Handler) (*route.Manager, func(), Network) {
	t.Helper()
	srv := httptest.NewServer(handler)
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	m, stop := testRoute(t, func(dest string) (net.Conn, error) {
		if !strings.HasPrefix(dest, "rpc.wallet.invalid:") && !strings.HasPrefix(dest, "history.wallet.invalid:") {
			return nil, fmt.Errorf("unexpected host")
		}
		return net.DialTimeout("tcp", u.Host, time.Second)
	})
	n := networks[0]
	n.rpc = "http://rpc.wallet.invalid"
	n.indexer = "http://history.wallet.invalid"
	return m, stop, n
}
func emit(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

func TestRouteFailureCannotUseDirectOrLocalDNS(t *testing.T) {
	var hits atomic.Int32
	dest := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { hits.Add(1); emit(w, struct{}{}) }))
	defer dest.Close()
	m, stop := testRoute(t, func(string) (net.Conn, error) { return nil, errors.New("route refused destination") })
	link, _, err := bridge(m)("wallet:privacy", "test-route")
	if err != nil {
		t.Fatal(err)
	}
	waitRoute(t, link)
	c, err := routedClient(link)
	if err != nil {
		t.Fatal(err)
	}
	var dns atomic.Int32
	previous := net.DefaultResolver
	net.DefaultResolver = &net.Resolver{PreferGo: true, Dial: func(context.Context, string, string) (net.Conn, error) {
		dns.Add(1)
		return nil, errors.New("unexpected local resolver")
	}}
	defer func() { net.DefaultResolver = previous }()
	stop()
	for _, target := range []string{dest.URL, "http://node-test.wallet.invalid", "http://indexer-test.wallet.invalid"} {
		request, err := http.NewRequestWithContext(t.Context(), "GET", target, nil)
		if err != nil {
			t.Fatal(err)
		}
		result, err := c.Do(request)
		if err == nil {
			result.Body.Close()
			t.Fatal("route failure was bypassed")
		}
	}
	if hits.Load() != 0 || dns.Load() != 0 {
		t.Fatalf("direct requests=%d local DNS=%d", hits.Load(), dns.Load())
	}
}
