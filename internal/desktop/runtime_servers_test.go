package desktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/forwardgroup"
	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/shanshuiapi/shanshui-zifang/internal/securestore"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestServersWithDirectDownstreamPaths(t *testing.T) {
	a := route.Server{ID: "a", Host: "entry.example", Port: 22}
	b := route.Server{ID: "b", Host: "exit.example", Port: 22}
	c := route.Server{ID: "c", Host: "unused.example", Port: 22}
	entry := route.Route{ID: "entry", Hops: []route.RouteHop{{Kind: route.HopServer, ID: "a"}}}
	path := route.Route{ID: "path", Hops: []route.RouteHop{{Kind: route.HopServer, ID: "a"}, {Kind: route.HopServer, ID: "b"}}}
	bViaEntry := b
	bViaEntry.UpstreamRouteID = "entry"
	cViaExit := c
	cViaExit.UpstreamRouteID = "exit"
	bViaTor := b
	bViaTor.UpstreamRouteID = "tor-entry"
	alias := route.Server{ID: "alias", Host: "EXIT.example", Port: 22}
	torEntry := route.Route{ID: "tor-entry", Hops: []route.RouteHop{{Kind: route.HopTor, ID: route.HopTor}}}
	torExit := route.Route{ID: "tor-exit", Hops: []route.RouteHop{{Kind: route.HopTor, ID: route.HopTor}, {Kind: route.HopServer, ID: "b"}}}
	exit := route.Route{ID: "exit", Hops: []route.RouteHop{{Kind: route.HopServer, ID: "b"}}}
	proxyEntry := route.Route{ID: "proxy-entry", Hops: []route.RouteHop{{Kind: route.HopProxy, ID: "p"}}}
	proxyPath := route.Route{ID: "proxy-path", Hops: []route.RouteHop{{Kind: route.HopServer, ID: "a"}, {Kind: route.HopProxy, ID: "p"}}}
	cViaProxy := route.Server{ID: "c", Host: "target.example", Port: 22, UpstreamRouteID: "proxy-entry"}
	tests := []struct {
		name    string
		servers []route.Server
		proxies []route.Proxy
		routes  []route.Route
		blocked map[string]bool
	}{
		{
			name:    "standalone",
			servers: []route.Server{a, b, c},
			blocked: map[string]bool{},
		},
		{
			name:    "downstream with legacy defaults",
			servers: []route.Server{a, b, c},
			routes:  []route.Route{path},
			blocked: map[string]bool{"b": true},
		},
		{
			name:    "entry chain",
			servers: []route.Server{a, bViaEntry},
			routes:  []route.Route{entry, path},
			blocked: map[string]bool{},
		},
		{
			name:    "entry chain without browser route",
			servers: []route.Server{a, bViaEntry, alias},
			routes:  []route.Route{entry},
			blocked: map[string]bool{"alias": true},
		},
		{
			name:    "aliased endpoint",
			servers: []route.Server{a, b, alias},
			routes:  []route.Route{path},
			blocked: map[string]bool{"b": true, "alias": true},
		},
		{
			name:    "entry is downstream elsewhere",
			servers: []route.Server{a, b, cViaExit},
			routes:  []route.Route{path, exit},
			blocked: map[string]bool{"b": true},
		},
		{
			name:    "tor entry",
			servers: []route.Server{a, bViaTor},
			routes:  []route.Route{path, torEntry},
			blocked: map[string]bool{},
		},
		{
			name:    "after tor",
			servers: []route.Server{b},
			routes:  []route.Route{torExit},
			blocked: map[string]bool{"b": true},
		},
		{
			name:    "proxy entry is downstream",
			servers: []route.Server{a, cViaProxy},
			proxies: []route.Proxy{{ID: "p", Host: "proxy.example", Port: 1080}},
			routes:  []route.Route{proxyPath, proxyEntry},
			blocked: map[string]bool{},
		},
		{
			name:    "invalid paths",
			servers: []route.Server{a, {ID: "b", UpstreamRouteID: "missing"}},
			routes:  []route.Route{{ID: "empty"}, {ID: "broken", Hops: []route.RouteHop{{Kind: route.HopServer, ID: "missing"}}}},
			blocked: map[string]bool{},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			snapshot := route.NewSnapshot(test.servers, test.proxies, test.routes, nil, nil)
			if got := serversWithDirectDownstreamPaths(snapshot); !reflect.DeepEqual(got, test.blocked) {
				t.Fatalf("blocked servers = %v, want %v", got, test.blocked)
			}
		})
	}
}

func TestAutoConnectSkipsDirectDownstreamServerAndForward(t *testing.T) {
	enabled := true
	for _, test := range []struct {
		name        string
		autoConnect *bool
		started     bool
	}{
		{name: "legacy"},
		{name: "explicit", autoConnect: &enabled, started: true},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(store.Close)
			var servers []route.Server
			// Implicit legacy direct paths retain the downstream guard. A saved
			// explicit true records the user's selected connection path.
			if err := json.Unmarshal([]byte(`[{"id":"a","host":"127.0.0.1","port":1},{"id":"b","host":"127.0.0.1","port":2},{"id":"disabled","host":"127.0.0.1","port":3,"autoConnect":false}]`), &servers); err != nil {
				t.Fatal(err)
			}
			servers[1].AutoConnect = test.autoConnect
			for _, server := range servers {
				if err := store.PutServer(server); err != nil {
					t.Fatal(err)
				}
			}
			for _, address := range []string{"127.0.0.1:1", "127.0.0.1:2", "127.0.0.1:3"} {
				if err := store.SetKnownHost(address, []byte("test fixture")); err != nil {
					t.Fatal(err)
				}
			}
			if err := store.PutRoute(route.Route{ID: "path", Hops: []route.RouteHop{{Kind: route.HopServer, ID: "a"}, {Kind: route.HopServer, ID: "b"}}}); err != nil {
				t.Fatal(err)
			}
			if err := store.PutForwardRule(route.ForwardRule{ID: "automatic", ServerID: "b", LocalPort: 0, RemoteHost: "127.0.0.1", RemotePort: 80, AutoStart: true}); err != nil {
				t.Fatal(err)
			}
			manager := route.NewManager(nil)
			t.Cleanup(manager.CloseAll)
			d := &desktopApp{store: store, routeManager: manager, forwards: forwardgroup.New(manager)}
			t.Cleanup(d.forwards.StopAll)
			d.settings.AutoConnectOnLaunch = true
			manager.SetSnapshot(d.routeSnapshot())
			if err := d.forwards.SetRules(store.ForwardRules()); err != nil {
				t.Fatal(err)
			}
			d.startAutoConnect()
			if _, ok := manager.Session("srv:a"); !ok {
				t.Fatal("ordinary first-hop auto-connect was skipped")
			}
			if _, ok := manager.Session("srv:disabled"); ok {
				t.Fatal("disabled server was started")
			}
			for _, key := range []string{"srv:b", "fwd:b"} {
				if _, ok := manager.Session(key); ok != test.started {
					t.Fatalf("session %s exists=%t, want %t", key, ok, test.started)
				}
			}
			if statuses := d.forwards.Statuses(); len(statuses) != 1 || statuses[0].Running != test.started {
				t.Fatalf("unexpected downstream forward state: %+v", statuses)
			}
			if err := d.startServer("b"); err != nil {
				t.Fatal(err)
			}
			if _, ok := manager.Session("srv:b"); !ok {
				t.Fatal("manual server connection did not retain its configured path")
			}
		})
	}
}

func TestAutoConnectProtectsDownstreamOfOverlongSavedRoute(t *testing.T) {
	servers := []route.Server{
		{ID: "a", Host: "entry.example", Port: 22, UpstreamRouteID: "entry-eleven"},
		{ID: "b", Host: "exit.example", Port: 22},
	}
	entryEight := route.Route{ID: "entry-eight"}
	entryEleven := route.Route{ID: "entry-eleven"}
	for index := 0; index < 11; index++ {
		server := route.Server{ID: fmt.Sprintf("entry-%d", index), Host: fmt.Sprintf("hop-%d.example", index), Port: 22}
		if index == 8 {
			server.UpstreamRouteID = entryEight.ID
		}
		servers = append(servers, server)
		hop := route.RouteHop{Kind: route.HopServer, ID: server.ID}
		if index < 8 {
			entryEight.Hops = append(entryEight.Hops, hop)
		} else {
			entryEleven.Hops = append(entryEleven.Hops, hop)
		}
	}
	path := route.Route{ID: "path", Hops: []route.RouteHop{{Kind: route.HopServer, ID: "a"}, {Kind: route.HopServer, ID: "b"}}}
	snapshot := route.NewSnapshot(servers, nil, []route.Route{entryEight, entryEleven, path}, nil, nil)
	if issues := route.ValidateReferenceGraph(snapshot); len(issues) != 0 {
		t.Fatal(issues)
	}
	// Saving a's eleven-hop entry passes the server editor's expansion check,
	// while the previously saved [a, b] route then exceeds the global limit.
	if hops, _, err := route.ExpandServerDraft(servers[0], snapshot); err != nil || len(hops) != route.MaxExpandedHops {
		t.Fatalf("server draft should remain valid: hops=%d err=%v", len(hops), err)
	}
	if _, _, err := route.ExpandRoute(path, snapshot); err == nil {
		t.Fatal("saved route should exceed the expanded hop limit")
	}
	if !serversWithDirectDownstreamPaths(snapshot)["b"] {
		t.Fatal("failed expansion discarded the known downstream server")
	}
}

func TestAutoConnectProtectsLegacyDownstreamAfterMissingHop(t *testing.T) {
	legacy := profile.State{Version: 2, Profiles: []profile.Profile{
		{
			ID: "target", Name: "target", Host: "target.example", Port: 22, User: "u", AuthType: "password", Password: "test",
			Chain: []profile.ChainHop{{Type: "tunnel", TunnelID: "missing"}, {Type: "tunnel", TunnelID: "downstream"}},
		},
		{ID: "downstream", Name: "downstream", Host: "downstream.example", Port: 22, User: "u", AuthType: "password", Password: "test"},
		{ID: "target-alias", Name: "target alias", Host: "target.example", Port: 22, User: "u", AuthType: "password", Password: "test"},
	}}
	plain, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	protected, err := securestore.Protect(plain)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	if err := os.WriteFile(path, protected, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := profile.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if report, err := store.MigrateRoutes(); err != nil || len(report.Warnings) == 0 {
		t.Fatalf("migration did not preserve and warn about the missing legacy hop: %+v err=%v", report, err)
	}
	snapshot := route.NewSnapshot(store.Servers(), store.Proxies(), store.Routes(), store.ForwardRules(), store.Browsers())
	if _, _, err := route.ExpandRouteID("rte-target-entry", snapshot); err == nil {
		t.Fatal("legacy entry should retain its missing reference")
	}
	blocked := serversWithDirectDownstreamPaths(snapshot)
	if !blocked["srv-downstream"] {
		t.Fatal("failed legacy expansion discarded the known downstream server")
	}
	if !blocked["srv-target-alias"] {
		t.Fatal("failed legacy entry allowed direct access through a duplicate target")
	}
}

func TestAutoConnectSharedTorEntryIgnoresUnrelatedDownstreamUse(t *testing.T) {
	entry := route.Server{ID: "entry", Host: "entry.example", Port: 22}
	target := route.Server{ID: "target", Host: "target.example", Port: 22, UpstreamRouteID: "A"}
	a := route.Route{ID: "A", Hops: []route.RouteHop{{Kind: route.HopServer, ID: "entry"}, {Kind: route.HopTor, ID: route.HopTor}}}
	unused := route.Route{ID: "unused", Hops: []route.RouteHop{{Kind: route.HopTor, ID: route.HopTor}, {Kind: route.HopServer, ID: "entry"}}}
	snapshot := route.NewSnapshot([]route.Server{entry, target}, nil, []route.Route{a, unused}, nil, nil)
	blocked := serversWithDirectDownstreamPaths(snapshot)
	if !blocked["entry"] || blocked["target"] {
		t.Fatalf("configured server->Tor entry was suppressed by another route: %v", blocked)
	}
	hops, _, err := route.ExpandServer("target", snapshot)
	if err != nil || len(hops) != 3 || hops[0].ID != "entry" || hops[1].Kind != route.HopTor || hops[2].ID != "target" {
		t.Fatalf("configured path changed: %+v, %v", hops, err)
	}
}

func TestAutoConnectReconsidersPendingAfterServerSave(t *testing.T) {
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	for _, server := range []route.Server{
		{ID: "entry", Host: "127.0.0.1", Port: 1, User: "fixture", AuthType: route.AuthPassword, Password: "fixture"},
		{ID: "target", Name: "target", Host: "127.0.0.1", Port: 2, User: "fixture", AuthType: route.AuthPassword, Password: "fixture"},
	} {
		if err := store.PutServer(server); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.PutRoute(route.Route{ID: "saved", Hops: []route.RouteHop{{Kind: route.HopTor, ID: route.HopTor}, {Kind: route.HopServer, ID: "target"}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetKnownHost("127.0.0.1:2", []byte("fixture")); err != nil {
		t.Fatal(err)
	}
	if err := store.PutForwardRule(route.ForwardRule{ID: "forward", ServerID: "target", LocalPort: 0, RemoteHost: "127.0.0.1", RemotePort: 80, AutoStart: true}); err != nil {
		t.Fatal(err)
	}
	manager := route.NewManager(nil)
	t.Cleanup(manager.CloseAll)
	d := &desktopApp{store: store, routeManager: manager, forwards: forwardgroup.New(manager), uiReady: true}
	d.settings.AutoConnectOnLaunch = true
	manager.SetSnapshot(d.routeSnapshot())
	t.Cleanup(d.forwards.StopAll)
	if err := d.forwards.SetRules(store.ForwardRules()); err != nil {
		t.Fatal(err)
	}
	d.startAutoConnect()
	for _, key := range []string{"srv:target", "fwd:target"} {
		if _, ok := manager.Session(key); ok {
			t.Fatalf("legacy implicit path started %s", key)
		}
	}
	views := d.serverViews()
	for _, view := range views {
		if view.ID == "target" && (view.Status != "blocked" || view.Error == "") {
			t.Fatalf("missing startup explanation: %+v", view)
		}
	}
	if forwards := d.forwardViews(); len(forwards) != 1 || forwards[0].Error == "" {
		t.Fatalf("missing forward explanation: %+v", forwards)
	}
	d.onServerSave(&application.CustomEvent{Data: map[string]any{
		"id": "target", "name": "target", "host": "127.0.0.1", "port": float64(2), "user": "fixture", "authType": route.AuthPassword, "autoConnect": true,
	}})
	saved, ok := d.findServer("target")
	if !ok || saved.AutoConnect == nil || !*saved.AutoConnect {
		t.Fatal("explicit selection was lost")
	}
	for _, key := range []string{"srv:target", "fwd:target"} {
		if _, ok := manager.Session(key); !ok {
			t.Fatalf("saved pending startup did not create %s", key)
		}
	}
	first, _ := manager.Session("srv:target")
	var repeated sync.WaitGroup
	for range 8 {
		repeated.Go(d.startAutoConnect)
	}
	repeated.Wait()
	if again, _ := manager.Session("srv:target"); first != again {
		t.Fatal("repeated startup replaced the session")
	}
	if !d.forwardRunning("forward") {
		t.Fatal("automatic forward did not start")
	}
	if err := d.setForwardRunning("forward", false); err != nil {
		t.Fatal(err)
	}
	d.refreshRouteRuntime()
	if d.forwardRunning("forward") {
		t.Fatal("configuration refresh restarted a manually stopped forward")
	}
	manager.Release("srv:target")
	if _, ok := manager.Session("srv:target"); ok {
		t.Fatal("repeated startup leaked a server lease")
	}
	d.stopServer("target")
	d.refreshRouteRuntime()
	if _, ok := manager.Session("srv:target"); ok {
		t.Fatal("configuration refresh restarted a manually stopped server")
	}
	reopened, err := profile.Open(store.Path())
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	for _, server := range reopened.Servers() {
		if server.ID == "target" && (server.AutoConnect == nil || !*server.AutoConnect) {
			t.Fatal("explicit startup selection did not survive reopening")
		}
	}
}

func TestAutoConnectWaitsForTrustAndHonorsGlobalSetting(t *testing.T) {
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	if err := store.PutServer(route.Server{ID: "server", Host: "127.0.0.1", Port: 1}); err != nil {
		t.Fatal(err)
	}
	manager := route.NewManager(nil)
	t.Cleanup(manager.CloseAll)
	d := &desktopApp{store: store, routeManager: manager, uiReady: true}
	manager.SetSnapshot(d.routeSnapshot())
	d.startAutoConnect()
	if _, ok := manager.Session("srv:server"); ok {
		t.Fatal("global-disabled startup opened a session")
	}
	d.settings.AutoConnectOnLaunch = true
	d.startAutoConnect()
	if _, ok := manager.Session("srv:server"); ok {
		t.Fatal("untrusted path started automatically")
	}
	if err := store.SetKnownHost("127.0.0.1:1", []byte("fixture")); err != nil {
		t.Fatal(err)
	}
	d.refreshRouteRuntime()
	if _, ok := manager.Session("srv:server"); !ok {
		t.Fatal("pending trusted startup was not retried")
	}
}

func TestAutoConnectConfiguredTorFailureRetainsPath(t *testing.T) {
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	accepted := make(chan bool, 1)
	go func() {
		connection, err := listener.Accept()
		if err == nil {
			accepted <- true
			connection.Close()
		}
	}()
	address := listener.Addr().(*net.TCPAddr)
	if err := store.PutServer(route.Server{ID: "target", Host: "127.0.0.1", Port: address.Port, UpstreamRouteID: "tor"}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutRoute(route.Route{ID: "tor", Hops: []route.RouteHop{{Kind: route.HopTor, ID: route.HopTor}}}); err != nil {
		t.Fatal(err)
	}
	if err := store.SetKnownHost(listener.Addr().String(), []byte("fixture")); err != nil {
		t.Fatal(err)
	}
	manager := route.NewManager(nil)
	manager.SetTorStarter(func(context.Context, string, chain.Dialer, bool, func(int, string)) (route.TorClient, error) {
		return nil, errors.New("temporary Tor network failure")
	})
	t.Cleanup(manager.CloseAll)
	d := &desktopApp{store: store, routeManager: manager}
	d.settings.AutoConnectOnLaunch = true
	manager.SetSnapshot(d.routeSnapshot())
	d.startAutoConnect()
	session, ok := manager.Session("srv:target")
	if !ok {
		t.Fatal("configured Tor path did not start")
	}
	deadline := time.Now().Add(2 * time.Second)
	for session.Status().RetryCount == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	status := session.Status()
	if status.RetryCount == 0 {
		t.Fatalf("Tor-unavailable startup did not enter retry: %+v", status)
	}
	if len(status.Hops) != 2 || status.Hops[0].Kind != route.HopTor || status.Hops[1].ID != "target" {
		t.Fatalf("Tor path was replaced: %+v", status)
	}
	select {
	case <-accepted:
		t.Fatal("Tor failure opened a direct target connection")
	default:
	}
}
