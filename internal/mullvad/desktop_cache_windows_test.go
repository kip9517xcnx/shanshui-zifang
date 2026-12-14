package mullvad

import (
	"archive/zip"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/mullvadruntime"
)

func TestDesktopCacheUpgradeAndReuse(t *testing.T) {
	root := t.TempDir()
	parent := filepath.Join(root, "mullvad")
	if err := os.Mkdir(filepath.Join(root, "browser"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "application.ini"), []byte("[App]\nName=fixture\n"), 0600); err != nil {
		t.Fatal(err)
	}
	publish := func(n int) *mullvadruntime.VerifiedRuntime {
		t.Helper()
		out, err := os.Create(filepath.Join(root, "browser", "omni.ja"))
		if err != nil {
			t.Fatal(err)
		}
		z := zip.NewWriter(out)
		w, err := z.Create("chrome/browser/content/browser/browser.xhtml")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := fmt.Fprintf(w, "<html><head></head><body>%d</body></html>", n); err != nil {
			t.Fatal(err)
		}
		if err = z.Close(); err != nil {
			t.Fatal(err)
		}
		if err = out.Close(); err != nil {
			t.Fatal(err)
		}
		cache, err := prepareDesktopApp(root, parent)
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(cache.Close)
		return cache
	}
	busy := publish(1)
	old := publish(2)
	old.Close()
	stamp := time.Now().Add(-time.Hour)
	if err := os.Chtimes(old.Directory, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	previous := publish(3)
	previous.Close()
	current := publish(4)
	if _, err := os.Lstat(old.Directory); !os.IsNotExist(err) {
		t.Fatalf("obsolete UI retained: %v", err)
	}
	busy.Close()
	// A second launch of the same version must skip the entire old tree.
	publish(4).Close()
	for _, cache := range []*mullvadruntime.VerifiedRuntime{busy, previous, current} {
		for _, name := range []string{"application.ini", "omni.ja"} {
			if _, err := os.Stat(filepath.Join(cache.Directory, name)); err != nil {
				t.Fatal(err)
			}
		}
	}
}
