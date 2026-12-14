package component

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestMissingDownloadDoesNotSuggestResuming(t *testing.T) {
	for _, status := range []int{http.StatusNotFound, http.StatusGone} {
		for _, cached := range []bool{false, true} {
			t.Run(fmt.Sprintf("status-%d/cached-%t", status, cached), func(t *testing.T) {
				server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
					w.WriteHeader(status)
				}))
				defer server.Close()
				manager := fixtureManager(filepath.Join(t.TempDir(), "Browser"), nil)
				manager.release.URL = server.URL
				archive := manager.archivePath()
				prefix := []byte("previously downloaded prefix")
				if cached {
					if err := os.MkdirAll(filepath.Dir(archive), 0755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(archive, prefix, 0600); err != nil {
						t.Fatal(err)
					}
				}
				err := manager.download(context.Background(), archive)
				if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("组件下载地址已失效（HTTP %d）", status)) {
					t.Fatalf("missing download error = %v", err)
				}
				if strings.Contains(err.Error(), "可重试继续") || strings.Contains(err.Error(), "已保留下载进度") {
					t.Fatalf("unavailable download suggested resuming: %v", err)
				}
				if cached {
					contents, err := os.ReadFile(archive)
					if err != nil || !bytes.Equal(contents, prefix) {
						t.Fatalf("existing download cache changed: %q, %v", contents, err)
					}
				}
			})
		}
	}
}

func TestUnavailableDownloadCanResumeFromPreservedCache(t *testing.T) {
	payload := []byte("a pinned component package downloaded through the official archive")
	sum := sha256.Sum256(payload)
	const prefixBytes = 13
	var rangeHeader string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/expired" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		if r.Method == http.MethodGet {
			rangeHeader = r.Header.Get("Range")
		}
		http.ServeContent(w, r, "package.exe", time.Time{}, bytes.NewReader(payload))
	}))
	defer server.Close()
	manager := fixtureManager(filepath.Join(t.TempDir(), "Browser"), nil)
	manager.release.URL = server.URL + "/expired"
	manager.release.Bytes = int64(len(payload))
	manager.release.SHA256 = hex.EncodeToString(sum[:])
	archive := manager.archivePath()
	if err := os.MkdirAll(filepath.Dir(archive), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(archive, payload[:prefixBytes], 0600); err != nil {
		t.Fatal(err)
	}
	if err := manager.download(context.Background(), archive); err == nil {
		t.Fatal("expired download succeeded")
	}
	manager.release.URL = server.URL + "/archive"
	if manager.archivePath() != archive {
		t.Fatal("changing the source URL invalidated the pinned download cache")
	}
	if err := manager.download(context.Background(), archive); err != nil {
		t.Fatal(err)
	}
	if rangeHeader != fmt.Sprintf("bytes=%d-", prefixBytes) {
		t.Fatalf("download did not resume at the existing prefix: %q", rangeHeader)
	}
	contents, err := os.ReadFile(archive)
	if err != nil || !bytes.Equal(contents, payload) {
		t.Fatalf("resumed package differs: %q, %v", contents, err)
	}
}
