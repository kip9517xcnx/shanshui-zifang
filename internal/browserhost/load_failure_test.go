//go:build windows

package browserhost

import (
	"strings"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
)

func TestNavigationRetryKeepsDocumentTargetAndMethod(t *testing.T) {
	const full = "https://site.test/page?q=1#section"
	var n mullvadNavigation
	n.track("a", full, "", true)
	n.track("a", "https://site.test/page?q=1", "GET", false)
	if n.url != full || n.method != "GET" || !n.routeInterrupted {
		t.Fatalf("GET target lost: %+v", n)
	}
	n.track("b", full, "POST", false)
	n.track("b", "https://site.test/result", "GET", false)
	if n.method != "POST" || n.routeInterrupted || n.url != "https://site.test/result" {
		t.Fatalf("must not replay a form or its redirect: %+v", n)
	}
	for _, target := range []string{"https://site.test/page?q=2", "https://site.test:81/page?q=1", "https://other.test/page?q=1"} {
		if sameRequestURL(full, target) {
			t.Errorf("unrelated request matched %s", target)
		}
	}
	if strings.Contains(connectionLostHTML(full, "连接中断", "不会重新发送", false, false), loadRetryPrefix) {
		t.Fatal("unsafe retry action on a failed POST")
	}
}

func TestPageRetryIsScopedToFailedRequest(t *testing.T) {
	for _, tc := range []struct {
		kind        failureKind
		get, manual bool
		status      string
		want        bool
	}{
		{routeUnavailable, true, false, "connected", true}, {routeUnavailable, true, false, "retrying", false}, {siteUnavailable, true, false, "connected", false}, {siteUnavailable, true, true, "connected", true}, {routeUnavailable, false, true, "connected", false}, {engineUnavailable, true, false, "connected", false},
	} {
		f := pageLoadFailure{kind: tc.kind, canRetry: tc.get, manualRetry: tc.manual}
		if got := f.retryPending(tc.status); got != tc.want {
			t.Errorf("%+v: want %t", tc, tc.want)
		}
	}
}

func TestHomePresetUsesClickedSiteSettings(t *testing.T) {
	const target = "https://site.test/entry"
	policy, err := NewNavigationPolicy("http://127.0.0.1/")
	if err != nil {
		t.Fatal(err)
	}
	w := &TunnelWindow{home: browserprotocol.HomeData{Bookmarks: []browserprotocol.HomeLink{
		{Name: "持久", URL: target, Site: &browserprotocol.SiteSettings{ID: "1", KeepLogin: true}},
		{Name: "临时", URL: target, Site: &browserprotocol.SiteSettings{ID: "2", Permissions: []string{"camera"}, AllowWebRTC: true}},
	}}}
	p := &Page{tunnelID: "browser", policy: policy, keepLogin: true, allowExternal: true, host: &Host{tunnelWindows: map[string]*TunnelWindow{"browser": w}}}
	p.handleHomeURL(target, "2")
	p.handleHomeURL(target, "removed")
	if len(w.pendingPopups) != 1 {
		t.Fatalf("expected only the current preset, got %d opens", len(w.pendingPopups))
	}
	got := w.pendingPopups[0]
	if got.name != "临时" || got.opts.KeepLogin || !got.opts.AllowWebRTC || !got.opts.AllowExternal || len(got.opts.Permissions) != 1 || got.opts.Permissions[0] != "camera" {
		t.Fatalf("wrong preset options: %+v", got)
	}
	if !p.childTabOptions().KeepLogin {
		t.Fatal("preset overwrote popup inheritance")
	}
}
