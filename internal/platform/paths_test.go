package platform

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestResolveDefaultDataUnderExecutable(t *testing.T) {
	t.Setenv("SHANSHUI_DATA_DIR", "")
	dir := t.TempDir()
	paths, err := ResolveWithExecutable(filepath.Join(dir, "shanshui.exe"))
	if err != nil {
		t.Fatal(err)
	}
	wantData := filepath.Join(dir, "data")
	if paths.DataDir != wantData {
		t.Fatalf("DataDir = %q, want %q", paths.DataDir, wantData)
	}
	if paths.WebView2Dir != filepath.Join(wantData, "webview2") {
		t.Fatalf("WebView2Dir = %q", paths.WebView2Dir)
	}
	if err := paths.Ensure(); err != nil {
		t.Fatal(err)
	}
	for _, dir := range []string{paths.DataDir, paths.WebView2Dir, paths.BrowserWebView2Dir, paths.LogsDir} {
		if _, err := os.Stat(dir); err != nil {
			t.Fatalf("expected created dir %s: %v", dir, err)
		}
	}
}

func TestResolveHonorsDataOverride(t *testing.T) {
	override := filepath.Join(t.TempDir(), "portable-data")
	t.Setenv("SHANSHUI_DATA_DIR", override)
	paths, err := ResolveWithExecutable(filepath.Join(t.TempDir(), "shanshui.exe"))
	if err != nil {
		t.Fatal(err)
	}
	if paths.DataDir != override {
		t.Fatalf("DataDir = %q, want override %q", paths.DataDir, override)
	}
}

func TestWebView2PathOverride(t *testing.T) {
	paths := Paths{DataDir: `D:\app\data`, WebView2Dir: `D:\app\data\webview2`}
	if got := paths.WebView2Path(""); got != paths.WebView2Dir {
		t.Fatalf("empty override = %q", got)
	}
	if got := paths.WebView2Path("webview2-test"); got != filepath.Join(paths.DataDir, "webview2-test") {
		t.Fatalf("relative override = %q", got)
	}
}

func TestFriendlyErrorMentionsRuntime(t *testing.T) {
	message := (WebView2Runtime{Error: os.ErrNotExist}).FriendlyError()
	if !strings.Contains(message, "WebView2 Runtime") {
		t.Fatalf("friendly error does not mention WebView2 Runtime: %q", message)
	}
}
