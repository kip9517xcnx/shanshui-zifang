//go:build windows

package browserhost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
)

func TestHomePageLinkOpensTab(t *testing.T) {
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
		AllowHosts:    []string{"bookmark.test", "second.test"},
		AllowExternal: true,
		Home: browserprotocol.HomeData{
			Bookmarks: []browserprotocol.HomeLink{
				{Name: "预设", URL: "http://bookmark.test/"},
				{Name: "第二个", URL: "http://second.test/"},
			},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	home := window.tabs[0].page
	waitPageText(t, home, "预设")
	fireScript(t, home, "document.querySelectorAll('a.home-link')[0].click()")
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && len(window.tabs) < 2 {
		if !pumpOnce() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if len(window.tabs) != 2 {
		t.Fatalf("home link did not open a tab: %d tabs", len(window.tabs))
	}
	opened := window.tabs[1]
	if opened.name != "预设" {
		t.Fatalf("opened tab name = %q", opened.name)
	}
	waitPageText(t, opened.page, "ok")

	// The address is part of the preset link. Clicking it again selects the
	// existing tab, rather than creating a duplicate.
	window.activateTab(0)
	fireScript(t, home, "document.querySelectorAll('a.home-link')[0].parentElement.querySelector('.url').click()")
	deadline = time.Now().Add(1 * time.Second)
	for time.Now().Before(deadline) {
		if !pumpOnce() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if len(window.tabs) != 2 || window.activeTab() != opened {
		t.Fatalf("repeat click did not reuse the opened tab: %d tabs", len(window.tabs))
	}

	window.activateTab(0)
	fireScript(t, home, "document.querySelectorAll('a.home-link')[1].click()")
	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && len(window.tabs) < 3 {
		if !pumpOnce() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if len(window.tabs) != 3 {
		t.Fatalf("second home link did not open a tab: %d tabs", len(window.tabs))
	}
	if window.tabs[2].name != "第二个" {
		t.Fatalf("second tab name = %q", window.tabs[2].name)
	}
}

func TestHomePageNormalNavigationIsNotIntercepted(t *testing.T) {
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
		AllowHosts:    []string{"site.test"},
		AllowExternal: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	home := window.tabs[0].page
	waitPageText(t, home, "预设标签")
	if err := home.Navigate("http://site.test/other"); err != nil {
		t.Fatal(err)
	}
	waitPageText(t, home, "ok")
	if len(window.tabs) != 1 {
		t.Fatalf("normal navigation opened a tab: %d tabs", len(window.tabs))
	}
}
