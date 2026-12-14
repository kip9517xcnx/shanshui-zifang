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
)

func waitDomainPrompt(t *testing.T, prompts <-chan DomainPrompt) DomainPrompt {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case prompt := <-prompts:
			return prompt
		default:
		}
		if !pumpOnce() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	t.Fatal("timed out waiting for domain prompt")
	return DomainPrompt{}
}

func TestUnknownDomainPromptAllowOnceDenyPermanent(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("page:" + r.Host + r.URL.Path))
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
	prompts := make(chan DomainPrompt, 8)
	host.onDomainPrompt = func(prompt DomainPrompt) { prompts <- prompt }

	page, err := host.OpenIdentity("site", "tunnel-prompt", "http://site.test/")
	if err != nil {
		t.Fatalf("open page: %v", err)
	}
	waitPageText(t, page, "page:site.test/")

	// Allow once: the target loads, but a second visit prompts again.
	if err := page.Navigate("http://once.test/first"); err != nil {
		t.Fatal(err)
	}
	prompt := waitDomainPrompt(t, prompts)
	if prompt.Host != "once.test" || prompt.TunnelID != "tunnel-prompt" || prompt.SiteName != "site" {
		t.Fatalf("prompt = %+v", prompt)
	}
	if err := host.ResolveDomainPrompt(prompt.TunnelID, prompt.SiteName, prompt.URL, true, false); err != nil {
		t.Fatal(err)
	}
	waitPageText(t, page, "page:once.test/first")

	if err := page.Navigate("http://once.test/second"); err != nil {
		t.Fatal(err)
	}
	prompt = waitDomainPrompt(t, prompts)
	if prompt.Host != "once.test" {
		t.Fatalf("second prompt = %+v", prompt)
	}
	if err := host.ResolveDomainPrompt(prompt.TunnelID, prompt.SiteName, prompt.URL, false, false); err != nil {
		t.Fatal(err)
	}
	waitPageText(t, page, "已阻断")

	// Permanent allow: same host no longer prompts.
	if err := page.Navigate("http://permanent.test/one"); err != nil {
		t.Fatal(err)
	}
	prompt = waitDomainPrompt(t, prompts)
	if prompt.Host != "permanent.test" {
		t.Fatalf("permanent prompt = %+v", prompt)
	}
	if err := host.ResolveDomainPrompt(prompt.TunnelID, prompt.SiteName, prompt.URL, true, true); err != nil {
		t.Fatal(err)
	}
	waitPageText(t, page, "page:permanent.test/one")

	if err := page.Navigate("http://permanent.test/two"); err != nil {
		t.Fatal(err)
	}
	waitPageText(t, page, "page:permanent.test/two")
	deadline := time.Now().Add(500 * time.Millisecond)
	for time.Now().Before(deadline) {
		select {
		case extra := <-prompts:
			t.Fatalf("permanent host prompted again: %+v", extra)
		default:
		}
		if !pumpOnce() {
			time.Sleep(5 * time.Millisecond)
		}
	}

	// A different unknown host still prompts.
	if err := page.Navigate("http://other.test/"); err != nil {
		t.Fatal(err)
	}
	prompt = waitDomainPrompt(t, prompts)
	if !strings.Contains(prompt.URL, "other.test") {
		t.Fatalf("other prompt = %+v", prompt)
	}
	if err := host.ResolveDomainPrompt(prompt.TunnelID, prompt.SiteName, prompt.URL, false, false); err != nil {
		t.Fatal(err)
	}
}
