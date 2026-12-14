package desktop

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/forwardgroup"
	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/shanshuiapi/shanshui-zifang/internal/securestore"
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
			blocked: map[string]bool{"b": true, "c": true},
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
			blocked: map[string]bool{"c": true},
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
	}{
		{name: "legacy"},
		{name: "explicit", autoConnect: &enabled},
	} {
		t.Run(test.name, func(t *testing.T) {
			store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(store.Close)
			var servers []route.Server
			// Missing autoConnect is an enabled legacy value. The startup path must
			// apply the privacy check to that value as well as an explicit true.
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
			if err := store.PutForwardRule(route.ForwardRule{ID: "automatic", ServerID: "b", LocalPort: 18082, RemoteHost: "127.0.0.1", RemotePort: 80, AutoStart: true}); err != nil {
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
			for _, key := range []string{"srv:b", "srv:disabled", "fwd:b"} {
				if _, ok := manager.Session(key); ok {
					t.Fatalf("startup created the excluded session %s", key)
				}
			}
			if statuses := d.forwards.Statuses(); len(statuses) != 1 || statuses[0].Running {
				t.Fatalf("downstream forward was started: %+v", statuses)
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
