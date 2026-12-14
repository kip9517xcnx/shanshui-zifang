//go:build windows

package browserhost

import (
	"runtime"
	"testing"
)

func TestTaskbarIdentityIsStableAndUnique(t *testing.T) {
	a := taskbarAppID("tunnel-a")
	b := taskbarAppID("tunnel-b")
	if a == "" || a == b {
		t.Fatalf("taskbar app ids not unique: %q %q", a, b)
	}
	if a != taskbarAppID("tunnel-a") {
		t.Fatal("taskbar app id is not stable")
	}
	if a == taskbarAppID("") {
		t.Fatalf("empty tunnel shared identity with %q", a)
	}
}

func TestTaskbarIconGeneration(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	if taskbarLabel("飞机") != "飞" {
		t.Fatalf("label = %q", taskbarLabel("飞机"))
	}
	if taskbarLabel("  A隧道") != "A" {
		t.Fatalf("label with leading spaces = %q", taskbarLabel("  A隧道"))
	}
	if taskbarLabel("") != "山" {
		t.Fatalf("empty label = %q", taskbarLabel(""))
	}
	if taskbarColor("tunnel-a") == taskbarColor("tunnel-b") {
		t.Fatal("two tunnels got the same taskbar color")
	}
	for _, size := range []int32{iconSizeSmall, iconSizeBig} {
		icon := createTaskbarIcon(size, taskbarColor("tunnel-a"), "A")
		if icon == 0 {
			t.Fatalf("taskbar icon %d was not created", size)
		}
		destroyTaskbarIcon(icon)
	}
}
