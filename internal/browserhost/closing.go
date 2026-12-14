//go:build windows

package browserhost

import (
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
)

const closeFrameTimer = 0x5352
const closingLabel = "正在关闭浏览器"

type closingSurface struct {
	hwnd    uintptr
	started time.Time
	motion  bool
}

func (w *TunnelWindow) showClosingSurface() {
	if w.window == nil || !w.host.visible || !windowIsVisible(w.window.hwnd) || windowIsMinimized(w.window.hwnd) {
		return
	}
	// A bare start page has no kernel to wait for. Close it immediately rather
	// than flash a single frame of animation.
	if len(w.tabs) <= 1 && w.mullvadStartup == nil && len(w.host.mullvadSessions) == 0 {
		procShowWindow.Call(w.window.hwnd, overlaySwHide)
		return
	}
	w.closing = closingSurface{hwnd: w.ensureOverlay(overlayKindClosing), started: time.Now(), motion: clientMotionEnabled()}
	if w.closing.hwnd == 0 {
		procShowWindow.Call(w.window.hwnd, overlaySwHide)
		return
	}
	w.sizeClosingSurface()
	invalidateWindow(w.closing.hwnd)
	procUpdateWindow.Call(w.closing.hwnd) // Present before a controller or tab is removed.
	if w.closing.motion {
		procSetTimer.Call(w.closing.hwnd, closeFrameTimer, 32, 0)
	}
}

func (w *TunnelWindow) sizeClosingSurface() {
	if w.closing.hwnd != 0 {
		width, height := w.window.clientSize()
		procSetWindowPos.Call(w.closing.hwnd, 0, 0, 0, uintptr(width), uintptr(height), overlaySwpNoActivate|overlaySwpShowWindow)
	}
}

// The close grace period still services paints and input for other windows.
// Do not start another round of browser IPC for a kernel that is already exiting.
func pumpClosingMessages() {
	for range 16 {
		if !pumpOnce() {
			break
		}
	}
}

func (w *TunnelWindow) shutdown() {
	if w.closed {
		return
	}
	w.closed = true // Teardown pumps messages, including repeated close requests.
	var placement *browserprotocol.WindowPlacement
	if w.window != nil && w.window.hwnd != 0 {
		if bounds, ok := currentWindowBounds(w.window.hwnd); ok {
			placement = &browserprotocol.WindowPlacement{
				X: bounds.X, Y: bounds.Y, Width: bounds.Width, Height: bounds.Height,
				Maximized: bounds.Maximized,
			}
		}
	}
	w.destroyOverlays()
	w.showClosingSurface()
	if w.sessionRecorded {
		w.emitTabsSnapshot()
	}
	w.syncPresetTimer()
	w.pendingPopups, w.pendingAddresses, w.pendingPresets = nil, nil, nil
	w.destroyAddressEdit()
	if tab := w.activeTab(); tab != nil && tab.page != nil {
		_ = tab.page.SetVisible(false)
	}
	for _, tab := range w.tabs {
		w.faviconMu.Lock()
		tab.closed = true
		w.faviconMu.Unlock()
		if p := tab.page; p != nil {
			p.closed.Store(true)
			p.onClosed, p.onState, p.onTitle, p.onFavicon = nil, nil, nil, nil
		}
	}
	w.closeWindowKernels()
	if w.credentialPrompt != nil {
		w.credentialPrompt.Password = ""
		w.credentialPrompt = nil
	}
	w.credentialNotice = ""
	w.credentialNoticeOK = false
	for _, tab := range w.tabs {
		w.clearTabFavicon(tab)
		w.host.ReleasePage(tab.page)
		tab.page = nil
	}
	w.tabs = nil
	w.releaseBackBuffer()
	delete(w.host.tunnelWindows, w.id)
	if w.window != nil {
		// Destroy the cover with its parent; never uncover the old content on the last frame.
		w.window.destroy()
		w.window = nil
		w.closing = closingSurface{}
	}
	if w.onEvent != nil {
		w.onEvent(TunnelState{TunnelID: w.id, TunnelName: w.name, Status: w.status, Closed: true, Window: placement})
	}
}
