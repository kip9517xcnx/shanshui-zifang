//go:build windows

package browserhost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"
	"unsafe"
)

func TestChromeClickHitPath(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("chrome-click-site"))
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	host, err := startHost(ctx, webViewDataDir(t), privacyBrowserArgs, false)
	if err != nil {
		t.Fatalf("start host: %v", err)
	}
	defer host.Close()
	window, err := host.OpenTunnelWithOptions("t1", "点击测试", "connected", PageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if err := window.openTab("测试站点", server.URL, PageOptions{}); err != nil {
		t.Fatal(err)
	}
	controller2 := window.tabs[1].page.controller.GetICoreWebView2Controller2()
	if controller2 == nil {
		t.Fatal("ICoreWebView2Controller2 is unavailable")
	}
	background, err := controller2.GetDefaultBackgroundColor()
	controller2.Vtbl.Release.Call(uintptr(unsafe.Pointer(controller2)))
	if err != nil {
		t.Fatalf("get default background: %v", err)
	}
	red, green, blue := window.backgroundRGB()
	if background.A != 255 || background.R != red || background.G != green || background.B != blue {
		t.Fatalf("default background = %+v, want A=255 R=%d G=%d B=%d", background, red, green, blue)
	}
	waitPageText(t, window.tabs[1].page, "chrome-click-site")
	if window.active != 1 {
		t.Fatalf("active after open = %d", window.active)
	}

	// Switch to the start page through the custom tab hit path.
	home := window.tabHits(window.tabLayout())[0].rect
	clickChrome(window, home.Left+20, home.Top+10)
	if window.active != 0 {
		t.Fatalf("home tab click active = %d", window.active)
	}

	// Switch back to the site tab without touching its close button.
	siteHit := window.tabHits(window.tabLayout())[1]
	clickChrome(window, siteHit.rect.Left+30, siteHit.rect.Top+10)
	if window.active != 1 {
		t.Fatalf("site tab click active = %d", window.active)
	}

	// Click the strip button, then close the new tab using its own close button.
	add := window.tabLayout().newTab.rect
	clickChrome(window, (add.Left+add.Right)/2, (add.Top+add.Bottom)/2)
	if len(window.tabs) != 3 || window.active != 2 || !window.activeTab().blank || !window.addressEditing {
		t.Fatalf("click +: tabs=%d active=%d editing=%v", len(window.tabs), window.active, window.addressEditing)
	}
	closeHit := window.tabHits(window.tabLayout())[2].closeRect
	clickChrome(window, (closeHit.Left+closeHit.Right)/2, (closeHit.Top+closeHit.Bottom)/2)
	if len(window.tabs) != 2 || window.active != 1 {
		t.Fatalf("close new tab: tabs=%d active=%d", len(window.tabs), window.active)
	}

	// Scroll back to the first tab, then use the pinned + to open and reveal the last one.
	for window.tabLayout().maxScroll == 0 {
		window.createBlankTab()
	}
	window.activateTab(0)
	count := len(window.tabs)
	add = window.tabLayout().newTab.rect
	clickChrome(window, (add.Left+add.Right)/2, (add.Top+add.Bottom)/2)
	if len(window.tabs) != count+1 || window.active != count || window.tabScroll != window.tabLayout().maxScroll {
		t.Fatalf("click + with tabs scrolled: tabs=%d active=%d scroll=%d", len(window.tabs), window.active, window.tabScroll)
	}
}

func clickChrome(w *TunnelWindow, x, y int32) {
	lparam := uintptr(uint16(y))<<16 | uintptr(uint16(x))
	procSendMessageW.Call(w.window.hwnd, wmLButtonDown, 0, lparam)
	procSendMessageW.Call(w.window.hwnd, wmLButtonUp, 0, lparam)
	for i := 0; i < 20; i++ {
		if !pumpOnce() {
			time.Sleep(5 * time.Millisecond)
		}
	}
}
