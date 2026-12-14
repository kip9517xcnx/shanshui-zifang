//go:build windows

package browserhost

import (
	"context"
	"runtime"
	"testing"
	"time"
)

func TestTunnelWindowThemeOverride(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	host, err := startHost(ctx, webViewDataDir(t), privacyBrowserArgs, false)
	if err != nil {
		t.Fatalf("start host: %v", err)
	}
	defer host.Close()
	window, err := host.OpenTunnelWithOptions("t1", "主题测试", "connected", PageOptions{Theme: "dark"})
	if err != nil {
		t.Fatal(err)
	}
	if !window.dark {
		t.Fatal("dark theme was not applied at window creation")
	}
	home := window.tabs[0].page
	waitScheme := func(expected string) {
		t.Helper()
		if err := pumpUntil(func() bool {
			value, err := home.executeScript("getComputedStyle(document.documentElement).colorScheme")
			return err == nil && value == `"`+expected+`"`
		}, 8*time.Second); err != nil {
			t.Fatalf("internal page did not switch to %s: %v", expected, err)
		}
	}
	waitScheme("dark")
	window.showSessionPrompt(2)
	waitPageText(t, home, "恢复标签")
	fireScript(t, home, "document.getElementById('session-remember').checked=true")
	host.UpdateTunnelTheme("t1", "light")
	if window.dark {
		t.Fatal("light theme did not update the existing window")
	}
	waitScheme("light")
	if value, err := home.executeScript("document.getElementById('session-remember').checked"); err != nil || value != "true" {
		t.Fatalf("theme switch lost the pending choice: %s %v", value, err)
	}
	window.setTheme("dark")
	waitScheme("dark")
	if !window.dark {
		t.Fatal("dark theme did not reapply")
	}
}
