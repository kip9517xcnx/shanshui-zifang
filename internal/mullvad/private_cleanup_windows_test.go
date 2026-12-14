//go:build windows

package mullvad

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"golang.org/x/sys/windows"
)

func TestPendingRemovalRequiresMatchingMarker(t *testing.T) {
	for _, owner := range []string{"", "other"} {
		host := t.TempDir()
		pending := filepath.Join(host, removalName("a"))
		data := filepath.Join(pending, "mullvad")
		if err := os.MkdirAll(data, 0700); err != nil {
			t.Fatal(err)
		}
		if owner != "" {
			if err := os.WriteFile(filepath.Join(pending, instanceMarker), []byte(instanceMarkerValue(owner)), 0600); err != nil {
				t.Fatal(err)
			}
		}
		for _, deleted := range []bool{false, true} {
			if err := ResolveProfileRemoval(host, "a", deleted); err == nil {
				t.Fatal("accepted a foreign pending directory")
			}
			if _, err := os.Stat(data); err != nil {
				t.Fatal("foreign pending directory changed", err)
			}
		}
	}
}

func TestCleanupPrivateProfiles(t *testing.T) {
	root, outside := t.TempDir(), t.TempDir()
	create := func(dir, name, id string) string {
		t.Helper()
		path := filepath.Join(dir, name)
		if err := bindInstanceProfile(Options{Standalone: true, ProfileDir: path, InstanceID: id, ProxyAddr: "127.0.0.1:1234"}); err != nil {
			t.Fatal(err)
		}
		return path
	}
	const prefix = "ephemeral-0123456789abcdef-"
	stale := create(root, prefix+"1234", "A")
	foreign := create(root, prefix+"1", "B")
	busy := create(root, prefix+"2", "A")
	orphan := create(root, prefix+"3", "A")
	legacy := create(root, "ephemeral-0123456789abcdef", "A")
	persistent := create(root, "persistent", "A")
	other := create(outside, "foreign", "A")
	unbound := filepath.Join(root, prefix+"4")
	if err := os.Mkdir(unbound, 0700); err != nil {
		t.Fatal(err)
	}
	// Junctions require no symbolic-link privilege on Windows.
	junction := func(path string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", `New-Item -ErrorAction Stop -ItemType Junction -Path $env:PROFILE_LINK -Target $env:PROFILE_TARGET | Out-Null`)
		cmd.Env = append(os.Environ(), "PROFILE_LINK="+path, "PROFILE_TARGET="+other)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("create junction: %v, %s", err, out)
		}
	}
	linked := filepath.Join(root, prefix+"5")
	junction(linked)
	interior := create(root, prefix+"6", "A")
	junction(filepath.Join(interior, "cache"))
	lease, err := lockInstanceProfile(busy)
	if err != nil {
		t.Fatal(err)
	}
	defer lease.Close()
	ptr, err := windows.UTF16PtrFromString(filepath.Join(orphan, "parent.lock"))
	if err != nil {
		t.Fatal(err)
	}
	gecko, err := windows.CreateFile(ptr, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.CREATE_NEW, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(gecko)
	for range 2 {
		if err := CleanupPrivateProfiles(root, "A"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(stale); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("stale profile remains: %v", err)
	}
	for _, dir := range []string{foreign, busy, orphan, legacy, persistent, other, unbound, linked, interior} {
		if _, err := os.Lstat(dir); err != nil {
			t.Fatalf("removed %s: %v", dir, err)
		}
	}
	// Explicit removal must also reject links and open/foreign profiles.
	host := t.TempDir()
	junction(filepath.Join(host, "mullvad"))
	if err := StageProfileRemoval(host, "A"); err == nil {
		t.Fatal("accepted redirected profile root")
	}
	busyHost := t.TempDir()
	busyRoot := filepath.Join(busyHost, "mullvad")
	locked, err := lockInstanceProfile(create(busyRoot, "persistent", "A"))
	if err != nil {
		t.Fatal(err)
	}
	defer locked.Close()
	if err := StageProfileRemoval(busyHost, "A"); err == nil {
		t.Fatal("accepted busy profile")
	}
	if err := CleanupPrivateProfiles(linked, "A"); err == nil {
		t.Fatal("accepted redirected root")
	}
}
