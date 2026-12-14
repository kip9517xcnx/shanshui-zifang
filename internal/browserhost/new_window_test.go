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

func TestNewWindowWithoutGestureDoesNotOpenTab(t *testing.T) {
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
	if _, err := host.OpenTunnel("t1", "隧道", "connected"); err != nil {
		t.Fatal(err)
	}
	window, err := host.OpenTunnelTab("t1", "隧道", "标签", "http://site.test/", "connected", PageOptions{
		AllowHosts: []string{"site.test"}, KeepLogin: true, AllowExternal: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if window == nil {
		t.Fatal("tunnel window missing")
	}
	tab := window.tabs[len(window.tabs)-1]
	waitPageText(t, tab.page, "ok")

	// Wait past Chromium's transient user-activation window so the scheduled
	// popup really has no gesture.
	before := host.BlockedCount()
	if _, err := tab.page.executeScript("setTimeout(() => { window.open('http://popup.test/') }, 6000)"); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(8 * time.Second)
	for time.Now().Before(deadline) {
		if !pumpOnce() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if len(window.tabs) != 2 {
		names := make([]string, 0, len(window.tabs))
		for _, tab := range window.tabs {
			names = append(names, tab.name)
		}
		t.Fatalf("scripted window.open created a tab: %d tabs %v", len(window.tabs), names)
	}
	if host.BlockedCount() <= before {
		t.Fatalf("scripted window.open was not counted as blocked: %d", host.BlockedCount())
	}

	// A popup while the script has transient activation counts as a user
	// gesture. An already-allowed target opens a tab in the same tunnel.
	if _, err := tab.page.executeScript("window.open('http://site.test/other')"); err != nil {
		t.Fatal(err)
	}
	deadline = time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) && len(window.tabs) < 3 {
		if !pumpOnce() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	if len(window.tabs) != 3 {
		t.Fatalf("allowed popup did not open a tab: %d tabs", len(window.tabs))
	}
	allowedTab := window.tabs[2]
	if allowedTab.name != "新标签 · site.test" {
		t.Fatalf("allowed popup tab name = %q", allowedTab.name)
	}
	waitPageText(t, allowedTab.page, "ok")

	// An unknown target opens a prompt tab and emits the normal prompt.
	prompts := make(chan DomainPrompt, 4)
	host.onDomainPrompt = func(prompt DomainPrompt) { prompts <- prompt }
	if _, err := tab.page.executeScript("window.open('http://unknown.test/')"); err != nil {
		t.Fatal(err)
	}
	prompt := waitDomainPrompt(t, prompts)
	if prompt.Host != "unknown.test" {
		t.Fatalf("popup prompt = %+v", prompt)
	}
	if err := host.ResolveDomainPrompt(prompt.TunnelID, prompt.SiteName, prompt.URL, false, false); err != nil {
		t.Fatal(err)
	}
}
