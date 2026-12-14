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

func TestHomePageLinkWithRealDataShape(t *testing.T) {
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
	window, err := host.OpenTunnelWithOptions("t1", "test", "connected", PageOptions{
		AllowHosts:    []string{"www.youtube.com", "www.baidu.com", "www.google.com"},
		AllowExternal: true,
		LocalOrigins:  []string{"http://127.0.0.1:19080", "https://127.0.0.1:19080"},
		Home: browserprotocol.HomeData{
			Bookmarks: []browserprotocol.HomeLink{
				{Name: "test", URL: "https://www.baidu.com"},
				{Name: "guge", URL: "https://www.google.com"},
			},
			Forwards:  []browserprotocol.HomeLink{{Name: "http://127.0.0.1:19080", URL: "http://127.0.0.1:19080"}},
			Whitelist: []string{"www.youtube.com"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	home := window.tabs[0].page
	waitPageText(t, home, "test")
	fireScript(t, home, "document.querySelectorAll('a.home-link')[0].click()")
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && len(window.tabs) < 2 {
		if !pumpOnce() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if len(window.tabs) != 2 {
		blocked, reason := host.LastBlocked()
		t.Fatalf("bookmark link did not open a tab: tabs=%d blocked=%q reason=%q", len(window.tabs), blocked, reason)
	}
	if window.tabs[1].name != "test" {
		t.Fatalf("opened tab name = %q", window.tabs[1].name)
	}
}
