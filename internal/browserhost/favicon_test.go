//go:build windows

package browserhost

import (
	"context"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"
)

func TestFaviconIconFromImage(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	img := image.NewNRGBA(image.Rect(0, 0, 16, 16))
	for y := 0; y < 16; y++ {
		for x := 0; x < 16; x++ {
			img.SetNRGBA(x, y, color.NRGBA{R: 0, G: 103, B: 192, A: 255})
		}
	}
	icon := createFaviconIcon(img)
	if icon == 0 {
		t.Fatal("createFaviconIcon returned 0")
	}
	destroyTaskbarIcon(icon)
}

func TestFaviconIconRejectsOversizeImage(t *testing.T) {
	img := image.NewNRGBA(image.Rect(0, 0, 512, 512))
	if icon := createFaviconIcon(img); icon != 0 {
		destroyTaskbarIcon(icon)
		t.Fatal("oversize favicon should be rejected")
	}
}

func TestTunnelFaviconCanBeReadRepeatedly(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/icon.png" {
			w.Header().Set("Content-Type", "image/png")
			icon := image.NewRGBA(image.Rect(0, 0, 16, 16))
			icon.Set(0, 0, color.RGBA{G: 255, A: 255})
			_ = png.Encode(w, icon)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<!doctype html><link rel="icon" href="/icon.png"><p>favicon fixture</p>`))
	}))
	defer server.Close()

	host, err := startHost(context.Background(), webViewDataDir(t), privacyBrowserArgs, false)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	window, err := host.OpenTunnelWithOptions("favicon-test", "Favicon", "connected", PageOptions{LocalOrigins: []string{server.URL}})
	if err != nil {
		t.Fatal(err)
	}
	if err := window.openTab("Favicon fixture", server.URL, PageOptions{}); err != nil {
		t.Fatal(err)
	}
	tab := window.tabs[1]
	waitPageText(t, tab.page, "favicon fixture")
	if err := pumpUntil(func() bool { return tab.favicon != 0 && !tab.faviconPending }, 8*time.Second); err != nil {
		t.Fatal("WebView2 did not provide a favicon", err)
	}
	for i := 0; i < 3; i++ {
		previous := tab.favicon
		window.requestFavicon(tab)
		if err := pumpUntil(func() bool { return tab.favicon != previous && !tab.faviconPending }, 5*time.Second); err != nil {
			t.Fatal("WebView2 did not complete a second favicon request", err)
		}
	}
	waitPageText(t, tab.page, "favicon fixture")
}
