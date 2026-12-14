//go:build windows

package mullvad

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestStandaloneProfileOwnership(t *testing.T) {
	profile := filepath.Join(t.TempDir(), "persistent")
	opts := Options{Standalone: true, ProfileDir: profile, InstanceID: "A", ProxyAddr: "127.0.0.1:2345"}
	for range 2 {
		if err := bindInstanceProfile(opts); err != nil {
			t.Fatal(err)
		}
	}
	lease, err := lockInstanceProfile(profile)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = lease.Close() })
	if next, err := lockInstanceProfile(profile); err == nil {
		next.Close()
		t.Fatal("concurrent launch opened the same profile")
	}
	if err := lease.Close(); err != nil {
		t.Fatal(err)
	}
	lease, err = lockInstanceProfile(profile)
	if err != nil {
		t.Fatal("closed profile did not reopen", err)
	}
	opts.InstanceID = "B"
	if err := bindInstanceProfile(opts); err == nil {
		t.Fatal("different browser accepted a previously bound profile")
	}
	opts.InstanceID = "A"
	for _, proxy := range []string{"", "0.0.0.0:8080", "127.0.0.1:0", "127.0.0.1:65536"} {
		opts.ProxyAddr = proxy
		if err := bindInstanceProfile(opts); err == nil {
			t.Fatalf("accepted invalid per-instance proxy %q", proxy)
		}
	}
	for _, name := range []string{"SSLKEYLOGFILE", "MOZ_LOG_FILE", "moz_disable_content_sandbox", "MOZ_MARIONETTE", "SHANSHUI_BROWSERHOST_DATA", "DATABASE_PASSWORD", "SSH_AUTH_SOCK"} {
		t.Setenv(name, "private-fixture-value")
	}
	t.Setenv("PATH", "untrusted-fixture-tools")
	env, err := instanceEnvironment(profile)
	if err != nil {
		t.Fatal(err)
	}
	settings := map[string]string{}
	for _, pair := range env {
		name, value, _ := strings.Cut(pair, "=")
		settings[name] = value
		if value == "private-fixture-value" || value == "untrusted-fixture-tools" {
			t.Fatalf("manager environment inherited through %s", name)
		}
	}
	for _, name := range []string{"APPDATA", "LOCALAPPDATA", "TMP", "TEMP", "HOME", "USERPROFILE"} {
		rel, err := filepath.Rel(profile, settings[name])
		if err != nil || !filepath.IsLocal(rel) || rel == "." {
			t.Fatalf("writable directory %s escaped its profile", name)
		}
	}
	if settings["SystemRoot"] == "" || settings["PATH"] != filepath.Join(settings["SystemRoot"], "System32")+";"+settings["SystemRoot"] {
		t.Fatal("missing Windows system directories on the browser search path")
	}
}

// Opt-in acceptance on a disposable Windows desktop with the pinned runtime.
// Exercise the actual launcher/Gecko pair and its private command channel.
func TestStandaloneGeckoWindowsAreIndependent(t *testing.T) {
	runtimeDir := os.Getenv("SHANSHUI_STANDALONE_TEST_RUNTIME")
	if runtimeDir == "" {
		t.Skip("requires an isolated desktop with the Mullvad runtime")
	}
	// Simulate a shared route by using one local rejection-only proxy address.
	listener, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer listener.Close()
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			_ = conn.Close()
		}
	}()
	start := func(id string) *Session {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
		defer cancel()
		s, err := Start(ctx, Options{Standalone: true, InstanceID: id, ProfileDir: filepath.Join(t.TempDir(), "persistent"), Executable: filepath.Join(runtimeDir, "mullvadbrowser.exe"), ProxyAddr: listener.Addr().String(), KeepLogin: true})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(s.Close)
		hwnd := s.WindowHandle()
		root, _, _ := nativeUser32.NewProc("GetAncestor").Call(hwnd, 2) // GA_ROOT
		style, _, _ := nativeGetLong.Call(hwnd, ^uintptr(15))
		if hwnd == 0 || root != hwnd || style&0x40000000 != 0 || style&0x00040000 == 0 {
			t.Fatal("Gecko does not own a resizable top-level window", hwnd, root, style)
		}
		if err := s.PresentWindow(); err != nil {
			t.Fatal(err)
		}
		return s
	}
	a, b := start("A"), start("B")
	if a.native.pid == b.native.pid || a.WindowHandle() == b.WindowHandle() || a.ActiveContext() == b.ActiveContext() {
		t.Fatal("independent instances shared a process, window, or tab identity")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	if _, err := a.Document(ctx, b.ActiveContext()); err == nil {
		t.Fatal("instance A accepted a context from B")
	}
	a.HideWindow()
	visible := nativeUser32.NewProc("IsWindowVisible")
	av, _, _ := visible.Call(a.WindowHandle())
	bv, _, _ := visible.Call(b.WindowHandle())
	if av != 0 || bv == 0 {
		t.Fatalf("hiding A changed the wrong Windows surface: A=%d B=%d", av, bv)
	}
	if err := windows.TerminateProcess(a.native.process, 1); err != nil {
		t.Fatal(err)
	}
	select {
	case <-a.Done():
	case <-time.After(12 * time.Second):
		t.Fatal("crash did not close A's control channel")
	}
	a.Close()
	if _, err := b.Document(t.Context(), b.ActiveContext()); err != nil {
		t.Fatal("A's exit interrupted B", err)
	}
	b.native.requestClose() // close the actual Gecko window via its system menu action
	select {
	case <-b.Done():
	case <-time.After(12 * time.Second):
		t.Fatal("closing the native top-level window did not close its session")
	}
}
