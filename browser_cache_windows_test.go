package main

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestBrowserExecutablePrunesOnlyVerifiedOldControllers(t *testing.T) {
	// The test executable has the manager's module metadata. A trailing byte
	// gives each synthetic release a separate content address.
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(self)
	if err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	manager := filepath.Join(root, "manager.exe")
	version := func(n byte) string {
		t.Helper()
		if err := os.WriteFile(manager, append(data, n), 0600); err != nil {
			t.Fatal(err)
		}
		path, err := ensureBrowserExecutable(manager)
		if err != nil {
			t.Fatal(err)
		}
		return path
	}
	first := version(1)
	stamp := time.Now().Add(-time.Hour)
	if err := os.Chtimes(filepath.Dir(first), stamp, stamp); err != nil {
		t.Fatal(err)
	}
	previous := version(2)
	unknown := []byte("unrelated executable with a matching content address")
	other := filepath.Join(root, browserExecutableDir, fmt.Sprintf("%x", sha256.Sum256(unknown)), browserExecutableName)
	if err := os.MkdirAll(filepath.Dir(other), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(other, unknown, 0600); err != nil {
		t.Fatal(err)
	}
	current := version(3)
	for _, path := range []string{previous, current, other} {
		if _, err := os.Stat(path); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(filepath.Dir(first)); !os.IsNotExist(err) {
		t.Fatalf("obsolete controller retained: %v", err)
	}
}
