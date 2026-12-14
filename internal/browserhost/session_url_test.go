//go:build windows

package browserhost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
)

func TestTunnelTabURLTracksTopLevelNavigation(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok:" + r.URL.Path))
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
	var snapshots [][]browserprotocol.TabSnapshot
	host.onTunnelState = func(state TunnelState) {
		if state.Tabs != nil {
			snapshots = append(snapshots, state.Tabs)
		}
	}
	window, err := host.OpenTunnelWithOptions("t1", "隧道", "connected", PageOptions{AllowExternal: true})
	if err != nil {
		t.Fatal(err)
	}
	if err := window.openTab("测试站点", server.URL+"/one", PageOptions{AllowExternal: true}); err != nil {
		t.Fatal(err)
	}
	page := window.tabs[1].page
	waitPageText(t, page, "ok:/one")
	if window.tabs[1].url != server.URL+"/one" {
		t.Fatalf("initial tab url = %q", window.tabs[1].url)
	}
	two := server.URL + "/two?q=search#section"
	window.navigateFromAddress(two)
	waitPageText(t, page, "ok:/two")
	checkSnapshot := func(want string) {
		t.Helper()
		if err := pumpUntil(func() bool {
			return len(snapshots) > 0 && slices.ContainsFunc(snapshots[len(snapshots)-1], func(tab browserprotocol.TabSnapshot) bool {
				return tab.URL == want
			})
		}, 5*time.Second); err != nil {
			t.Fatalf("snapshot missing %q: %v (tab URL %q, snapshots %+v)", want, err, window.tabs[1].url, snapshots)
		}
	}
	checkSnapshot(two)
	fireScript(t, page, "history.pushState(null, '', '/spa?query=1#last')")
	checkSnapshot(server.URL + "/spa?query=1#last")
	window.NavBack()
	checkSnapshot(two)
	window.NavForward()
	checkSnapshot(server.URL + "/spa?query=1#last")
	window.closeTab(1)
	if tabs := snapshots[len(snapshots)-1]; len(tabs) != 0 {
		t.Fatalf("manually closed tab retained in snapshot: %+v", tabs)
	}
}
