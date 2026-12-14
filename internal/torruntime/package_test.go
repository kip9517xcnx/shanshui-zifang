package torruntime

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/component"
)

func TestPinnedBundleUsesOfficialArchive(t *testing.T) {
	source, err := url.Parse(bundleURL)
	if err != nil {
		t.Fatal(err)
	}
	want := "/tor-package-archive/torbrowser/" + BundleVersion + "/tor-expert-bundle-windows-x86_64-" + BundleVersion + ".tar.gz"
	if source.Scheme != "https" || source.Host != "archive.torproject.org" || source.Path != want || source.RawQuery != "" {
		t.Fatalf("pinned Tor bundle has an unstable source: %s", bundleURL)
	}
}

func TestExtractOfficialBundle(t *testing.T) {
	archive := os.Getenv("SHANSHUI_TEST_TOR_ARCHIVE")
	if archive == "" {
		t.Skip("official Tor bundle not configured")
	}
	stage := t.TempDir()
	if err := extract(context.Background(), archive, stage); err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(stage, "client")
	if err := Check(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "tor", "tor.exe"), []byte("tampered"), 0600); err != nil {
		t.Fatal(err)
	}
	if Check(dir) == nil {
		t.Fatal("modified Tor executable was accepted")
	}
}

func TestPrepareOfficialBundle(t *testing.T) {
	archive := os.Getenv("SHANSHUI_TEST_TOR_ARCHIVE")
	if archive == "" {
		t.Skip("official Tor bundle not configured")
	}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) { http.ServeFile(w, r, archive) }))
	defer server.Close()
	dir := filepath.Join(t.TempDir(), "runtime", "tor", "client")
	events := make(chan component.Progress, 256)
	manager := newManager(dir, func(p component.Progress) {
		select {
		case events <- p:
		default:
		}
	}, server.URL)
	defer manager.Close()
	if status := manager.Status(); status.Phase != "missing" || status.Total != 23806019 {
		t.Fatalf("initial status: %+v", status)
	}
	manager.Start()
	deadline := time.NewTimer(90 * time.Second)
	defer deadline.Stop()
	for {
		select {
		case p := <-events:
			switch p.Phase {
			case "failed":
				t.Fatalf("component preparation failed: %s", p.Error)
			case "ready":
				if err := Check(dir); err != nil {
					t.Fatal(err)
				}
				if _, err := os.Stat(filepath.Join(dir, "docs", "tor.txt")); err != nil {
					t.Fatalf("Tor license missing: %v", err)
				}
				return
			}
		case <-deadline.C:
			t.Fatal("component installation timed out")
		}
	}
}
