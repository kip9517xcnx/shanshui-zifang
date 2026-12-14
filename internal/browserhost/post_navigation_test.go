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

func TestUnknownPostNavigationBlockedWithoutPrompt(t *testing.T) {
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
	prompts := make(chan DomainPrompt, 4)
	host.onDomainPrompt = func(prompt DomainPrompt) { prompts <- prompt }

	if _, err := host.OpenTunnel("t1", "隧道", "connected"); err != nil {
		t.Fatal(err)
	}
	window, err := host.OpenTunnelTab("t1", "隧道", "标签", "http://site.test/", "connected", PageOptions{
		AllowHosts: []string{"site.test"}, KeepLogin: true, AllowExternal: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	tab := window.tabs[len(window.tabs)-1]
	waitPageText(t, tab.page, "ok")
	before := host.BlockedCount()

	script := `
		const form = document.createElement('form');
		form.method = 'POST';
		form.action = 'http://unknown.test/post';
		const input = document.createElement('input');
		input.name = 'x';
		input.value = '1';
		form.appendChild(input);
		document.body.appendChild(form);
		form.submit();
	`
	if _, err := tab.page.executeScript(script); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		if host.BlockedCount() > before {
			break
		}
		if !pumpOnce() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if host.BlockedCount() <= before {
		t.Fatal("unknown POST was not blocked")
	}
	select {
	case prompt := <-prompts:
		t.Fatalf("unknown POST produced a domain prompt: %+v", prompt)
	default:
	}
	waitPageText(t, tab.page, "POST 请求已阻断")
}
