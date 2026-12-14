//go:build windows

package browserhost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// A blank tab created by the plus button focuses the address bar and navigates
// itself when an address is typed.
func TestBlankTabNavigatesTypedAddress(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>空白标签</title></head><body>ok:` + r.URL.Path + `</body></html>`))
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
	window, err := host.OpenTunnelWithOptions("t1", "隧道", "connected", PageOptions{
		AllowExternal: true,
		AllowHosts:    []string{"blank.test"},
	})
	if err != nil {
		t.Fatal(err)
	}
	window.createBlankTab()
	if len(window.tabs) != 2 {
		t.Fatalf("blank tab count = %d, want 2", len(window.tabs))
	}
	tab := window.tabs[1]
	if !tab.blank || tab.url != "" || tab.page != nil {
		t.Fatalf("new tab = %+v, want a blank tab", tab)
	}
	if !window.addressEditing {
		t.Fatal("blank tab did not focus the address bar")
	}
	window.setAddressEditText("http://blank.test/blank")
	window.commitAddressEdit()
	waitPageText(t, tab.page, "ok:/blank")
	if !strings.HasSuffix(tab.url, "/blank") {
		t.Fatalf("blank tab url = %q", tab.url)
	}
	if tab.blank {
		t.Fatal("blank flag was not cleared after navigation")
	}
	if got := window.addressEditText(); !strings.HasSuffix(got, "/blank") {
		t.Fatalf("address bar = %q", got)
	}
}

// A URL typed on the start page opens a new tab, but the typed host still goes
// through the normal whitelist/prompt rules instead of becoming an allowed
// initial origin.
func TestTypedAddressOnHomeTabUsesPrompt(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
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
	window, err := host.OpenTunnelWithOptions("t1", "隧道", "connected", PageOptions{AllowExternal: true})
	if err != nil {
		t.Fatal(err)
	}
	window.beginAddressEdit()
	if !window.addressEditing {
		t.Fatal("address edit did not start on the home tab")
	}
	window.setAddressEditText("http://external.example.com/")
	window.commitAddressEdit()

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if len(window.tabs) == 2 && window.tabs[1].page.pendingHost == "external.example.com" {
			break
		}
		if !pumpOnce() {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if len(window.tabs) != 2 {
		t.Fatalf("typed address created %d tabs, want 2", len(window.tabs))
	}
	if !window.tabs[0].home {
		t.Fatal("home tab was replaced by the typed address")
	}
	if got := window.tabs[1].page.pendingHost; got != "external.example.com" {
		t.Fatalf("typed external host did not reach the prompt: %q", got)
	}
}

// A tab label follows the live document title, not the configured site name.
func TestTunnelTabShowsDocumentTitle(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		title := "真实标题"
		if r.URL.Path == "/two" {
			title = "第二标题"
		}
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>` + title + `</title></head><body>ok:` + r.URL.Path + `</body></html>`))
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
	window, err := host.OpenTunnelWithOptions("t1", "隧道", "connected", PageOptions{AllowExternal: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := window.openTab("测试站点", server.URL+"/", PageOptions{AllowExternal: true}); err != nil {
		t.Fatal(err)
	}
	page := window.tabs[1].page
	waitPageText(t, page, "ok:/")

	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && window.tabs[1].title != "真实标题" {
		if !pumpOnce() {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if got := window.tabs[1].title; got != "真实标题" {
		t.Fatalf("tab title = %q, want 真实标题", got)
	}
	if got := tabDisplayTitle(window.tabs[1]); got != "真实标题" {
		t.Fatalf("display title = %q, want 真实标题", got)
	}
	if got := window.chromeTitle(); got != "真实标题" {
		t.Fatalf("chrome title = %q, want 真实标题", got)
	}
	buffer := make([]uint16, 256)
	procGetWindowTextW.Call(window.window.hwnd, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	if got := windows.UTF16ToString(buffer); got != "真实标题" {
		t.Fatalf("native window title = %q, want 真实标题", got)
	}

	// A live title change must leave tab rectangles and close targets in place.
	before := window.tabHits(window.tabLayout())
	longTitle := strings.Repeat("动态标题", 20)
	if _, err := page.executeScript("document.title='动态标题'.repeat(20)"); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) && window.tabs[1].title != longTitle {
		if !pumpOnce() {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if got := window.tabs[1].title; got != longTitle {
		t.Fatalf("dynamic title = %q, want %q", got, longTitle)
	}
	if after := window.tabHits(window.tabLayout()); !slices.Equal(before, after) {
		t.Fatalf("title update moved hit targets: before=%+v after=%+v", before, after)
	}

	// Typing a new address navigates the active tab through the normal policy.
	window.beginAddressEdit()
	if !window.addressEditing {
		t.Fatal("address edit did not start")
	}
	window.setAddressEditText(server.URL + "/two")
	window.commitAddressEdit()
	if window.addressEditing {
		t.Fatal("address edit did not commit")
	}
	waitPageText(t, page, "ok:/two")
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if window.tabs[1].title == "第二标题" && strings.HasSuffix(window.tabs[1].url, "/two") {
			break
		}
		if !pumpOnce() {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if got := window.tabs[1].title; got != "第二标题" {
		t.Fatalf("title after navigation = %q, want 第二标题", got)
	}
	if got := window.addressEditText(); !strings.HasSuffix(got, "/two") {
		t.Fatalf("address bar = %q, want the /two URL", got)
	}

	// A same-document history update must update the address bar as well.
	if _, err := page.executeScript("history.pushState({}, '', '/spa')"); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if strings.HasSuffix(window.tabs[1].url, "/spa") {
			break
		}
		if !pumpOnce() {
			time.Sleep(10 * time.Millisecond)
		}
	}
	if got := window.addressEditText(); !strings.HasSuffix(got, "/spa") {
		t.Fatalf("address bar after pushState = %q, want the /spa URL", got)
	}
}
