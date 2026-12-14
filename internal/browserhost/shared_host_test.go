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

func TestSharedHostBlocksExternalNavigation(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("local-page"))
	}))
	defer server.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	host, err := startHost(ctx, webViewDataDir(t), privacyBrowserArgs, false)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	prompts := make(chan DomainPrompt, 1)
	host.onDomainPrompt = func(prompt DomainPrompt) { prompts <- prompt }

	page, err := host.OpenWithOptions(PageOptions{
		SiteName: "local", Identity: "tunnel-local", URL: server.URL,
		KeepLogin: true, AllowExternal: false,
	})
	if err != nil {
		t.Fatal(err)
	}
	waitPageText(t, page, "local-page")
	if err := page.Navigate("http://external.test/"); err != nil {
		t.Fatal(err)
	}
	waitPageText(t, page, "未绑定链路")
	select {
	case prompt := <-prompts:
		t.Fatalf("shared host must not prompt for external navigation: %+v", prompt)
	default:
	}
}
