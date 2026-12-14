//go:build windows

package browserhost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	com "github.com/shanshuiapi/shanshui-zifang/internal/webview2/com"
)

func waitQuiet(ms int) {
	deadline := time.Now().Add(time.Duration(ms) * time.Millisecond)
	for time.Now().Before(deadline) {
		if !pumpOnce() {
			time.Sleep(5 * time.Millisecond)
		}
	}
}

func cookieValue(t *testing.T, page *Page) string {
	t.Helper()
	raw, err := page.executeScript("document.cookie")
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func waitScriptValue(t *testing.T, page *Page, script, want string) {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		raw, err := page.executeScript(script)
		if err == nil {
			last = raw
			if strings.Contains(raw, want) {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("script %q never reached %q; last = %q", script, want, last)
}

func TestPrivacyProfileAndPermissions(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("page:" + r.Host + r.URL.Path))
	}))
	defer server.Close()
	proxy := startRoutingProxy(t, server.Listener.Addr().String())

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	host, err := startHost(ctx, webViewDataDir(t), proxyHostArgs(proxy), false)
	if err != nil {
		t.Fatalf("start host: %v", err)
	}
	defer host.Close()

	// Persistent tunnel profile: cookie survives closing and reopening the tab.
	keepOpts := PageOptions{
		SiteName: "keep", Identity: "tunnel-keep", URL: "http://keep.test/", KeepLogin: true,
	}
	first, err := host.OpenWithOptions(keepOpts)
	if err != nil {
		t.Fatal(err)
	}
	waitPageText(t, first, "page:keep.test/")
	if _, err := first.executeScript("document.cookie='persist=1; path=/; max-age=3600'"); err != nil {
		t.Fatal(err)
	}
	if cookie := cookieValue(t, first); !strings.Contains(cookie, "persist=1") {
		t.Fatalf("cookie was not set before close: %q", cookie)
	}
	host.ReleasePage(first)
	waitQuiet(2000)

	second, err := host.OpenWithOptions(keepOpts)
	if err != nil {
		t.Fatal(err)
	}
	waitPageText(t, second, "page:keep.test/")
	if cookie := cookieValue(t, second); !strings.Contains(cookie, "persist=1") {
		t.Fatalf("persistent profile lost cookie: %q", cookie)
	}
	host.ReleasePage(second)
	waitQuiet(500)

	// InPrivate profile: cookie must not survive closing the tab.
	ephemeral := PageOptions{
		SiteName: "ephemeral", Identity: "tunnel-keep", URL: "http://ephemeral.test/", KeepLogin: false,
	}
	eph1, err := host.OpenWithOptions(ephemeral)
	if err != nil {
		t.Fatal(err)
	}
	waitPageText(t, eph1, "page:ephemeral.test/")
	if _, err := eph1.executeScript("document.cookie='temp=1; path=/; max-age=3600'"); err != nil {
		t.Fatal(err)
	}
	host.ReleasePage(eph1)
	waitQuiet(800)

	eph2, err := host.OpenWithOptions(ephemeral)
	if err != nil {
		t.Fatal(err)
	}
	waitPageText(t, eph2, "page:ephemeral.test/")
	if cookie := cookieValue(t, eph2); strings.Contains(cookie, "temp=1") {
		t.Fatalf("inprivate profile retained cookie: %q", cookie)
	}

	// A site explicitly allowed notifications receives a grant; a site without
	// the permission is denied. Different origins avoid WebView2 permission
	// caching between the two pages.
	allowPage, err := host.OpenWithOptions(PageOptions{
		SiteName: "notify-allow", Identity: "tunnel-perm", URL: "http://notify-allow.test/",
		KeepLogin: true, Permissions: []string{"notifications"},
	})
	if err != nil {
		t.Fatal(err)
	}
	waitPageText(t, allowPage, "page:notify-allow.test/")
	if _, err := allowPage.executeScript("window.__perm='pending'; Notification.requestPermission().then(r=>{window.__perm=r});"); err != nil {
		t.Fatal(err)
	}
	waitScriptValue(t, allowPage, "window.__perm", "granted")

	denyPage, err := host.OpenWithOptions(PageOptions{
		SiteName: "notify-deny", Identity: "tunnel-perm", URL: "http://notify-deny.test/", KeepLogin: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	waitPageText(t, denyPage, "page:notify-deny.test/")
	if _, err := denyPage.executeScript("window.__perm='pending'; Notification.requestPermission().then(r=>{window.__perm=r});"); err != nil {
		t.Fatal(err)
	}
	waitScriptValue(t, denyPage, "window.__perm", "denied")

	allowed := &Page{allowedPermissions: permissionSet([]string{"camera", "clipboard_read", "notifications"})}
	if !allowed.allowsPermission(com.COREWEBVIEW2_PERMISSION_KIND_CAMERA) {
		t.Fatal("camera permission should be allowed")
	}
	if !allowed.allowsPermission(com.COREWEBVIEW2_PERMISSION_KIND_CLIPBOARD_READ) {
		t.Fatal("clipboard permission should be allowed")
	}
	if allowed.allowsPermission(com.COREWEBVIEW2_PERMISSION_KIND_MICROPHONE) {
		t.Fatal("microphone permission should stay denied")
	}
	if (&Page{}).allowsPermission(com.COREWEBVIEW2_PERMISSION_KIND_CAMERA) {
		t.Fatal("zero-value page must deny permissions")
	}
}
