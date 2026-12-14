package browsercache

import (
	"crypto/sha256"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

func TestPruneSkipsUnknownBusyAndLinkedVersions(t *testing.T) {
	root := t.TempDir()
	store := filepath.Join(root, "runtime", "browser")
	const name = "shanshui-browser.exe"
	version := func(text string) string {
		t.Helper()
		dir := filepath.Join(store, fmt.Sprintf("%x", sha256.Sum256([]byte(text))))
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	old := version("obsolete")
	busy := version("busy")
	held, err := os.Open(filepath.Join(busy, name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { held.Close() })
	other := version("extra")
	if err := os.WriteFile(filepath.Join(other, "user.txt"), []byte("keep"), 0600); err != nil {
		t.Fatal(err)
	}
	damaged := version("damaged")
	if err := os.WriteFile(filepath.Join(damaged, name), []byte("wrong hash"), 0600); err != nil {
		t.Fatal(err)
	}
	linked := version("hardlink")
	if err := os.Link(filepath.Join(linked, name), filepath.Join(root, "external")); err != nil {
		t.Fatal(err)
	}
	empty := version("")
	fallback := version("fallback")
	current := version("current")
	// Explicit times make rollback selection deterministic on coarse filesystems.
	for i, dir := range []string{old, fallback, empty, damaged, linked, busy, other, current} {
		stamp := time.Unix(1650000000+int64(i)*60, 0)
		if err := os.Chtimes(dir, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	layout := Layout{name: func(f *os.File, digest string) bool { return Matches(f, digest) }}
	Prune(current, layout)
	if _, err := os.Lstat(old); !os.IsNotExist(err) {
		t.Fatalf("verified obsolete version retained: %v", err)
	}
	for _, dir := range []string{fallback, empty, damaged, linked, busy, other, current} {
		if _, err := os.Stat(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	if got, err := os.ReadFile(filepath.Join(other, "user.txt")); err != nil || string(got) != "keep" {
		t.Fatal("unknown content changed", err)
	}
	// The same layout in an unrelated directory must not be traversed.
	if err := held.Close(); err != nil {
		t.Fatal(err)
	}
	unrelated := filepath.Join(root, "backups")
	if err := os.Rename(store, unrelated); err != nil {
		t.Fatal(err)
	}
	shouldSkip := Layout{name: func(*os.File, string) bool {
		t.Fatal("scanned outside the managed store")
		return false
	}}
	Prune(filepath.Join(unrelated, filepath.Base(current)), shouldSkip)
	// A directory junction exercises a reparse point on standard user accounts
	// where creating a symbolic link requires an elevated privilege.
	link := exec.Command("cmd.exe", "/d", "/c", "mklink", "/J", `runtime\browser`, "backups")
	link.Dir = root
	if out, err := link.CombinedOutput(); err != nil {
		t.Fatalf("create test junction: %v, %s", err, out)
	}
	if _, err := os.Stat(current); err != nil {
		t.Fatal(err)
	}
	Prune(current, shouldSkip)
}
