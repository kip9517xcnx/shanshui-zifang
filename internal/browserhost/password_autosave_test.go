//go:build windows

package browserhost

import (
	"context"
	"runtime"
	"testing"
	"time"
	"unsafe"
)

func TestTunnelProfileEnablesPasswordAutosave(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	host, err := startHost(ctx, webViewDataDir(t), privacyBrowserArgs, false)
	if err != nil {
		t.Fatalf("start host: %v", err)
	}
	defer host.Close()
	window, err := host.OpenTunnelWithOptions("t1", "密码测试", "connected", PageOptions{})
	if err != nil {
		t.Fatal(err)
	}
	page := window.tabs[0].page
	webview13 := page.webview.GetICoreWebView2_13()
	if webview13 == nil {
		t.Fatal("ICoreWebView2_13 unavailable")
	}
	defer webview13.Vtbl.Release.Call(uintptr(unsafe.Pointer(webview13)))
	profile, err := webview13.GetProfile()
	if err != nil || profile == nil {
		t.Fatalf("GetProfile: %v", err)
	}
	defer profile.Vtbl.Release.Call(uintptr(unsafe.Pointer(profile)))
	profile6 := profile.GetICoreWebView2Profile6()
	if profile6 == nil {
		t.Fatal("ICoreWebView2Profile6 unavailable (WebView2 runtime too old)")
	}
	defer profile6.Vtbl.Release.Call(uintptr(unsafe.Pointer(profile6)))
	enabled, err := profile6.GetIsPasswordAutosaveEnabled()
	if err != nil {
		t.Fatalf("GetIsPasswordAutosaveEnabled: %v", err)
	}
	if !enabled {
		t.Fatal("password autosave is not enabled for a persistent tunnel profile")
	}
}
