package route

import (
	"context"
	"sync"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/sshauth"
)

type testKnownStore struct {
	mu   sync.Mutex
	keys map[string][]byte
}

func newTestKnownStore() *testKnownStore {
	return &testKnownStore{keys: map[string][]byte{}}
}

func (k *testKnownStore) KnownHost(host string) ([]byte, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	key, ok := k.keys[host]
	return key, ok
}

func (k *testKnownStore) SetKnownHost(host string, key []byte) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.keys[host] = append([]byte(nil), key...)
	return nil
}

func (k *testKnownStore) DeleteKnownHost(host string) error {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.keys, host)
	return nil
}

func waitManagerState(t *testing.T, session *Session, want SessionState, timeout time.Duration) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if session.Status().State == string(want) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("session state = %s, want %s (status=%+v)", session.Status().State, want, session.Status())
}

func TestManagerAcquireRelease(t *testing.T) {
	echoAddr, closeEcho := newEchoServer(t)
	defer closeEcho()
	server := newSSHTestServer(t, "secret", func(_ string, _ int) (string, error) { return echoAddr, nil })
	hop := serverHopConfig(t, "srv", "服务器", server.addr, "secret")
	known := newTestKnownStore()
	_ = known.SetKnownHost(server.addr, server.hostKey.Marshal())
	manager := NewManager(sshauth.New(known))
	manager.SetKeepAlive(0)
	manager.SetSnapshot(NewSnapshot(
		[]Server{hop.Server}, nil,
		[]Route{{ID: "r", Hops: []RouteHop{{Kind: HopServer, ID: "srv"}}}},
		nil, nil,
	))

	first, err := manager.Acquire("brw:test", "r", nil)
	if err != nil {
		t.Fatal(err)
	}
	waitManagerState(t, first, StateReady, 5*time.Second)
	second, err := manager.Acquire("brw:test", "r", nil)
	if err != nil || second != first {
		t.Fatalf("second acquire = %p, err=%v", second, err)
	}
	manager.Release("brw:test")
	waitManagerState(t, first, StateReady, time.Second)
	manager.Release("brw:test")
	waitManagerState(t, first, StateStopped, 2*time.Second)
	if _, ok := manager.Session("brw:test"); ok {
		t.Fatal("session still registered after final release")
	}
}

func TestManagerRejectsRebindingLiveKeyWithoutTakingReference(t *testing.T) {
	manager := NewManager(nil)
	defer manager.CloseAll()
	manager.SetTorStarter(func(_ context.Context, _ string, base chain.Dialer, _ bool, _ func(int, string)) (TorClient, error) {
		return &testTorClient{base: base, done: make(chan struct{})}, nil
	})
	hops := []RouteHop{{Kind: HopTor, ID: HopTor}}
	manager.SetSnapshot(NewSnapshot(nil, nil, []Route{{ID: "a", Hops: hops}, {ID: "b", Hops: hops}}, nil, nil))
	first, err := manager.Acquire("shared", "a", nil)
	if err != nil {
		t.Fatal(err)
	}
	waitManagerState(t, first, StateReady, time.Second)
	shared, err := manager.Acquire("shared", "a", nil)
	if err != nil || shared != first {
		t.Fatal("same binding did not reuse its session", err)
	}
	if wrong, err := manager.Acquire("shared", "b", nil); err == nil || wrong != nil {
		t.Errorf("a different route inherited an active session: got %p, err %v", wrong, err)
	}
	manager.Release("shared")
	if session, ok := manager.Session("shared"); !ok || session != first || session.Status().State != string(StateReady) {
		t.Fatal("release disturbed another reference")
	}
	manager.Release("shared")
	if _, ok := manager.Session("shared"); ok || first.Status().State != string(StateStopped) {
		t.Fatal("failed acquisition retained a reference")
	}
	replacement, err := manager.Acquire("shared", "b", nil)
	if err != nil || replacement == first || replacement.RouteID() != "b" {
		t.Fatal("key could not be rebound after the last release", err)
	}
}

func TestManagerAcquireServer(t *testing.T) {
	echoAddr, closeEcho := newEchoServer(t)
	defer closeEcho()
	server := newSSHTestServer(t, "secret", func(_ string, _ int) (string, error) { return echoAddr, nil })
	hop := serverHopConfig(t, "srv", "服务器", server.addr, "secret")
	known := newTestKnownStore()
	_ = known.SetKnownHost(server.addr, server.hostKey.Marshal())
	manager := NewManager(sshauth.New(known))
	manager.SetKeepAlive(0)
	manager.SetSnapshot(NewSnapshot([]Server{hop.Server}, nil, nil, nil, nil))

	session, err := manager.AcquireServer("fwd:srv", "srv", nil)
	if err != nil {
		t.Fatal(err)
	}
	defer manager.Release("fwd:srv")
	waitManagerState(t, session, StateReady, 5*time.Second)
	dialEcho(t, session, echoAddr)
}

func TestManagerReferences(t *testing.T) {
	snapshot := NewSnapshot(
		[]Server{
			{ID: "srv", Name: "服务器", Host: "10.0.0.1", Port: 22, User: "u", AuthType: AuthPassword, Password: "p"},
			{ID: "s2", Name: "依赖服务器", Host: "10.0.0.2", Port: 22, User: "u", AuthType: AuthPassword, Password: "p", UpstreamRouteID: "r"},
		},
		nil,
		[]Route{{ID: "r", Name: "链路", Hops: []RouteHop{{Kind: HopServer, ID: "srv"}}}},
		[]ForwardRule{{ID: "f", Name: "转发", ServerID: "srv", LocalPort: 18080, RemoteHost: "web", RemotePort: 80}},
		[]Browser{{ID: "b", Name: "浏览器", RouteID: "r"}},
	)
	manager := NewManager(nil)
	manager.SetSnapshot(snapshot)

	serverRefs := manager.ServerReferences("srv")
	if len(serverRefs) != 2 {
		t.Fatalf("server refs = %+v", serverRefs)
	}
	routeRefs := manager.RouteReferences("r")
	if len(routeRefs) != 2 {
		t.Fatalf("route refs = %+v", routeRefs)
	}
	if ok, _ := manager.CanDeleteServer("srv"); ok {
		t.Fatal("referenced server can be deleted")
	}
	if ok, _ := manager.CanDeleteRoute("r"); ok {
		t.Fatal("referenced route can be deleted")
	}
	if ok, _ := manager.CanDeleteProxy("pxy"); !ok {
		t.Fatal("unreferenced proxy cannot be deleted")
	}
	if issues := manager.Validate(); len(issues) != 0 {
		t.Fatalf("valid snapshot issues = %+v", issues)
	}
}

func TestManagerValidateFindsBrokenRoute(t *testing.T) {
	manager := NewManager(nil)
	manager.SetSnapshot(NewSnapshot(
		[]Server{{ID: "srv", Host: "10.0.0.1", Port: 22, User: "u", AuthType: AuthPassword, Password: "p"}},
		nil,
		[]Route{
			{ID: "ok", Hops: []RouteHop{{Kind: HopServer, ID: "srv"}}},
			{ID: "bad", Hops: []RouteHop{{Kind: HopServer, ID: "ghost"}}},
		},
		nil, nil,
	))
	issues := manager.Validate()
	if len(issues) == 0 {
		t.Fatal("broken route was not reported")
	}
}

func TestManagerDiagnostics(t *testing.T) {
	echoAddr, closeEcho := newEchoServer(t)
	defer closeEcho()
	server := newSSHTestServer(t, "secret", func(_ string, _ int) (string, error) { return echoAddr, nil })
	serverHop := serverHopConfig(t, "srv", "服务器", server.addr, "secret")
	proxy := newSOCKS5TestServer(t, "", "", func(_ string, _ int) (string, error) { return echoAddr, nil })
	proxyHop := proxyHopConfig(t, "pxy", "代理", proxy.addr, "", "")
	known := newTestKnownStore()
	_ = known.SetKnownHost(server.addr, server.hostKey.Marshal())
	manager := NewManager(sshauth.New(known))
	manager.SetKeepAlive(0)
	manager.SetSnapshot(NewSnapshot(
		[]Server{serverHop.Server}, []Proxy{proxyHop.Proxy},
		[]Route{
			{ID: "r", Hops: []RouteHop{{Kind: HopServer, ID: "srv"}}},
			{ID: "rp", Hops: []RouteHop{{Kind: HopProxy, ID: "pxy"}}},
		},
		nil, nil,
	))

	results, err := manager.TestRoute("r")
	if err != nil || len(results) != 1 || !results[0].OK || results[0].Kind != HopServer {
		t.Fatalf("TestRoute results=%+v err=%v", results, err)
	}
	results, err = manager.TestServer("srv")
	if err != nil || len(results) != 1 || !results[0].OK {
		t.Fatalf("TestServer results=%+v err=%v", results, err)
	}
	results, err = manager.TestProxy("pxy")
	if err != nil || len(results) != 1 || !results[0].OK || !results[0].ExitUnverified {
		t.Fatalf("TestProxy results=%+v err=%v", results, err)
	}
	results, err = manager.TestRoute("rp")
	if err != nil || len(results) != 1 || !results[0].OK || !results[0].ExitUnverified {
		t.Fatalf("TestRoute proxy results=%+v err=%v", results, err)
	}
}

func TestManagerCloseAll(t *testing.T) {
	echoAddr, closeEcho := newEchoServer(t)
	defer closeEcho()
	server := newSSHTestServer(t, "secret", func(_ string, _ int) (string, error) { return echoAddr, nil })
	hop := serverHopConfig(t, "srv", "服务器", server.addr, "secret")
	known := newTestKnownStore()
	_ = known.SetKnownHost(server.addr, server.hostKey.Marshal())
	manager := NewManager(sshauth.New(known))
	manager.SetKeepAlive(0)
	manager.SetSnapshot(NewSnapshot([]Server{hop.Server}, nil, []Route{{ID: "r", Hops: []RouteHop{{Kind: HopServer, ID: "srv"}}}}, nil, nil))
	session, err := manager.Acquire("b", "r", nil)
	if err != nil {
		t.Fatal(err)
	}
	waitManagerState(t, session, StateReady, 5*time.Second)
	manager.CloseAll()
	waitManagerState(t, session, StateStopped, 2*time.Second)
}
