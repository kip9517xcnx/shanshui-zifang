package mullvadruntime

import (
	"errors"
	"golang.org/x/sys/windows"
	"os"
	"path/filepath"
	"testing"
)

func TestVerifiedFilesRemainPinnedUntilClose(t *testing.T) {
	dir := t.TempDir()
	release := fixtureRelease("fixture")
	if err := fixtureRuntime(dir, release); err != nil {
		t.Fatal(err)
	}
	v, err := verifyRuntime(dir, release, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer v.Close()
	name := filepath.Join(dir, "browser", "omni.ja")
	if err := os.WriteFile(name, []byte("changed"), 0600); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatalf("write while pinned: %v", err)
	}
	if err := os.Rename(name, name+".old"); !errors.Is(err, windows.ERROR_SHARING_VIOLATION) {
		t.Fatalf("rename while pinned: %v", err)
	}
	v.Close()
	if err := os.WriteFile(name, []byte("changed"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkRelease(dir, release); err == nil {
		t.Fatal("same-size modification accepted")
	}
}

func TestExtraLibraryRejected(t *testing.T) {
	dir := t.TempDir()
	release := fixtureRelease("fixture")
	if err := fixtureRuntime(dir, release); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "unexpected.dll"), []byte("fixture"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := checkRelease(dir, release); err == nil {
		t.Fatal("extra file accepted")
	}
}
