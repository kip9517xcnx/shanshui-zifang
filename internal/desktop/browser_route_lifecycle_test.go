package desktop

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserclient"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserruntime"
	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

func TestBrowserIOOnlyWaitsForItsOwnInstance(t *testing.T) {
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	d := &desktopApp{store: store}
	blocked := make(chan struct{})
	resume := make(chan struct{})
	finished := make(chan struct{})
	go func() {
		defer close(finished)
		unlock := d.lockBrowser("a")
		defer unlock()
		_ = d.browserIOLocked(func() error {
			close(blocked)
			<-resume
			return nil
		})
	}()
	<-blocked
	save := func(id string) <-chan error {
		done := make(chan error, 1)
		go func() { done <- d.saveBrowserConfig(route.Browser{ID: id}) }()
		return done
	}
	same, neighbor := save("a"), save("b")
	select {
	case err := <-neighbor:
		if err != nil {
			t.Error(err)
		}
	case <-time.After(3 * time.Second):
		t.Error("a slow command blocked a different instance")
	}
	if _, ok := d.browserByID("a"); ok {
		t.Error("same-instance edit raced the command")
	}
	if d.browserLifecycle.TryLock() {
		d.browserLifecycle.Unlock()
		t.Error("stop-all could retire a live instance during startup")
	}
	close(resume)
	<-finished
	select {
	case err := <-same:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("same-instance edit did not resume")
	}
	d.closeAllBrowserHosts()
	d.syncBrowserRouteStatus("a")
	d.recordBrowserState(&browserclient.Host{}, browserclient.TunnelState{TunnelID: "b", Closed: true})
	d.closeIdleBrowserHost("a")
	d.autoRestartBrowserHost("a")
	if len(d.browserHosts) != 0 {
		t.Fatal("stop-all retained an instance")
	}
}

func TestBrowserRebindReleasesOnlyItsOldRoute(t *testing.T) {
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	for _, id := range []string{"old", "new"} {
		if err := store.PutRoute(route.Route{ID: id, Hops: []route.RouteHop{{Kind: route.HopTor, ID: route.HopTor}}}); err != nil {
			t.Fatal(err)
		}
	}
	d := &desktopApp{store: store, routeManager: route.NewManager(nil), browserRuntimes: make(map[string]*browserruntime.Runtime)}
	d.routeManager.SetSnapshot(d.routeSnapshot())
	d.routeManager.SetTorStarter(func(context.Context, string, chain.Dialer, bool, func(int, string)) (route.TorClient, error) {
		return &torPageTestClient{done: make(chan struct{})}, nil
	})
	t.Cleanup(d.closeAllBrowserHosts)
	start := func(browser route.Browser) *browserruntime.Runtime {
		t.Helper()
		d.browserMu.Lock()
		defer d.browserMu.Unlock()
		rt, err := d.ensureBrowserRuntimeLocked(browser)
		if err != nil {
			t.Fatal(err)
		}
		return rt
	}
	a, b := route.Browser{ID: "a", RouteID: "old"}, route.Browser{ID: "b", RouteID: "old"}
	if err := d.saveBrowserConfig(a); err != nil {
		t.Fatal(err)
	}
	old, neighbor := start(a), start(b)
	if start(a) != old {
		t.Fatal("unchanged binding lost its live session")
	}
	d.browserMu.Lock()
	slot := d.browserSlotLocked(a.ID)
	slot.browserID, slot.host = a.ID, &browserclient.Host{}
	d.browserMu.Unlock()
	// The running window must keep its current binding and proxy.
	a.RouteID = "new"
	err = d.saveBrowserConfig(a)
	d.browserMu.Lock()
	slot.host = nil
	d.browserMu.Unlock()
	if current, _ := d.browserByID(a.ID); err == nil || current.RouteID != "old" || d.browserRuntimeByID(a.ID) != old {
		t.Fatal("an open window changed route")
	}
	// A stopped controller may still have a cached route. Rebinding closes its
	// lease before a new controller can acquire the same session key.
	if err := d.saveBrowserConfig(a); err != nil {
		t.Fatal(err)
	}
	if _, present := d.routeManager.Session(old.SessionKey()); present || d.browserRuntimeByID(a.ID) != nil {
		t.Fatal("old route still owns the browser session key")
	}
	current := start(a)
	if current.Session() == old.Session() || current.Session().RouteID() != "new" || current.SessionKey() != old.SessionKey() {
		t.Fatalf("reopened browser used the wrong route: %+v", current.Status())
	}
	if session, _ := d.routeManager.Session(neighbor.SessionKey()); session != neighbor.Session() {
		t.Fatal("rebinding one browser released its neighbor")
	}
	// Also discard a cached binding when the configuration was updated via
	// another store operation before this open.
	a.RouteID = ""
	if err := store.PutBrowser(a); err != nil {
		t.Fatal(err)
	}
	if local := start(a); !local.LocalOnly() || local.Session() != nil {
		t.Fatal("a local-only browser inherited the previous external link")
	}
	if _, present := d.routeManager.Session(old.SessionKey()); present {
		t.Fatal("switching to local-only kept the old route alive")
	}
}

func TestFixedLocalBrowserCannotClaimAnExternalRoute(t *testing.T) {
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	d := &desktopApp{store: store}
	reserved := route.Browser{ID: route.LocalBrowserID, RouteID: "old-binding"}
	if err := store.PutBrowser(reserved); err != nil {
		t.Fatal(err)
	}
	if v := d.browserViews()[0]; !v.FixedLocal || !v.LocalOnly || v.RouteID != "" || v.RouteName != "" {
		t.Fatal("legacy local-only instance advertised external access", v)
	}
	if err := d.saveBrowserConfig(reserved); err == nil {
		t.Fatal("saved external route on the reserved identity")
	}
	slot := d.browserSlotLocked("")
	slot.host, slot.browserID = &browserclient.Host{}, reserved.ID
	reserved.RouteID, reserved.Name = "", "local"
	if err := d.saveBrowserConfig(reserved); err != nil || slot.host == nil {
		t.Fatal("could not correct the legacy binding without dropping the local host", err)
	}
	if err := d.saveBrowserConfig(route.Browser{ID: "custom", RouteID: "new"}); err != nil {
		t.Fatal(err)
	}
	if browser, ok := d.browserByID("custom"); !ok || browser.RouteID != "new" {
		t.Fatal("ordinary browser binding affected")
	}
}

func TestBrowserOpenCannotFollowUnexpectedRebind(t *testing.T) {
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	d := &desktopApp{store: store, browserDataDir: t.TempDir()}
	if err := d.saveBrowserConfig(route.Browser{ID: "a", RouteID: "first"}); err != nil {
		t.Fatal(err)
	}
	old := OpenBrowserRequest{BrowserID: "a", TunnelID: "a", URL: "https://example.test/", ExpectedRouteID: "first"}
	d.browserSites = map[string]OpenBrowserRequest{"first": old, "other": {BrowserID: "b", TunnelID: "b"}}
	d.browserOrder = []string{"first", "other"}
	slot := d.browserHosts["a"]
	slot.restartTimer = time.AfterFunc(time.Minute, func() {})
	defer slot.restartTimer.Stop()
	if err := d.saveBrowserConfig(route.Browser{ID: "a", RouteID: "second"}); err != nil {
		t.Fatal(err)
	}
	if slot.restartTimer != nil || !slices.Equal(d.browserOrder, []string{"other"}) || len(d.browserSites) != 1 {
		t.Fatal("rebind failed to discard just the old route's pending requests")
	}
	if err := d.openBrowserHost(old); err == nil || !strings.Contains(err.Error(), "链路已变更") {
		t.Fatal("stale launch was not rejected before acquiring the new route", err)
	}
}

func TestUnwritableBrowserDirectoryDoesNotAcquireRoute(t *testing.T) {
	store, err := profile.Open(filepath.Join(t.TempDir(), "profiles.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(store.Close)
	browser := route.Browser{ID: "local-test", Name: "Browser"}
	if err := store.PutBrowser(browser); err != nil {
		t.Fatal(err)
	}
	blocked := filepath.Join(t.TempDir(), "not-a-directory")
	if err := os.WriteFile(blocked, []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	d := &desktopApp{store: store, routeManager: route.NewManager(nil), browserDataDir: blocked, browserRuntimes: make(map[string]*browserruntime.Runtime)}
	err = d.openBrowserHost(OpenBrowserRequest{BrowserID: browser.ID})
	if err == nil || d.browserRuntimeByID(browser.ID) != nil {
		t.Fatalf("failed browser open kept a runtime: err=%v", err)
	}
}
