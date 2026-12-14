//go:build windows

package browserhost

import (
	"runtime"
	"strings"
	"testing"
	"unsafe"
)

func TestStatusNoticeOverlay(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()
	defer w.destroyOverlays()
	status := func(s string) { w.host.UpdateTunnelStatus(w.id, s) }

	w.starting = true
	status("connecting")
	status("retrying")
	if windowIsVisible(w.noticeOverlay) {
		t.Fatal("first connection must not show a disconnect notice")
	}
	status("connected")
	status("retrying")
	if !windowIsVisible(w.noticeOverlay) {
		t.Fatal("reconnect notice was not shown")
	}
	if overlay := lookupOverlay(w.noticeOverlay); overlay == nil || !strings.Contains(overlay.text, "重连") {
		t.Fatalf("notice text = %+v", overlay)
	}
	if child, _, _ := user32.NewProc("IsChild").Call(window.hwnd, w.noticeOverlay); child == 0 {
		t.Error("a disconnected background browser can draw its notice over another window")
	}
	checkCorner := func() {
		t.Helper()
		var bounds rect
		procGetWindowRect.Call(w.noticeOverlay, uintptr(unsafe.Pointer(&bounds)))
		right, bottom := screenToClient(window.hwnd, bounds.Right, bounds.Bottom)
		page := w.contentRect()
		if right != page.Right-w.s(18) || bottom != page.Bottom-w.s(18) {
			t.Errorf("notice ends at (%d,%d) in the browser, want (%d,%d)", right, bottom, page.Right-w.s(18), page.Bottom-w.s(18))
		}
	}
	checkCorner()
	setWindowPos(window.hwnd, -8000, -6000, 790, 520)
	checkCorner()

	notice := w.noticeOverlay
	status("connected")
	w.layout()
	if windowIsVisible(notice) || windowIsVisible(w.noticeOverlay) {
		t.Fatal("notice was not dismissed after reconnect")
	}
}

func TestStatusNoticeAcrossMinimize(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()
	defer w.destroyOverlays()
	status := func(s string) { w.host.UpdateTunnelStatus(w.id, s) }
	minimize := func() {
		t.Helper()
		procShowWindow.Call(window.hwnd, 7) // SW_SHOWMINNOACTIVE
		if !windowIsMinimized(window.hwnd) {
			t.Fatal("test window did not minimize")
		}
	}
	restore := func() {
		t.Helper()
		procShowWindow.Call(window.hwnd, swShowNoActivate)
		if windowIsMinimized(window.hwnd) {
			t.Fatal("test window did not restore")
		}
	}

	status("retrying")
	notice := w.noticeOverlay
	minimize()
	status("connected")
	restore()
	if windowIsVisible(notice) || windowIsVisible(w.noticeOverlay) {
		t.Error("restoring the browser resurrected a recovered route's notice")
	}

	minimize()
	status("retrying")
	if windowIsVisible(w.noticeOverlay) {
		t.Error("disconnect while minimized showed a notice outside the browser")
	}
	restore()
	if !windowIsVisible(w.noticeOverlay) {
		t.Fatal("restoring a disconnected browser should show its current notice")
	}
	status("connected")
	minimize()
	restore()
	if windowIsVisible(w.noticeOverlay) {
		t.Fatal("a past disconnect reappeared after another restore")
	}
}
