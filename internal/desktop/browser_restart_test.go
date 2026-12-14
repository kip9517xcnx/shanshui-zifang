package desktop

import (
	"path/filepath"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserclient"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
	"github.com/shanshuiapi/shanshui-zifang/internal/browsersession"
	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

func TestBrowserCrashQueueClosesOnlyMatchingPreset(t *testing.T) {
	d := &desktopApp{browserTunnelHost: map[string]string{"a": "a"}}
	slot := d.browserSlotLocked("a")
	host := &browserclient.Host{}
	slot.browserID, slot.host = "a", host
	for _, id := range []string{"persistent", "temporary", ""} {
		d.rememberBrowserSiteLocked(OpenBrowserRequest{BrowserID: "a", TunnelID: "a", SiteID: id, SiteName: "same", URL: "https://site.test/"}, id != "temporary")
	}
	d.rememberBrowserSiteLocked(OpenBrowserRequest{BrowserID: "b", TunnelID: "b", SiteID: "temporary", SiteName: "same", URL: "https://another.test/"}, true)
	if len(d.browserSites) != 4 {
		t.Fatal("collapsed unrelated presets")
	}
	closeTab := func(siteID *string, name string, duplicate bool) {
		d.recordBrowserState(host, browserclient.TunnelState{TunnelID: "a", TabClosed: true, SiteID: siteID, TabName: name, SiteStillOpen: duplicate})
	}
	private := "temporary"
	closeTab(&private, "same", true)
	if len(d.browserSites) != 4 {
		t.Fatal("duplicate removed the live preset")
	}
	closeTab(&private, "same", false)
	if len(d.browserOrder) != 3 {
		t.Fatal("wrong close count", d.browserOrder)
	}
	for _, r := range d.browserSites {
		if r.BrowserID == "a" && r.SiteID == private {
			t.Fatal("closed private preset retained")
		}
	}
	unsaved := ""
	closeTab(&unsaved, "same", false)
	if len(d.browserOrder) != 2 || d.browserSites[d.browserOrder[0]].SiteID != "persistent" {
		t.Fatal("unsaved namesake removed preset")
	}
	closeTab(nil, "same", false)
	if len(d.browserOrder) != 1 || d.browserSites[d.browserOrder[0]].BrowserID != "b" {
		t.Fatal("legacy close crossed browser boundary")
	}
}

func TestBrowserCrashRespectsTemporaryAndRestoreChoices(t *testing.T) {
	root := t.TempDir()
	store, err := profile.Open(filepath.Join(root, "profile.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	session, err := browsersession.Open(filepath.Join(root, "session.dpapi"))
	if err != nil {
		t.Fatal(err)
	}
	d := &desktopApp{store: store, session: session}
	b := route.Browser{ID: "a", SessionRestoreMode: route.SessionRestoreAlways}
	if err := store.PutBrowser(b); err != nil {
		t.Fatal(err)
	}
	persistent := OpenBrowserRequest{BrowserID: b.ID, TunnelID: b.ID, SiteName: "same", SiteID: "persistent", URL: "https://persistent.test"}
	private := OpenBrowserRequest{BrowserID: b.ID, TunnelID: b.ID, SiteName: "same", SiteID: "private", URL: "https://temporary.test"}
	tabs := []browserprotocol.TabSnapshot{{Name: persistent.SiteName, SiteID: persistent.SiteID, URL: persistent.URL, KeepLogin: true}, {Name: private.SiteName, SiteID: private.SiteID, URL: private.URL}}
	d.rememberBrowserSiteLocked(persistent, true)
	d.rememberBrowserSiteLocked(private, false)
	for _, req := range d.browserSites {
		if req.URL != "" {
			t.Fatal("queued a URL in parallel to encrypted session")
		}
	}
	d.updateTunnelSession(b.ID, tabs)
	if got := session.Tabs(b.ID); len(got) != 1 || got[0].SiteID != persistent.SiteID {
		t.Fatal("private URL survived", got)
	}
	if got := d.browserRestartRequestsLocked(b.ID); len(got) != 0 {
		t.Fatal("replayed the old click on top of restored session", got)
	}
	b.RestoreTemporaryTabs = true
	b.SessionRestoreMode = route.SessionRestoreAsk
	if err := store.PutBrowser(b); err != nil {
		t.Fatal(err)
	}
	d.updateTunnelSession(b.ID, tabs)
	if got := session.Tabs(b.ID); len(got) != 2 || got[1].KeepLogin {
		t.Fatal("opted-in private row lost", got)
	}
	d.clearTunnelSession(b.ID)
	if len(d.browserRestartRequestsLocked(b.ID)) != 0 {
		t.Fatal("declined prompt still replayed site clicks")
	}
	d.session = nil
	d.rememberBrowserSiteLocked(persistent, true)
	d.rememberBrowserSiteLocked(private, false)
	if err := store.PutSite(profile.Site{BrowserID: b.ID, ID: persistent.SiteID, Name: persistent.SiteName, URL: persistent.URL, LoginMode: "persist"}); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []route.BrowserSessionRestoreMode{route.SessionRestoreAsk, route.SessionRestoreNever, route.SessionRestoreAlways} {
		b.SessionRestoreMode = mode
		if err := store.PutBrowser(b); err != nil {
			t.Fatal(err)
		}
		got := d.browserRestartRequestsLocked(b.ID)
		if mode == route.SessionRestoreAlways {
			if len(got) != 1 || got[0] != persistent {
				t.Fatal("legacy fallback must keep only the persistent preset", got)
			}
		} else if len(got) != 0 {
			t.Fatal("legacy fallback bypassed restore preference", mode, got)
		}
	}
	if err := store.PutSite(profile.Site{BrowserID: b.ID, ID: persistent.SiteID, Name: persistent.SiteName, URL: persistent.URL, LoginMode: "ephemeral"}); err != nil {
		t.Fatal(err)
	}
	if len(d.browserRestartRequestsLocked(b.ID)) != 0 {
		t.Fatal("persisted site was changed to private during recovery")
	}
}
