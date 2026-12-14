package mullvad

import (
	"archive/zip"
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestTruncatedDesktopCacheRebuildsFromRuntime(t *testing.T) {
	root := t.TempDir()
	runtime := filepath.Join(root, "runtime")
	profile := filepath.Join(root, "profile")
	if err := os.MkdirAll(filepath.Join(runtime, "browser"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(runtime, "application.ini"), []byte("[App]\nName=fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	upstream := filepath.Join(runtime, "browser", "omni.ja")
	f, err := os.Create(upstream)
	if err != nil {
		t.Fatal(err)
	}
	z := zip.NewWriter(f)
	w, err := z.Create("chrome/browser/content/browser/browser.xhtml")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = w.Write([]byte("<html><head></head><body/></html>")); err != nil {
		t.Fatal(err)
	}
	if err = z.Close(); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	cache, err := prepareDesktopApp(runtime, profile)
	if err != nil {
		t.Fatal(err)
	}
	archive := filepath.Join(cache.Directory, "omni.ja")
	cache.Close()
	want, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Truncate(archive, 12); err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(profile, "fixture-user-data")
	if err = os.WriteFile(unrelated, []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		cache, err = prepareDesktopApp(runtime, profile)
		if err != nil {
			t.Fatal(err)
		}
		cache.Close()
		got, err := os.ReadFile(archive)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal("rebuilt bytes differ", err)
		}
	}
	if got, err := os.ReadFile(unrelated); err != nil || string(got) != "keep" {
		t.Fatal("unrelated profile data changed")
	}
}
