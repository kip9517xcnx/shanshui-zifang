//go:build windows

package browserhost

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestControlRequiresMullvad(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	t.Setenv("SHANSHUI_MULLVAD_DIR", filepath.Join(t.TempDir(), "missing-runtime"))
	t.Setenv("SHANSHUI_BROWSERHOST_ENGINE", "webview2")
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	var output bytes.Buffer
	err := RunControl(ctx, webViewDataDir(t), strings.NewReader(`{"id":1,"cmd":"shutdown"}`+"\n"), &output)
	if err == nil || !strings.Contains(err.Error(), "Mullvad Browser 组件缺失") {
		t.Fatalf("missing Mullvad runtime returned %v", err)
	}
	if strings.Contains(output.String(), `"event":"ready"`) {
		t.Fatalf("host accepted commands without Mullvad: %s", output.String())
	}
	if !strings.Contains(output.String(), "Mullvad Browser 组件缺失") {
		t.Fatalf("host did not report its missing runtime: %s", output.String())
	}
}

func TestTurnstileLoaderNotice(t *testing.T) {
	const loader = "https://challenges.cloudflare.com/turnstile/v0/api.js"
	for _, tc := range []struct {
		target  string
		allowed bool
		want    string
	}{
		{loader + "?render=explicit&onload=private", true, "正在请求 Cloudflare Turnstile 验证组件"},
		{loader, false, "浏览器访问策略已阻断 Cloudflare Turnstile 验证组件请求"},
		{"https://challenges.cloudflare.com.evil.test/turnstile/v0/api.js", true, ""},
		{loader + "/private", true, ""},
	} {
		if got := turnstileLoaderNotice(tc.target, tc.allowed); got != tc.want {
			t.Errorf("notice = %q, want %q", got, tc.want)
		}
	}
}
