package route

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserproxy"
	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/torruntime"
	"golang.org/x/crypto/ssh"
)

func TestTorRouteExpansion(t *testing.T) {
	tor := RouteHop{Kind: HopTor, ID: HopTor}
	a := Server{ID: "A", Host: "127.0.0.1", Port: 22, UpstreamRouteID: "entry"}
	entry := Route{ID: "entry", Hops: []RouteHop{tor}}
	r := Route{ID: "exit", Hops: []RouteHop{{Kind: HopServer, ID: "A"}}}
	snap := NewSnapshot([]Server{a}, nil, []Route{entry, r}, nil, nil)
	if err := entry.ValidateShape(); err != nil {
		t.Fatal(err)
	}
	if issues := ValidateReferenceGraph(snap); len(issues) > 0 {
		t.Fatal(issues)
	}
	hops, _, err := ExpandRouteID("exit", snap)
	if err != nil || len(hops) != 2 || hops[0].Kind != HopTor || !hops[0].Inserted || hops[1].ID != "A" {
		t.Fatalf("expanded: %+v %v", hops, err)
	}
}

// SSHTestTorRoute uses a temporary SSH host with a pinned test key.
// Supplying a starter lets the wallet tests exercise an isolated Tor hop.
type SSHTestTorRoute struct {
	*Session
	Forwards              func() int32
	Disconnect, Reconnect func()
}

func StartSSHTestTorRoute(t *testing.T, starter TorStarter) *SSHTestTorRoute {
	t.Helper()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	var forwards atomic.Int32
	networkProxy := os.Getenv("SHANSHUI_TEST_NETWORK_SOCKS")
	forward := func(host string, port int) (string, error) {
		forwards.Add(1)
		target := net.JoinHostPort(host, strconv.Itoa(port))
		if networkProxy == "" {
			return target, nil
		}
		listener, err := net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			return "", err
		}
		go func() {
			defer listener.Close()
			local, err := listener.Accept()
			if err != nil {
				return
			}
			defer local.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
			defer cancel()
			proxy := chain.SOCKS5{Base: chain.Direct{}, ProxyAddr: networkProxy}
			remote, err := proxy.DialContext(ctx, "tcp", target)
			if err != nil {
				return
			}
			defer remote.Close()
			done := make(chan struct{}, 2)
			go func() { _, _ = io.Copy(local, remote); done <- struct{}{} }()
			go func() { _, _ = io.Copy(remote, local); done <- struct{}{} }()
			<-done
			local.Close()
			remote.Close()
			<-done
		}()
		return listener.Addr().String(), nil
	}
	a := newSSHTestServerAt(t, "test", forward, "127.0.0.1:0", signer)
	sess, _ := newTestSession(t, "public-tor", []HopConfig{serverHopConfig(t, "A", "测试 SSH A", a.addr, "test"), {Kind: HopTor, ID: HopTor, Name: "Tor 网络"}}, map[string]ssh.PublicKey{"A": a.hostKey}, nil)
	if starter == nil {
		directory := os.Getenv("SHANSHUI_TEST_TOR_DIR")
		if directory == "" {
			t.Skip("set SHANSHUI_TEST_TOR_DIR to the official component directory")
		}
		// Keep test state beside the explicitly supplied fixture if the caller provides a workspace temp root.
		state, err := os.MkdirTemp(os.Getenv("SHANSHUI_TEST_TOR_STATE"), "tor-route-")
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.RemoveAll(state) })
		starter = func(ctx context.Context, key string, base chain.Dialer, temporary bool, p func(int, string)) (TorClient, error) {
			c, err := torruntime.Start(ctx, directory, state, key, base, temporary, func(n int, detail string) {
				p(n, detail)
				t.Logf("bootstrap %d%% %s, SSH forwards %d", n, detail, forwards.Load())
			})
			if err != nil {
				return nil, err
			}
			return c, nil
		}
	}
	sess.cfg.StartTor = starter
	sess.Start(t.Context())
	t.Cleanup(sess.Stop)
	f := &SSHTestTorRoute{Session: sess, Forwards: forwards.Load,
		Disconnect: func() {
			a.listener.Close()
			if a.closeActive() == 0 {
				t.Fatal("no active SSH connection at A")
			}
		},
		Reconnect: func() { newSSHTestServerAt(t, "test", forward, a.addr, signer) },
	}
	f.WaitReady(t)
	return f
}

func (f *SSHTestTorRoute) WaitReady(t *testing.T) {
	t.Helper()
	until := time.Now().Add(150 * time.Second)
	for time.Now().Before(until) {
		s := f.Status()
		if s.State == string(StateReady) {
			return
		}
		if s.State == string(StateFailed) || strings.Contains(s.Error, "Tor 建立线路超时") {
			t.Fatalf("route failed: %s, SSH forwards %d", s.Error, f.Forwards())
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatalf("route did not become ready: %+v", f.Status())
}

// Opt-in integration with a real Tor circuit and fresh browser connections.
func TestPublicTorThroughSSH(t *testing.T) {
	f := StartSSHTestTorRoute(t, nil)
	sess := f.Session
	proxy, err := browserproxy.StartWithOptions(sess, false)
	if err != nil {
		t.Fatal(err)
	}
	defer proxy.Close()
	const onionHost = "2gzyxa5ihm7nsggfxnu52rck2vv4rvmdlkiu3zzui5du4xyclen53wid.onion"
	proxy.SetHosts([]string{"check.torproject.org", onionHost})
	proxyURL, err := url.Parse("http://" + proxy.Addr())
	if err != nil {
		t.Fatal(err)
	}
	transport := &http.Transport{Proxy: http.ProxyURL(proxyURL), DisableKeepAlives: true}
	defer transport.CloseIdleConnections()
	client := http.Client{Transport: transport, Timeout: 25 * time.Second}
	check := func() error {
		res, err := client.Get("https://check.torproject.org/api/ip")
		if err != nil {
			return err
		}
		defer res.Body.Close()
		if res.StatusCode != 200 {
			return fmt.Errorf("HTTP %d", res.StatusCode)
		}
		var result struct{ IsTor bool }
		if err := json.NewDecoder(io.LimitReader(res.Body, 4096)).Decode(&result); err != nil {
			return err
		}
		if !result.IsTor {
			return fmt.Errorf("Tor exit was not confirmed")
		}
		return nil
	}
	torClient, ok := sess.TorClient(1).(*torruntime.Client)
	if !ok {
		t.Fatal("Tor hop is not available for inspection")
	}
	circuits, err := torClient.Circuits()
	if err != nil || len(circuits) == 0 {
		t.Fatalf("Tor circuit inspection: %v, circuits=%d", err, len(circuits))
	}
	t.Logf("inspected %d live Tor circuits through the control interface", len(circuits))
	if err := check(); err != nil {
		t.Fatal(err)
	}
	onionClient := http.Client{Transport: transport, Timeout: 45 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	onionResponse, err := onionClient.Get("http://" + onionHost + "/index.html")
	if err != nil {
		t.Fatalf("official Tor onion service: %v", err)
	}
	onionResponse.Body.Close()
	if onionResponse.StatusCode >= 400 {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		conn, detail := sess.DialContext(ctx, "tcp", net.JoinHostPort(onionHost, "80"))
		if conn != nil {
			conn.Close()
		}
		t.Fatalf("official Tor onion service HTTP %d; SOCKS connection: %v", onionResponse.StatusCode, detail)
	}
	t.Logf("official Tor onion service HTTP %d through the browser proxy", onionResponse.StatusCode)
	before := f.Forwards()
	if before == 0 {
		t.Fatal("A did not forward a single relay connection")
	}
	t.Logf("public check IsTor=true, %d connections forwarded by SSH A", before)
	f.Disconnect()
	before = f.Forwards()
	for i := 0; i < 3; i++ {
		if err := check(); err == nil {
			t.Fatal("browser request succeeded during sustained SSH outage")
		}
		time.Sleep(700 * time.Millisecond)
	}
	if f.Forwards() != before {
		t.Fatal("new connections at A during outage")
	}
	t.Log("3 fresh browser requests failed while SSH listener and connections were closed")
	f.Reconnect()
	f.WaitReady(t)
	if err := check(); err != nil {
		t.Fatal(err)
	}
	if f.Forwards() <= before {
		t.Fatal("recovered route skipped A")
	}
	t.Logf("recovered IsTor=true and %d new connections at A", f.Forwards()-before)
}

type testTorClient struct {
	base chain.Dialer
	done chan struct{}
	once sync.Once
}

func (c *testTorClient) DialContext(ctx context.Context, network, address string) (net.Conn, error) {
	return c.base.DialContext(ctx, network, address)
}
func (c *testTorClient) Done() <-chan struct{} { return c.done }
func (c *testTorClient) Close()                { c.once.Do(func() { close(c.done) }) }

func TestTorHopUsesUpstreamAndReconnects(t *testing.T) {
	echo, closeEcho := newEchoServer(t)
	defer closeEcho()
	_, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	signer, err := ssh.NewSignerFromKey(private)
	if err != nil {
		t.Fatal(err)
	}
	var fromA, starts atomic.Int32
	a := newSSHTestServerAt(t, "test", func(host string, port int) (string, error) {
		fromA.Add(1)
		return net.JoinHostPort(host, strconv.Itoa(port)), nil
	}, "127.0.0.1:0", signer)
	b := newSSHTestServer(t, "test", func(string, int) (string, error) { return echo, nil })
	sess, _ := newTestSession(t, "tor-chain", []HopConfig{serverHopConfig(t, "A", "A", a.addr, "test"), {Kind: HopTor, ID: HopTor, Name: "Tor 网络"}, serverHopConfig(t, "B", "B", b.addr, "test")}, map[string]ssh.PublicKey{"A": a.hostKey, "B": b.hostKey}, nil)
	sess.cfg.StartTor = func(ctx context.Context, key string, base chain.Dialer, _ bool, progress func(int, string)) (TorClient, error) {
		starts.Add(1)
		progress(100, "线路已建立")
		return &testTorClient{base: base, done: make(chan struct{})}, nil
	}
	sess.Start(context.Background())
	defer sess.Stop()
	wait := func(ready bool) {
		t.Helper()
		deadline := time.Now().Add(12 * time.Second)
		for time.Now().Before(deadline) {
			isReady := sess.Status().State == string(StateReady)
			if ready == isReady {
				return
			}
			time.Sleep(20 * time.Millisecond)
		}
		t.Fatalf("route state: %+v", sess.Status())
	}
	wait(true)
	dialEcho(t, sess, echo)
	if fromA.Load() == 0 || starts.Load() != 1 {
		t.Fatal("Tor did not use the SSH upstream")
	}
	t.Log("SSH A → Tor → SSH B forwards through A and reaches the target")
	a.listener.Close()
	a.closeActive()
	wait(false)
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if c, err := sess.DialContext(ctx, "tcp", echo); err == nil {
		c.Close()
		t.Fatal("route bypassed disconnected A")
	}
	count := fromA.Load()
	time.Sleep(1200 * time.Millisecond)
	if fromA.Load() != count {
		t.Fatal("unexpected forwarding while A is offline")
	}
	newSSHTestServerAt(t, "test", func(host string, port int) (string, error) {
		fromA.Add(1)
		return net.JoinHostPort(host, strconv.Itoa(port)), nil
	}, a.addr, signer)
	wait(true)
	dialEcho(t, sess, echo)
	if fromA.Load() <= count || starts.Load() < 2 {
		t.Fatal("Tor did not restart on recovered upstream")
	}
	t.Log("SSH outage blocks new traffic and recovery restarts the affected Tor hop")
}

func TestTorClientExitIsReconnected(t *testing.T) {
	var started atomic.Int32
	clients := make(chan *testTorClient, 4)
	sess, _ := newTestSession(t, "tor-exit", []HopConfig{{Kind: HopTor, ID: HopTor, Name: "Tor 网络"}}, nil, nil)
	sess.cfg.StartTor = func(_ context.Context, _ string, base chain.Dialer, _ bool, progress func(int, string)) (TorClient, error) {
		c := &testTorClient{base: base, done: make(chan struct{})}
		started.Add(1)
		clients <- c
		return c, nil
	}
	sess.Start(context.Background())
	defer sess.Stop()
	first := <-clients
	deadline := time.Now().Add(5 * time.Second)
	for sess.Status().State != string(StateReady) && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	first.Close()
	select {
	case <-clients:
	case <-time.After(6 * time.Second):
		t.Fatalf("Tor was not restarted: %+v", sess.Status())
	}
	if started.Load() < 2 {
		t.Fatal("Tor process exit did not restart route")
	}
}

func TestTorInvalidatedWhileConnecting(t *testing.T) {
	var starts atomic.Int32
	release := make(chan struct{})
	startNotified := make(chan struct{})
	sess, _ := newTestSession(t, "tor-cancel", []HopConfig{{Kind: HopTor, ID: HopTor, Name: "Tor"}}, nil, nil)
	sess.cfg.StartTor = func(ctx context.Context, _ string, base chain.Dialer, _ bool, _ func(int, string)) (TorClient, error) {
		if starts.Add(1) == 1 {
			close(startNotified)
			<-ctx.Done()
			<-release
			return nil, ctx.Err()
		}
		return &testTorClient{base: base, done: make(chan struct{})}, nil
	}
	sess.Start(context.Background())
	defer sess.Stop()
	select {
	case <-startNotified:
	case <-time.After(3 * time.Second):
		t.Fatal("initial Tor start not called")
	}
	sess.invalidateHop(0, fmt.Errorf("upstream lost"))
	close(release)
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if sess.Status().State == string(StateReady) && starts.Load() > 1 {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("cancelled Tor was not retried: %+v", sess.Status())
}

func TestTorSessionsKeepTheirUpstreamsSeparate(t *testing.T) {
	echo, closeEcho := newEchoServer(t)
	defer closeEcho()
	var countA, countB atomic.Int32
	server := func(counter *atomic.Int32) *sshTestServer {
		return newSSHTestServer(t, "test", func(host string, port int) (string, error) {
			counter.Add(1)
			return net.JoinHostPort(host, strconv.Itoa(port)), nil
		})
	}
	a, b := server(&countA), server(&countB)
	create := func(key string, upstream *sshTestServer) *Session {
		session, _ := newTestSession(t, key, []HopConfig{serverHopConfig(t, key, key, upstream.addr, "test"), {Kind: HopTor, ID: HopTor, Name: "Tor 网络"}}, map[string]ssh.PublicKey{key: upstream.hostKey}, nil)
		session.cfg.StartTor = func(_ context.Context, _ string, base chain.Dialer, _ bool, _ func(int, string)) (TorClient, error) {
			return &testTorClient{base: base, done: make(chan struct{})}, nil
		}
		session.Start(context.Background())
		return session
	}
	first, second := create("A", a), create("B", b)
	defer first.Stop()
	defer second.Stop()
	deadline := time.Now().Add(6 * time.Second)
	for time.Now().Before(deadline) {
		if first.Status().State == string(StateReady) && second.Status().State == string(StateReady) {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if first.Status().State != string(StateReady) || second.Status().State != string(StateReady) {
		t.Fatal("Tor sessions did not become ready")
	}
	dialEcho(t, first, echo)
	dialEcho(t, second, echo)
	if countA.Load() != 1 || countB.Load() != 1 {
		t.Fatalf("unexpected upstream forwarding: A=%d B=%d", countA.Load(), countB.Load())
	}
	a.listener.Close()
	a.closeActive()
	deadline = time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) && first.Status().State == string(StateReady) {
		time.Sleep(20 * time.Millisecond)
	}
	dialEcho(t, second, echo)
	if countA.Load() != 1 || countB.Load() != 2 {
		t.Fatalf("remaining session changed upstream: A=%d B=%d", countA.Load(), countB.Load())
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if conn, err := first.DialContext(ctx, "tcp", echo); err == nil {
		conn.Close()
		t.Fatal("first session succeeded after its own upstream stopped")
	}
}

// A Tor process can exit after its own bootstrap but before SOCKS finishes the
// route's first probe. A late success is just as stale as a late failure.
func TestTorRestartsWhenItExitsDuringFirstProxyProbe(t *testing.T) {
	for _, outcome := range []string{"success", "failure"} {
		t.Run(outcome, func(t *testing.T) {
			clients := make(chan *testTorClient, 4)
			probing := make(chan struct{})
			release := make(chan struct{})
			var probes atomic.Int32
			s, _ := newTestSession(t, "tor-probe", []HopConfig{{Kind: HopTor, ID: HopTor, Name: "Tor"}, proxyHopConfig(t, "exit", "SOCKS", "127.0.0.1:1", "", "")}, nil, func(ctx context.Context, _ HopConfig, _ chain.Dialer) error {
				if probes.Add(1) == 1 {
					close(probing)
					select {
					case <-release:
					case <-ctx.Done():
						return ctx.Err()
					}
					if outcome == "failure" {
						return fmt.Errorf("upstream exited during probe")
					}
				}
				return nil
			})
			s.cfg.OnStatus = nil
			s.cfg.StartTor = func(_ context.Context, _ string, base chain.Dialer, _ bool, _ func(int, string)) (TorClient, error) {
				c := &testTorClient{base: base, done: make(chan struct{})}
				clients <- c
				return c, nil
			}
			s.Start(context.Background())
			defer s.Stop()
			select {
			case <-probing:
			case <-time.After(3 * time.Second):
				t.Fatal("exit probe did not begin")
			}
			(<-clients).Close()
			deadline := time.Now().Add(2 * time.Second)
			for s.Status().Hops[0].State != string(HopRetrying) && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if s.Status().Hops[0].State != string(HopRetrying) {
				t.Fatal("upstream loss not observed")
			}
			close(release)
			select {
			case <-clients:
			case <-time.After(4 * time.Second):
				t.Fatalf("upstream not restarted: %+v", s.Status())
			}
			deadline = time.Now().Add(2 * time.Second)
			for s.Status().State != string(StateReady) && time.Now().Before(deadline) {
				time.Sleep(time.Millisecond)
			}
			if st := s.Status(); st.State != string(StateReady) || st.Hops[0].State != string(HopReady) || probes.Load() != 2 {
				t.Fatalf("recovery: %+v, probe count %d", st, probes.Load())
			}
		})
	}
}
