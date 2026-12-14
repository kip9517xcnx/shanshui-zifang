//go:build windows

package browserhost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"

	com "github.com/shanshuiapi/shanshui-zifang/internal/webview2/com"
)

// fireScript starts a script without waiting for its completion callback.
func fireScript(t *testing.T, page *Page, script string) {
	t.Helper()
	handler := &executeScriptResult{ch: make(chan struct{})}
	comHandler := com.NewICoreWebView2ExecuteScriptCompletedHandler(handler)
	if err := page.webview.ExecuteScript(script, comHandler); err != nil {
		t.Fatal(err)
	}
}

func waitDomainChoice(t *testing.T, choices <-chan DomainChoice) DomainChoice {
	t.Helper()
	deadline := time.Now().Add(15 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case choice := <-choices:
			return choice
		default:
		}
		if !pumpOnce() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	t.Fatal("timed out waiting for domain choice")
	return DomainChoice{}
}

func TestDomainPromptButtonsEmitChoice(t *testing.T) {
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
	choices := make(chan DomainChoice, 4)
	host.onDomainPrompt = func(prompt DomainPrompt) { prompts <- prompt }
	host.onDomainChoice = func(choice DomainChoice) { choices <- choice }

	page, err := host.OpenIdentity("site", "t1", "http://site.test/")
	if err != nil {
		t.Fatal(err)
	}
	waitPageText(t, page, "ok")
	if err := page.Navigate("http://unknown.test/"); err != nil {
		t.Fatal(err)
	}
	prompt := waitDomainPrompt(t, prompts)
	if prompt.Host != "unknown.test" {
		t.Fatalf("prompt = %+v", prompt)
	}
	waitPageText(t, page, "仅本次允许")
	waitPageText(t, page, "加入浏览器白名单")
	waitPageText(t, page, "拒绝")

	fireScript(t, page, "document.querySelector('a.primary').click()")
	choice := waitDomainChoice(t, choices)
	if choice.Decision != "allow-once" || choice.Host != "unknown.test" ||
		choice.TunnelID != "t1" || choice.SiteName != "site" || choice.URL != "http://unknown.test/" {
		t.Fatalf("choice = %+v", choice)
	}
	// A second click on the same prompt must not emit another choice.
	fireScript(t, page, "document.querySelector('a.primary').click()")
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case extra := <-choices:
			t.Fatalf("duplicate choice = %+v", extra)
		default:
			if !pumpOnce() {
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
	if err := host.ResolveDomainPrompt(prompt.TunnelID, prompt.SiteName, prompt.URL, true, false); err != nil {
		t.Fatal(err)
	}
	waitPageText(t, page, "ok")
}
