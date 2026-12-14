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

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
)

func TestTunnelHomePageAndLocalForwardOrigins(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	serverA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("server-a"))
	}))
	defer serverA.Close()
	serverB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("server-b"))
	}))
	defer serverB.Close()
	serverC := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("server-c"))
	}))
	defer serverC.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	host, err := startHost(ctx, webViewDataDir(t), privacyBrowserArgs, false)
	if err != nil {
		t.Fatalf("start host: %v", err)
	}
	defer host.Close()
	window, err := host.OpenTunnelWithOptions("t1", "隧道 A", "connected", PageOptions{
		KeepLogin:    true,
		LocalOrigins: []string{serverA.URL, serverB.URL},
		Home: browserprotocol.HomeData{
			Bookmarks: []browserprotocol.HomeLink{{Name: "预设 A", URL: serverA.URL}},
			Forwards:  []browserprotocol.HomeLink{{Name: "转发 B", URL: serverB.URL}},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	home := window.tabs[0].page
	waitPageText(t, home, "预设 A")
	waitPageText(t, home, "转发 B")

	fireScript(t, home, "document.querySelectorAll('a.home-link')[1].click()")
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && len(window.tabs) < 2 {
		if !pumpOnce() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if len(window.tabs) != 2 {
		t.Fatalf("forward home link did not open a tab: %d tabs", len(window.tabs))
	}
	waitPageText(t, window.tabs[1].page, "server-b")

	// A third loopback port that is not a configured forward stays blocked.
	before := host.BlockedCount()
	if err := home.Navigate(serverC.URL); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) && host.BlockedCount() <= before {
		if !pumpOnce() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if host.BlockedCount() <= before {
		t.Fatal("unconfigured loopback navigation was not blocked")
	}
	if len(window.tabs) != 2 {
		t.Fatalf("blocked loopback navigation opened a tab: %d tabs", len(window.tabs))
	}

	window.onCommand(toolNewTab)
	if len(window.tabs) != 3 || window.active != 2 || !window.tabs[2].blank {
		t.Fatalf("new-tab button: tabs=%d active=%d, want the third blank tab", len(window.tabs), window.active)
	}
}

func TestHomePageDoesNotLoadRemoteResources(t *testing.T) {
	html := homePageHTML("隧道", "已连接", browserprotocol.HomeData{
		Bookmarks: []browserprotocol.HomeLink{{Name: "A", URL: "http://127.0.0.1:19080/"}},
	}, "", false)
	if strings.Contains(html, "http://") && strings.Contains(html, "<img") {
		t.Fatal("home page should not load remote images")
	}
	if strings.Contains(html, "<script") {
		t.Fatal("home page should not run scripts")
	}
}
