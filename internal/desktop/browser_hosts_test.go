package desktop

import (
	"path/filepath"
	"slices"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserclient"
	"github.com/shanshuiapi/shanshui-zifang/internal/browseridentity"
	"github.com/shanshuiapi/shanshui-zifang/internal/browsersession"
	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/wailsapp/wails/v3/pkg/application"
)

func TestBrowserCloseKeepsReplacementAndRestorableSession(t *testing.T) {
	id := browseridentity.LocalID
	session, err := browsersession.Open(filepath.Join(t.TempDir(), "session.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	tabs := []browsersession.Tab{{TunnelID: id, SiteName: "local", URL: "http://127.0.0.1:18080/"}}
	if err := session.SetTunnelTabs(id, tabs); err != nil {
		t.Fatal(err)
	}
	host := &browserclient.Host{}
	d := &desktopApp{
		session:           session,
		browserHosts:      map[string]*browserHostSlot{"": {shared: true, browserID: id, host: host, startup: &browserStartup{promptTabs: tabs}}},
		browserTunnelHost: map[string]string{id: ""},
		browserSites:      map[string]OpenBrowserRequest{"site": {TunnelID: id, SiteName: "local"}},
		browserOrder:      []string{"site"},
	}
	closeState := browserclient.TunnelState{TunnelID: id, Closed: true}
	d.recordBrowserState(host, browserclient.TunnelState{TunnelID: id, TabName: "local", TabClosed: true, SiteStillOpen: true})
	if len(d.browserSites) != 1 || len(d.browserOrder) != 1 {
		t.Fatal("closing a duplicate removed the remaining site from the manager")
	}
	d.recordBrowserState(&browserclient.Host{}, closeState)
	if _, open := d.browserTunnelHost[id]; !open || len(d.browserSites) != 1 || !session.Dirty(id) {
		t.Fatal("stale close cleared the current browser state")
	}
	opened := d.browserWindowsLocked()
	if opened.Windows[id] != "open" {
		t.Fatal("local window was missing", opened)
	}
	d.recordBrowserState(host, closeState)
	closed := d.browserWindowsLocked()
	if len(closed.Windows) != 0 || closed.Revision <= opened.Revision || d.browserHosts[""].host == nil {
		t.Fatal("warm controller shown as an open window", closed)
	}
	if len(d.browserTunnelHost)+len(d.browserSites)+len(d.browserOrder) != 0 || d.browserHosts[""].startup != nil || !session.Dirty(id) || len(session.Tabs(id)) != 1 {
		t.Fatal("normal local close did not retain the open tab for restoration")
	}
}

func TestBrowserWindowUpdatesFollowEachInstance(t *testing.T) {
	d := &desktopApp{}
	a, b := d.browserSlotLocked("a"), d.browserSlotLocked("b")
	a.browserID, a.starting = "a", true
	b.browserID, b.host = "b", &browserclient.Host{}
	d.browserTunnelHost = map[string]string{"b": "b"}
	initial := d.browserWindowsLocked()
	if initial.Windows["a"] != "starting" || initial.Windows["b"] != "open" {
		t.Fatal(initial)
	}
	a.starting = false
	a.host = &browserclient.Host{}
	delete(d.browserTunnelHost, "b")
	d.browserTunnelHost["a"] = "b"
	if current := d.browserWindowsLocked(); len(current.Windows) != 0 || initial.Windows["b"] != "open" {
		t.Fatal("wrong slot owner or stale state", current, initial)
	}
}

func TestBrowserListAndTrayKeepSitesScoped(t *testing.T) {
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	d := &desktopApp{store: store}
	for _, browser := range []route.Browser{{ID: "a", Name: "Same"}, {ID: "b", Name: "Same", RouteID: "route"}} {
		if err := store.PutBrowser(browser); err != nil {
			t.Fatal(err)
		}
	}
	if err := store.SetBrowserWhitelist("b", []string{"base.test"}); err != nil {
		t.Fatal(err)
	}
	for _, site := range []profile.Site{
		{ID: "1", BrowserID: "b", TunnelID: "a", AllowHosts: []string{"new.test"}},
		{ID: "2", TunnelID: "a", AllowHosts: []string{"old.test"}},
		{ID: "3", BrowserID: "b"}, {ID: "4", BrowserID: "deleted"},
	} {
		if err := store.PutSite(site); err != nil {
			t.Fatal(err)
		}
	}
	views, tray, sites := d.browserViews(), d.trayBrowsers(), d.siteViews()
	if len(views) != 2 || len(tray) != 2 || len(sites) != 4 || sites[3].TunnelStatus != "stopped" {
		t.Fatal(views, tray, sites)
	}
	if views[0].IconLabel != "S" || views[1].IconLabel != "S" || len(views[0].IconColor) != 7 || views[0].IconColor == views[1].IconColor {
		t.Fatal("missing instance icon", views)
	}
	if views[0].ID != "a" || len(views[0].Sites) != 1 || views[0].Sites[0].ID != "2" ||
		len(views[1].Sites) != 2 || views[1].Sites[0].ID != "1" || views[1].Sites[1].ID != "3" {
		t.Fatal("browser site identity or stable order changed", views)
	}
	lists := store.BrowserWhitelists()
	for i, view := range views {
		if tray[i].ID != view.ID || tray[i].LocalOnly != view.LocalOnly || tray[i].Status != view.Status || !slices.Equal(lists[view.ID], store.BrowserWhitelist(view.ID)) {
			t.Fatal("summary or legacy whitelist mismatch", view)
		}
	}
	lists["b"][0] = "changed.test"
	if !slices.Equal(store.BrowserWhitelist("b"), []string{"base.test", "new.test"}) {
		t.Fatal("snapshot shared backing data with store")
	}
}

func TestFirstBrowserConnectionRetryIsStillConnecting(t *testing.T) {
	d := &desktopApp{}
	for _, state := range []route.SessionState{route.StateConnecting, route.StateRetrying, route.StateDegraded} {
		if got := d.browserWireStatus(route.Status{State: string(state), RetryCount: 1}); got != "connecting" {
			t.Errorf("initial %s = %s", state, got)
		}
		if got := d.browserWireStatus(route.Status{State: string(state), HasConnected: true}); got != "retrying" {
			t.Errorf("post-connect %s = %s", state, got)
		}
	}
}

func TestHomeAndManagedPresetsUseEffectiveSiteSettings(t *testing.T) {
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	d := &desktopApp{store: store, settings: profile.Settings{DefaultKeepLogin: true}}
	for _, mode := range []string{"inherit", "ephemeral", "persist"} {
		s := profile.Site{ID: mode, Name: "预设 " + mode, BrowserID: "local", URL: "http://127.0.0.1/" + mode, LoginMode: mode, AllowWebRTC: true, AllowedPermissions: []string{"camera"}}
		if err := store.PutSite(s); err != nil {
			t.Fatal(err)
		}
	}
	links := d.homeDataForBrowser("local", nil).Bookmarks
	if len(links) != 3 {
		t.Fatal(links)
	}
	for _, link := range links {
		site := link.Site
		if site == nil {
			t.Fatal("missing settings")
		}
		opts := d.siteBrowserOptions(OpenBrowserRequest{BrowserID: "local", SiteID: site.ID, SiteName: link.Name, URL: link.URL}, true)
		if site.KeepLogin != (site.ID != "ephemeral") || site.KeepLogin != opts.KeepLogin || !site.AllowWebRTC || site.AllowWebRTC != opts.AllowWebRTC || !slices.Equal(site.Permissions, opts.Permissions) || !slices.Equal(site.Permissions, []string{"camera"}) {
			t.Fatalf("%s: home=%+v direct=%+v", link.Name, site, opts)
		}
	}
}

func TestManagedSiteLaunchRequiresCurrentIdentityAndURL(t *testing.T) {
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	d := &desktopApp{store: store}
	current := profile.Site{BrowserID: "a", ID: "chosen", Name: "Docs", URL: "https://example.test/", LoginMode: "ephemeral"}
	other := current
	other.ID, other.LoginMode = "other", "persist"
	for _, site := range []profile.Site{other, current} {
		if err := store.PutSite(site); err != nil {
			t.Fatal(err)
		}
	}
	req := OpenBrowserRequest{BrowserID: "a", SiteID: current.ID, SiteName: current.Name, URL: current.URL}
	if got := d.siteBrowserOptions(req, true); got.SiteID != current.ID || got.KeepLogin {
		t.Fatal("duplicate names selected another site's login mode")
	}
	current.URL = "https://changed.test/"
	if err := store.PutSite(current); err != nil {
		t.Fatal(err)
	}
	if d.siteForRequest(req) != nil || d.openBrowserRequestLocked(&browserHostSlot{browserID: "a"}, req) == nil {
		t.Fatal("stale site URL was accepted")
	}
}

func TestBrowserTabOptionsUseConfiguredLoopbackOrigins(t *testing.T) {
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	for _, site := range []profile.Site{
		{ID: "local-site", BrowserID: "local", Name: "本地站点", URL: "http://127.0.0.1:18080/start"},
		{ID: "localhost-site", BrowserID: "local", Name: "默认端口", URL: "http://localhost/start"},
		{ID: "other-site", BrowserID: "other", Name: "另一个浏览器", URL: "http://127.0.0.1:18081/"},
	} {
		if err := store.PutSite(site); err != nil {
			t.Fatal(err)
		}
	}
	d := &desktopApp{store: store}
	options := d.browserTabOptions("local")
	want := []string{"http://127.0.0.1:18080", "http://localhost:80"}
	if !slices.Equal(options.LocalOrigins, want) || len(options.Home.Bookmarks) != 2 || len(options.Home.Forwards) != 0 {
		t.Fatalf("allowed origins=%v and start page=%+v", options.LocalOrigins, options.Home)
	}
	for _, raw := range []string{"http://127.0.0.1:18080/last?q=1", "http://localhost:80/last"} {
		if !d.sessionTabAllowed("local", raw) {
			t.Errorf("visited address %q could not be restored", raw)
		}
	}
	for _, raw := range []string{"http://127.0.0.1:18081/", "https://127.0.0.1:18080/"} {
		if d.sessionTabAllowed("local", raw) {
			t.Errorf("unconfigured origin %q could be restored", raw)
		}
	}
}

func TestBrowserTimeZoneSavedPerIdentity(t *testing.T) {
	path := filepath.Join(t.TempDir(), "profiles.dpapi")
	store, err := profile.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	d := &desktopApp{store: store}
	save := func(id string, extra map[string]any) {
		fields := map[string]any{"id": id, "name": id}
		for k, v := range extra {
			fields[k] = v
		}
		d.onBrowserSave(&application.CustomEvent{Data: fields})
	}
	save("east", map[string]any{"timeZone": "Etc/GMT-8"})
	save("other", nil)
	save("east", nil) // Clients predating timeZone can still edit the name.
	save("east", map[string]any{"timeZone": "not-a-zone"})
	store.Close()
	d.store, err = profile.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer d.store.Close()
	if got := d.browserTabOptions("east").TimeZone; got != "Etc/GMT-8" {
		t.Fatalf("reopened zone = %q", got)
	}
	if got := d.browserTabOptions("other").TimeZone; got != "" {
		t.Fatalf("default browser zone = %q", got)
	}
	save("east", map[string]any{"timeZone": "America/New_York"})
	viewFound := false
	for _, v := range d.browserViews() {
		if v.ID == "east" {
			viewFound = v.TimeZone == "America/New_York"
		}
	}
	if !viewFound {
		t.Fatal("edited time zone missing from the browser list")
	}
	save("east", map[string]any{"timeZone": ""})
	if got := d.browserTabOptions("east").TimeZone; got != "" {
		t.Fatalf("reset to Mullvad default returned %q", got)
	}
}
