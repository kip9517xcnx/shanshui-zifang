package profile

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/portablevault"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/shanshuiapi/shanshui-zifang/internal/securestore"
)

func writeLegacyEncrypted(t *testing.T, path string, state State) []byte {
	t.Helper()
	plain, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	protected, err := securestore.Protect(plain)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, protected, 0o600); err != nil {
		t.Fatal(err)
	}
	return protected
}

func findServer(servers []route.Server, id string) (route.Server, bool) {
	for _, server := range servers {
		if server.ID == id {
			return server, true
		}
	}
	return route.Server{}, false
}

func findProxy(proxies []route.Proxy, id string) (route.Proxy, bool) {
	for _, proxy := range proxies {
		if proxy.ID == id {
			return proxy, true
		}
	}
	return route.Proxy{}, false
}

func findRoute(routes []route.Route, id string) (route.Route, bool) {
	for _, r := range routes {
		if r.ID == id {
			return r, true
		}
	}
	return route.Route{}, false
}

func findBrowser(browsers []route.Browser, id string) (route.Browser, bool) {
	for _, browser := range browsers {
		if browser.ID == id {
			return browser, true
		}
	}
	return route.Browser{}, false
}

func findForward(rules []route.ForwardRule, id string) (route.ForwardRule, bool) {
	for _, rule := range rules {
		if rule.ID == id {
			return rule, true
		}
	}
	return route.ForwardRule{}, false
}

func TestMigrateLegacyProfilesToRoutes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	legacy := State{
		Version: 2,
		Profiles: []Profile{
			{
				ID: "t1", Name: "一号隧道", Host: "ssh1.example.com", Port: 22, User: "ops",
				AuthType: "password", Password: "secret-1", AutoConnectOnNextStart: true,
				Forwards: []Forward{{LocalPort: 18080, RemoteHost: "web1.internal", RemotePort: 80}},
			},
			{
				ID: "t2", Name: "二号隧道", Host: "ssh2.example.com", Port: 2222, User: "root",
				AuthType: "key", KeyPath: `C:\keys\id_ed25519`, KeyPassphrase: "key-pass",
				Forwards: []Forward{{LocalPort: 18081, RemoteHost: "web2.internal", RemotePort: 443}},
				Chain: []ChainHop{
					{Type: "tunnel", TunnelID: "t1"},
					{Type: "socks5", Host: "127.0.0.1", Port: 1080, Username: "u", Password: "p"},
				},
			},
		},
		Sites: []Site{
			{ID: "s1", Name: "站点一", TunnelID: "t1", URL: "https://a.example.com/", AllowHosts: []string{"cdn1.example.com"}},
			{ID: "s2", Name: "站点二", TunnelID: "t2", URL: "https://b.example.com/"},
			{ID: "s3", Name: "本地站点", TunnelID: "", URL: "http://127.0.0.1:18080/"},
			{ID: "s4", Name: "悬空站点", TunnelID: "ghost", URL: "https://ghost.example.com/"},
		},
		SavedProxies: []SavedProxy{{ID: "sp1", Name: "保存代理", Host: "10.0.0.1", Port: 1080, Username: "su", Password: "sp"}},
		TunnelWhitelists: map[string][]string{
			"t1": {"cdn1.example.com"},
			"":   {"local.example.com"},
		},
		TunnelWindows: map[string]WindowPlacement{
			"t1": {X: 1, Y: 2, Width: 1000, Height: 700},
			"":   {X: 3, Y: 4, Width: 900, Height: 600},
		},
		KnownHosts: map[string]string{"ssh1.example.com:22": "a2V5"},
	}
	protected := writeLegacyEncrypted(t, path, legacy)

	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.MigrateRoutes(); err != nil {
		t.Fatal(err)
	}
	if store.state.RouteSchema != routeSchemaVersion {
		t.Fatalf("route schema = %d", store.state.RouteSchema)
	}

	servers := store.Servers()
	if len(servers) != 2 {
		t.Fatalf("servers = %+v", servers)
	}
	t1, ok := findServer(servers, "srv-t1")
	if !ok || t1.UpstreamRouteID != "" || t1.LegacyTunnelID != "t1" || t1.Name != "一号隧道" {
		t.Fatalf("server t1 = %+v ok=%v", t1, ok)
	}
	t2, ok := findServer(servers, "srv-t2")
	if !ok || t2.UpstreamRouteID != "rte-t2-entry" || t2.Port != 2222 || t2.KeyPath == "" {
		t.Fatalf("server t2 = %+v ok=%v", t2, ok)
	}

	entry, ok := findRoute(store.Routes(), "rte-t2-entry")
	if !ok || len(entry.Hops) != 2 ||
		entry.Hops[0].Kind != route.HopServer || entry.Hops[0].ID != "srv-t1" ||
		entry.Hops[1].Kind != route.HopProxy || entry.Hops[1].ID != "pxy-t2-1" {
		t.Fatalf("entry route = %+v ok=%v", entry, ok)
	}
	if _, ok := findRoute(store.Routes(), "rte-t1-entry"); ok {
		t.Fatal("t1 unexpectedly got an entry route")
	}
	if _, ok := findRoute(store.Routes(), "rte-t1-browser"); !ok {
		t.Fatal("missing t1 browser route")
	}
	if _, ok := findRoute(store.Routes(), "rte-t2-browser"); !ok {
		t.Fatal("missing t2 browser route")
	}

	proxy, ok := findProxy(store.Proxies(), "pxy-t2-1")
	if !ok || proxy.Host != "127.0.0.1" || proxy.Port != 1080 || proxy.Username != "u" || proxy.Password != "p" {
		t.Fatalf("migrated proxy = %+v ok=%v", proxy, ok)
	}
	if saved, ok := findProxy(store.Proxies(), "pxy-saved-sp1"); !ok || saved.LegacySavedID != "sp1" || saved.Name != "保存代理" {
		t.Fatalf("saved proxy migration = %+v ok=%v", saved, ok)
	}

	t1Browser, ok := findBrowser(store.Browsers(), "t1")
	if !ok || t1Browser.RouteID != "rte-t1-browser" || t1Browser.LegacyTunnelID != "t1" {
		t.Fatalf("browser t1 = %+v ok=%v", t1Browser, ok)
	}
	t2Browser, ok := findBrowser(store.Browsers(), "t2")
	if !ok || t2Browser.RouteID != "rte-t2-browser" {
		t.Fatalf("browser t2 = %+v ok=%v", t2Browser, ok)
	}
	local, ok := findBrowser(store.Browsers(), route.LocalBrowserID)
	if !ok || local.RouteID != "" || local.Name != "本地浏览器" {
		t.Fatalf("local browser = %+v ok=%v", local, ok)
	}
	ghost, ok := findBrowser(store.Browsers(), "ghost")
	if !ok || ghost.RouteID != "" || ghost.LegacyTunnelID != "" {
		t.Fatalf("placeholder browser = %+v ok=%v", ghost, ok)
	}

	fwd1, ok := findForward(store.ForwardRules(), "fwd-t1-0")
	if !ok || !fwd1.AutoStart || fwd1.ServerID != "srv-t1" || fwd1.LocalPort != 18080 {
		t.Fatalf("forward t1 = %+v ok=%v", fwd1, ok)
	}
	fwd2, ok := findForward(store.ForwardRules(), "fwd-t2-0")
	if !ok || fwd2.AutoStart || fwd2.ServerID != "srv-t2" || fwd2.RemotePort != 443 {
		t.Fatalf("forward t2 = %+v ok=%v", fwd2, ok)
	}

	sites := store.Sites()
	if len(sites) != 4 {
		t.Fatalf("sites = %+v", sites)
	}
	wantBrowser := map[string]string{"s1": "t1", "s2": "t2", "s3": route.LocalBrowserID, "s4": "ghost"}
	for _, site := range sites {
		if wantBrowser[site.ID] != site.BrowserID {
			t.Fatalf("site %s browser = %q, want %q", site.ID, site.BrowserID, wantBrowser[site.ID])
		}
		if site.TunnelID == "" && site.ID == "s3" && site.BrowserID != route.LocalBrowserID {
			t.Fatalf("local site browser = %q", site.BrowserID)
		}
	}

	legacyProfiles := store.Profiles()
	if len(legacyProfiles) != 2 || legacyProfiles[0].Password != "secret-1" || legacyProfiles[1].KeyPath == "" {
		t.Fatalf("legacy profiles changed: %+v", legacyProfiles)
	}
	if _, err := os.Stat(path + ".pre-route.bak"); err != nil {
		t.Fatalf("missing pre-route backup: %v", err)
	}
	backup, err := os.ReadFile(path + ".pre-route.bak")
	if err != nil || !bytes.Equal(backup, protected) {
		t.Fatalf("pre-route backup mismatch: err=%v", err)
	}
	if _, err := os.Stat(path + ".pre-upgrade.bak"); err != nil {
		t.Fatalf("missing pre-upgrade backup: %v", err)
	}

	if got := store.BrowserWhitelist("t1"); len(got) != 2 {
		t.Fatalf("t1 whitelist = %#v", got)
	}
	localWhitelist := store.BrowserWhitelist(route.LocalBrowserID)
	if len(localWhitelist) != 1 || localWhitelist[0] != "local.example.com" {
		t.Fatalf("local whitelist = %#v", localWhitelist)
	}
	if _, ok := store.state.TunnelWhitelists[""]; ok {
		t.Fatal("empty whitelist key was not moved")
	}
	if got, ok := store.BrowserWindowPlacement(route.LocalBrowserID); !ok || got.Width != 900 {
		t.Fatalf("local window = %+v ok=%v", got, ok)
	}
	if _, ok := store.state.TunnelWindows[""]; ok {
		t.Fatal("empty window key was not moved")
	}

	// Reopening must not duplicate entities; the marker prevents re-migration.
	reopened, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.Servers()) != 2 || len(reopened.Proxies()) != 2 ||
		len(reopened.Routes()) != 3 || len(reopened.ForwardRules()) != 2 || len(reopened.Browsers()) != 4 {
		t.Fatalf("reopened counts: servers=%d proxies=%d routes=%d forwards=%d browsers=%d",
			len(reopened.Servers()), len(reopened.Proxies()), len(reopened.Routes()),
			len(reopened.ForwardRules()), len(reopened.Browsers()))
	}
	again, err := os.ReadFile(path + ".pre-route.bak")
	if err != nil || !bytes.Equal(again, protected) {
		t.Fatal("pre-route backup was overwritten")
	}
}

func TestRouteSchemaTriggersMigrationWhenVersionIsCurrent(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	writeLegacyEncrypted(t, path, State{
		Version: 3,
		Profiles: []Profile{{
			ID: "p1", Name: "降级回写", Host: "ssh.example.com", Port: 22, User: "ops",
			AuthType: "password", Password: "secret",
		}},
	})
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.MigrateRoutes(); err != nil {
		t.Fatal(err)
	}
	if _, ok := findServer(store.Servers(), "srv-p1"); !ok {
		t.Fatalf("migration did not run: servers=%+v", store.Servers())
	}
	if _, ok := findBrowser(store.Browsers(), "p1"); !ok {
		t.Fatalf("migration did not create browser: browsers=%+v", store.Browsers())
	}
	if _, err := os.Stat(path + ".pre-upgrade.bak"); !os.IsNotExist(err) {
		t.Fatalf("unexpected pre-upgrade backup for version 3: %v", err)
	}
	if _, err := os.Stat(path + ".pre-route.bak"); err != nil {
		t.Fatalf("missing pre-route backup: %v", err)
	}
}

func TestRouteSchemaMarkerSkipsMigration(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	writeLegacyEncrypted(t, path, State{
		Version:     3,
		RouteSchema: routeSchemaVersion,
		Profiles: []Profile{{
			ID: "p1", Name: "已删除", Host: "ssh.example.com", Port: 22, User: "ops",
			AuthType: "password", Password: "secret",
		}},
	})
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if report, err := store.MigrateRoutes(); err != nil || report.Migrated {
		t.Fatalf("marker did not skip migration: report=%+v err=%v", report, err)
	}
	if len(store.Servers()) != 0 || len(store.Browsers()) != 0 {
		t.Fatalf("marker did not skip migration: servers=%+v browsers=%+v", store.Servers(), store.Browsers())
	}
	if _, err := os.Stat(path + ".pre-route.bak"); !os.IsNotExist(err) {
		t.Fatalf("unexpected pre-route backup: %v", err)
	}
}

func TestMigrateDirectOnlyChainDoesNotCreateEntryRoute(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	writeLegacyEncrypted(t, path, State{
		Version: 2,
		Profiles: []Profile{{
			ID: "p1", Name: "直连链", Host: "ssh.example.com", Port: 22, User: "ops",
			AuthType: "password", Password: "secret",
			Chain: []ChainHop{{Type: "direct"}, {Type: ""}},
		}},
	})
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.MigrateRoutes(); err != nil {
		t.Fatal(err)
	}
	if _, ok := findRoute(store.Routes(), "rte-p1-entry"); ok {
		t.Fatal("direct-only chain created an empty entry route")
	}
	server, ok := findServer(store.Servers(), "srv-p1")
	if !ok || server.UpstreamRouteID != "" {
		t.Fatalf("server = %+v ok=%v", server, ok)
	}
}

func TestPortableMigrationCreatesRouteEntities(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	legacy := State{
		Version: 2,
		Profiles: []Profile{{
			ID: "p1", Name: "便携旧隧道", Host: "ssh.example.com", Port: 22, User: "ops",
			AuthType: "password", Password: "secret",
			Forwards: []Forward{{LocalPort: 18080, RemoteHost: "web.internal", RemotePort: 80}},
		}},
	}
	plain, err := json.Marshal(legacy)
	if err != nil {
		t.Fatal(err)
	}
	data, _, err := portablevault.Seal(plain, "portable-password", portablevault.DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
	store, err := OpenPortable(path, "portable-password")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.MigrateRoutes(); err != nil {
		t.Fatal(err)
	}
	if _, ok := findServer(store.Servers(), "srv-p1"); !ok {
		t.Fatalf("portable migration missing server: %+v", store.Servers())
	}
	if _, ok := findForward(store.ForwardRules(), "fwd-p1-0"); !ok {
		t.Fatalf("portable migration missing forward: %+v", store.ForwardRules())
	}
	if store.state.RouteSchema != routeSchemaVersion {
		t.Fatalf("route schema = %d", store.state.RouteSchema)
	}
	backup, err := os.ReadFile(path + ".pre-route.bak")
	if err != nil || !bytes.Equal(backup, data) {
		t.Fatalf("portable pre-route backup mismatch: err=%v", err)
	}
	store.Close()

	reopened, err := OpenPortable(path, "portable-password")
	if err != nil {
		t.Fatal(err)
	}
	if len(reopened.Servers()) != 1 || len(reopened.ForwardRules()) != 1 {
		t.Fatalf("reopened portable counts: servers=%d forwards=%d", len(reopened.Servers()), len(reopened.ForwardRules()))
	}
}

func TestCloneStateDeepCopiesSlices(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}

	profile := Profile{
		ID: "p1", Name: "深拷贝", Host: "ssh.example.com", Port: 22, User: "ops",
		AuthType: "password", Password: "secret",
		Forwards: []Forward{{LocalPort: 18080, RemoteHost: "web.internal", RemotePort: 80}},
		Chain:    []ChainHop{{Type: "socks5", Host: "127.0.0.1", Port: 1080}},
	}
	if err := store.Put(profile); err != nil {
		t.Fatal(err)
	}
	profile.Forwards[0].LocalPort = 19999
	profile.Chain[0].Host = "mutated"
	got := store.Profiles()
	if got[0].Forwards[0].LocalPort != 18080 || got[0].Chain[0].Host != "127.0.0.1" {
		t.Fatalf("profile input aliased store: %+v", got[0])
	}
	got[0].Forwards[0].RemoteHost = "mutated-again"
	got[0].Chain[0].Port = 9999
	again := store.Profiles()
	if again[0].Forwards[0].RemoteHost != "web.internal" || again[0].Chain[0].Port != 1080 {
		t.Fatalf("profile getter aliased store: %+v", again[0])
	}

	site := Site{ID: "s1", Name: "站点", TunnelID: "p1", URL: "https://example.com/", AllowHosts: []string{"a.example.com"}, AllowedPermissions: []string{"camera"}}
	if err := store.PutSite(site); err != nil {
		t.Fatal(err)
	}
	site.AllowHosts[0] = "mutated"
	site.AllowedPermissions[0] = "microphone"
	gotSites := store.Sites()
	if gotSites[0].AllowHosts[0] != "a.example.com" || gotSites[0].AllowedPermissions[0] != "camera" {
		t.Fatalf("site input aliased store: %+v", gotSites[0])
	}
	gotSites[0].AllowHosts[0] = "mutated-again"
	againSites := store.Sites()
	if againSites[0].AllowHosts[0] != "a.example.com" {
		t.Fatalf("site getter aliased store: %+v", againSites[0])
	}

	r := route.Route{ID: "r1", Name: "链路", Hops: []route.RouteHop{{Kind: route.HopServer, ID: "srv-p1"}}}
	if err := store.PutRoute(r); err != nil {
		t.Fatal(err)
	}
	r.Hops[0].ID = "mutated"
	gotRoutes := store.Routes()
	if gotRoutes[0].Hops[0].ID != "srv-p1" {
		t.Fatalf("route input aliased store: %+v", gotRoutes[0])
	}
	gotRoutes[0].Hops[0].Kind = route.HopProxy
	againRoutes := store.Routes()
	if againRoutes[0].Hops[0].Kind != route.HopServer {
		t.Fatalf("route getter aliased store: %+v", againRoutes[0])
	}
}

func TestBrowserWhitelistUsesEffectiveBrowserID(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	store, err := Open(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.PutSite(Site{
		ID: "s1", Name: "新浏览器站点", BrowserID: "b1", TunnelID: "",
		URL: "https://example.com/", AllowHosts: []string{"cdn.example.com"},
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.PutSite(Site{
		ID: "s2", Name: "旧站点", TunnelID: "b2",
		URL: "https://legacy.example.com/", AllowHosts: []string{"legacy-cdn.example.com"},
	}); err != nil {
		t.Fatal(err)
	}
	if got := store.BrowserWhitelist("b1"); len(got) != 1 || got[0] != "cdn.example.com" {
		t.Fatalf("b1 whitelist = %#v", got)
	}
	if got := store.BrowserWhitelist("b2"); len(got) != 1 || got[0] != "legacy-cdn.example.com" {
		t.Fatalf("b2 whitelist = %#v", got)
	}
	if got := store.BrowserWhitelist(""); len(got) != 0 {
		t.Fatalf("empty browser whitelist = %#v", got)
	}
	if err := store.SetBrowserWhitelist("b1", []string{"new.example.com"}); err != nil {
		t.Fatal(err)
	}
	for _, site := range store.Sites() {
		if site.ID == "s1" && len(site.AllowHosts) != 0 {
			t.Fatalf("b1 site AllowHosts not cleared: %#v", site.AllowHosts)
		}
	}
	if got := store.BrowserWhitelist("b1"); len(got) != 1 || got[0] != "new.example.com" {
		t.Fatalf("b1 whitelist after set = %#v", got)
	}
	if err := store.SetBrowserWhitelist("b2", nil); err != nil {
		t.Fatal(err)
	}
	for _, site := range store.Sites() {
		if site.ID == "s2" && len(site.AllowHosts) != 0 {
			t.Fatalf("b2 site AllowHosts not cleared: %#v", site.AllowHosts)
		}
	}
}
