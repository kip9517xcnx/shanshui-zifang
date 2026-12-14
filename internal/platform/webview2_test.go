package platform

import (
	"strings"
	"testing"
)

func TestDetectWebView2Runtime(t *testing.T) {
	info := DetectWebView2Runtime()
	if !info.Installed {
		t.Skipf("WebView2 Runtime is not installed on this machine: %v", info.Error)
	}
	if strings.TrimSpace(info.Version) == "" {
		t.Fatal("detected runtime has empty version")
	}
	if info.FriendlyError() != "" {
		t.Fatalf("installed runtime returned friendly error: %s", info.FriendlyError())
	}
	t.Logf("WebView2 Runtime %s", info.Version)
}
