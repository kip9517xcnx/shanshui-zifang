//go:build windows

package browserhost

import (
	"context"
	"net"
	"net/http"
	"net/http/httptest"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/httpproxy"
)

func startRoutingProxy(t *testing.T, target string) string {
	t.Helper()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	proxy := httpproxy.New(httpproxy.Options{
		Dialer: chain.DialerFunc(func(ctx context.Context, network, _ string) (net.Conn, error) {
			var dialer net.Dialer
			return dialer.DialContext(ctx, network, target)
		}),
		Allow: func(string) bool { return true },
	})
	go func() { _ = proxy.Serve(listener) }()
	t.Cleanup(func() { _ = proxy.Close() })
	return listener.Addr().String()
}

func proxyHostArgs(proxyAddr string) string {
	return privacyBrowserArgs +
		" --proxy-server=http://" + proxyAddr +
		" --proxy-bypass-list=127.0.0.1;localhost" +
		" --disable-background-timer-throttling --disable-renderer-backgrounding --disable-backgrounding-occluded-windows"
}

func waitPageText(t *testing.T, page *Page, want string) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	var last string
	for time.Now().Before(deadline) {
		text, err := page.executeScript("document.body ? document.body.innerText : ''")
		if err == nil {
			last = text
			if strings.Contains(text, want) {
				return
			}
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("page never contained %q; last body = %q", want, last)
}

// Two tunnels opening the same hostname must reach their own proxies. This is
// the core property that requires per-tunnel WebView2 environments: proxy
// settings are environment-wide, so a shared environment cannot route the same
// domain to two different SSH tunnels.
func TestPerTunnelProxyRoutesSameHostIndependently(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	serverA := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("proxy-A"))
	}))
	defer serverA.Close()
	serverB := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("proxy-B"))
	}))
	defer serverB.Close()

	proxyA := startRoutingProxy(t, serverA.Listener.Addr().String())
	proxyB := startRoutingProxy(t, serverB.Listener.Addr().String())

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	hostA, err := startHost(ctx, webViewDataDir(t), proxyHostArgs(proxyA), false)
	if err != nil {
		t.Fatalf("start host A: %v", err)
	}
	defer hostA.Close()
	hostB, err := startHost(ctx, webViewDataDir(t), proxyHostArgs(proxyB), false)
	if err != nil {
		t.Fatalf("start host B: %v", err)
	}
	defer hostB.Close()

	pageA, err := hostA.OpenIdentity("site", "tunnel-a", "http://same.example/")
	if err != nil {
		t.Fatalf("open A: %v", err)
	}
	pageB, err := hostB.OpenIdentity("site", "tunnel-b", "http://same.example/")
	if err != nil {
		t.Fatalf("open B: %v", err)
	}
	waitPageText(t, pageA, "proxy-A")
	waitPageText(t, pageB, "proxy-B")
}
