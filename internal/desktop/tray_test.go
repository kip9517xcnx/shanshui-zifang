package desktop

import (
	"bytes"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTrayIconStatusVariants(t *testing.T) {
	trayIcon, err := os.ReadFile(filepath.Join("..", "..", "assets", "tray-32.png"))
	if err != nil {
		t.Fatal(err)
	}
	icons := make(map[string][]byte)
	for _, status := range []string{"connected", "retrying", "stopped"} {
		data := trayIconWithStatus(trayIcon, status)
		if len(data) == 0 {
			t.Fatalf("%s icon is empty", status)
		}
		if _, err := png.Decode(bytes.NewReader(data)); err != nil {
			t.Fatalf("%s icon is not valid PNG: %v", status, err)
		}
		icons[status] = data
	}
	if bytes.Equal(icons["connected"], icons["stopped"]) {
		t.Fatal("connected and stopped icons are identical")
	}
	if bytes.Equal(icons["connected"], icons["retrying"]) {
		t.Fatal("connected and retrying icons are identical")
	}
}

func TestTraySummarySeparatesLocalBrowsers(t *testing.T) {
	views := []trayBrowserItem{
		{Name: "A", Status: "connected"},
		{Name: "B", Status: "local", LocalOnly: true},
	}
	summary := traySummary(views)
	if !strings.Contains(summary, "1 个浏览器已连接") || !strings.Contains(summary, "1 个仅本机") {
		t.Fatalf("tray summary = %q", summary)
	}
	if label := trayStatusLabel("local"); label != "仅本机" {
		t.Fatalf("local label = %q", label)
	}
}
