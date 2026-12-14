//go:build windows

package browserhost

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"testing"
	"time"
)

// Real production window, disposable profile. A page checks only the shape of
// the clipboard gate; it never reads or writes the system clipboard.
func TestInteractiveClipboardDocumentScope(t *testing.T) {
	if os.Getenv("SHANSHUI_MULLVAD_DIR") == "" || !isWebViewTestChild() {
		t.Skip("run with Mullvad on an isolated desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	const probe = `<script>addEventListener('load',async()=>{let result;try{await Clipboard.prototype.readText.call({});result='unexpected'}catch(e){result=e.name};
    if(self===top){window.ownResult=result;window.report()}else{parent.postMessage(result,'*')}});
    window.report=()=>{if(self===top && window.ownResult && window.frameResult)document.title=ownResult+' / '+frameResult};</script>`
	handler := func(frame string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/" {
				w.WriteHeader(http.StatusNoContent)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, "<!doctype html><title>pending</title>", probe)
			if frame != "" {
				fmt.Fprintf(w, `<script>addEventListener('message',e=>{if(e.origin===%q && e.source===frames[0]){window.frameResult=e.data;window.report()}})</script><iframe src=%q></iframe>`, frame, frame)
			}
		}
	}
	frame := httptest.NewServer(handler(""))
	defer frame.Close()
	top := httptest.NewServer(handler(frame.URL))
	defer top.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 70*time.Second)
	defer cancel()
	data := webViewDataDir(t)
	h, err := startHost(ctx, data, browserHostArgs(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err := h.enableMullvad("shanshui.exe", data); err != nil {
		t.Fatal(err)
	}
	opts := PageOptions{KeepLogin: true, Permissions: []string{"clipboard"}, LocalOrigins: []string{top.URL, frame.URL}}
	w, err := h.OpenTunnelWithOptions("scope", "scope", "connected", opts)
	if err != nil {
		t.Fatal(err)
	}
	tab, err := w.createTab("preset", top.URL, opts)
	if err != nil {
		t.Fatal(err)
	}
	p := tab.page
	check := func(want string) {
		t.Helper()
		want += " / NotAllowedError"
		deadline := time.Now().Add(25 * time.Second)
		for time.Now().Before(deadline) {
			if err := pumpUntil(func() bool { h.processMullvadEvents(); return w.chromeTitle() == want }, 9*time.Second); err == nil {
				return
			}
			// A cold profile can load the document before its scripts report.
			// Repeat only the fixture navigation; keep all production policies on.
			if err := p.Reload(); err != nil {
				t.Fatal(err)
			}
		}
		t.Fatalf("clipboard gate title=%q want=%q", w.chromeTitle(), want)
	}
	// Only the authorized document reaches WebIDL's native receiver check.
	check("TypeError")
	// A rejected engine command must not acknowledge revocation; identical input retries.
	id := p.remote.context
	p.remote.context = "nonexistent-test-tab"
	if err := p.SetPermissions(nil); err == nil || p.remote.policyApplied {
		t.Fatal("failed revocation was marked applied")
	}
	p.remote.context = id
	if err := p.SetPermissions(nil); err != nil || !p.remote.policyApplied {
		t.Fatalf("identical revocation did not retry: %v", err)
	}
	if err := w.activeTab().page.Reload(); err != nil {
		t.Fatal(err)
	}
	check("NotAllowedError")
}

func checkTabNativeGrants(t *testing.T, ctx context.Context, origin string, allowed, blocked *Page) uint64 {
	t.Helper()
	var result struct {
		OK        bool   `json:"ok"`
		BrowserID uint64 `json:"browserId"`
	}
	err := allowed.remote.session.Chrome(ctx, `
const {NavigableManager}=ChromeUtils.importESModule('chrome://remote/content/shared/NavigableManager.sys.mjs');
const [a,b]=arguments[0].map(id=>NavigableManager.getBrowsingContextById(id));
const principal=Services.scriptSecurityManager.createContentPrincipal(Services.io.newURI(arguments[1]),a.originAttributes);
const p=Services.perms, grant=p.getForBrowser(principal,'camera',a.browserId);
return {browserId:a.browserId, ok:grant?.capability===p.ALLOW_ACTION && grant.expireTime===0 &&
 p.testForBrowser(principal,'camera',b.browserId)===p.DENY_ACTION && !p.getPermissionObject(principal,'camera',true)};
`, []any{[]string{allowed.remote.context, blocked.remote.context}, origin}, &result)
	if err != nil || !result.OK {
		t.Fatalf("same-origin native grants were not isolated: %+v, %v", result, err)
	}
	return result.BrowserID
}

// Inspect the native permission table without opening any device or reading its data.
func TestMullvadSameOriginNativePermissions(t *testing.T) {
	if os.Getenv("SHANSHUI_MULLVAD_DIR") == "" || !isWebViewTestChild() {
		t.Skip("run with Mullvad on an isolated desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	useAutomationHarness(t)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprint(w, "<!doctype html><title>Local permission fixture</title>")
	}))
	defer fixture.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	data := webViewDataDir(t)
	h, err := startHost(ctx, data, browserHostArgs(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	if err = h.enableMullvad("shanshui.exe", data); err != nil {
		t.Fatal(err)
	}
	opts := PageOptions{KeepLogin: true, LocalOrigins: []string{fixture.URL}}
	w, err := h.OpenTunnelWithOptions("scope", "native", "connected", opts)
	if err != nil {
		t.Fatal(err)
	}
	a, err := w.createTab("A", fixture.URL+"/a", opts)
	if err != nil {
		t.Fatal(err)
	}
	b, err := w.createTab("B", fixture.URL+"/b", opts)
	if err != nil {
		t.Fatal(err)
	}
	if a.page.remote.session != b.page.remote.session {
		t.Fatal("the fixture did not share a session")
	}
	if err = a.page.SetPermissions([]string{"camera"}); err != nil {
		t.Fatal(err)
	}
	checkTabNativeGrants(t, ctx, fixture.URL, a.page, b.page)
	if err = a.page.SetPermissions(nil); err != nil {
		t.Fatal(err)
	}
	if err = b.page.SetPermissions([]string{"camera"}); err != nil {
		t.Fatal(err)
	}
	id := checkTabNativeGrants(t, ctx, fixture.URL, b.page, a.page)
	w.CloseActiveTab()
	var cleared bool
	err = pumpUntil(func() bool {
		err := a.page.remote.session.Chrome(ctx, `const p=Services.scriptSecurityManager.createContentPrincipal(Services.io.newURI(arguments[0]),{});return !Services.perms.getForBrowser(p,'camera',arguments[1]);`, []any{fixture.URL, id}, &cleared)
		return err == nil && cleared
	}, 3*time.Second)
	if err != nil {
		t.Fatal("closed tab kept its native camera grant")
	}
}
