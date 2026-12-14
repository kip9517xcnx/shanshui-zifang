//go:build windows

package browserhost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"
)

// Address navigation to an external host must use the same WebView2 proxy as
// the initial page load.
func TestAddressNavigationThroughProxy(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`<!doctype html><html><head><title>代理页</title></head><body>ok:` + r.URL.Path + `</body></html>`))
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
	if err := window.openTab("控制", "http://blank.test/first", PageOptions{
		AllowExternal: true, AllowHosts: []string{"blank.test"},
	}); err != nil {
		t.Fatal(err)
	}
	page := window.tabs[1].page
	waitPageText(t, page, "ok:/first")
	window.beginAddressEdit()
	window.setAddressEditText("http://blank.test/second")
	window.commitAddressEdit()
	waitPageText(t, page, "ok:/second")
}
