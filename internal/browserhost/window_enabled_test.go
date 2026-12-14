//go:build windows

package browserhost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

var procIsWindowEnabled = windows.NewLazySystemDLL("user32.dll").NewProc("IsWindowEnabled")

func windowEnabled(hwnd uintptr) bool {
	r, _, _ := procIsWindowEnabled.Call(hwnd)
	return r != 0
}

func TestTunnelWindowStaysEnabled(t *testing.T) {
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
	window, err := host.OpenTunnelWithOptions("t1", "隧道", "connected", PageOptions{
		AllowHosts: []string{"site.test"}, KeepLogin: true, AllowExternal: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if !windowEnabled(window.window.hwnd) {
		t.Fatal("tunnel window was disabled right after creation")
	}
	if err := window.openTab("标签", "http://site.test/", PageOptions{
		AllowHosts: []string{"site.test"}, KeepLogin: true, AllowExternal: true,
	}); err != nil {
		t.Fatal(err)
	}
	tab := window.tabs[len(window.tabs)-1]
	waitPageText(t, tab.page, "ok")
	if !windowEnabled(window.window.hwnd) {
		t.Fatal("tunnel window became disabled after opening a tab")
	}

	// A user-gesture popup uses NewWindowRequested and queues a tab.
	if _, err := tab.page.executeScript("window.open('http://site.test/other')"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && len(window.tabs) < 3 {
		if !pumpOnce() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if !windowEnabled(window.window.hwnd) {
		t.Fatal("tunnel window became disabled after a NewWindowRequested popup")
	}
}
