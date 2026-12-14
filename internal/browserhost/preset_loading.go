//go:build windows

package browserhost

import "time"

const (
	presetResponseTimeout = 30 * time.Second
	presetDelay           = 200 * time.Millisecond
	presetDelayTimer      = 0x5350
	presetFrameTimer      = 0x5351
)

func (p *Page) isOpeningPreset() bool { return p != nil && !p.presetStarted.IsZero() }

// Select the real tab now. The UI loop starts its navigation after the input
// callback returns; only the requested URL, never the placeholder, is recorded.
func (w *TunnelWindow) beginPreset(tab *browserTab) {
	tab.page.beginPresetOpening()
	tab.url = tab.entryURL
	tab.state.Loading = true
	w.pendingPresets = append(w.pendingPresets, tab.page)
	w.activateTab(len(w.tabs) - 1)
	w.emitTabsSnapshot()
}

func (p *Page) beginPresetOpening() {
	p.presetStarted = time.Now()
	p.invalidateGeckoTabOrder()
	// On a retry the error page is already visible in this tab.
	if w := p.host.tunnelWindows[p.tunnelID]; w != nil && w.visiblePreset() == p {
		_ = p.SetVisible(false)
		w.syncPresetTimer()
		w.invalidate()
	}
}

func (h *Host) processPendingPresets() {
	for _, w := range h.tunnelWindows {
		pending := w.pendingPresets
		w.pendingPresets = nil
		for _, p := range pending {
			if !p.closed.Load() && p.isOpeningPreset() {
				target := p.URL
				if err := p.Navigate(target); err != nil && !p.closed.Load() {
					p.showLoadFailure(target, true, engineUnavailable, err)
				}
			}
		}
	}
}

func (p *Page) expirePresetResponse() {
	deadline := p.presetDeadline
	target, get := p.lastNavigationURL, p.lastGet
	interrupted := p.remote.navigation.routeInterrupted
	_ = p.stopMullvad()
	// Stopping Gecko pumps window messages, which can close or navigate this tab.
	if p.presetDeadline != deadline {
		return
	}
	p.presetDeadline = time.Time{}
	if !p.internalPage {
		p.showLoadFailure(target, get, p.networkFailure(interrupted), nil)
	}
}

// Reveal only the selected tab when its document is ready.
func (p *Page) endPresetOpening() bool {
	if !p.isOpeningPreset() {
		return false
	}
	p.presetStarted = time.Time{}
	p.invalidateGeckoTabOrder()
	p.presetDeadline = time.Time{}
	if w := p.host.tunnelWindows[p.tunnelID]; w != nil && !w.closed && w.activeTab() != nil && w.activeTab().page == p {
		w.syncPresetTimer()
		if err := p.SetVisible(true); err != nil && !p.closed.Load() {
			p.showLoadFailure(p.URL, p.lastGet, engineUnavailable, err)
			return true
		}
		// Gecko selection can pump another native tab or focus change.
		if !w.closed && w.activeTab() != nil && w.activeTab().page == p {
			w.updateWindowTitle()
			w.invalidate()
			if !w.addressEditing && w.focused {
				p.focusContent()
			}
		}
		return true
	}
	return false
}

func (w *TunnelWindow) visiblePreset() *Page {
	if tab := w.activeTab(); !w.closed && tab != nil && !tab.closed && tab.page.isOpeningPreset() {
		return tab.page
	}
	return nil
}

func (w *TunnelWindow) syncPresetTimer() {
	if w.window == nil {
		return
	}
	hwnd := w.window.hwnd
	procKillTimer.Call(hwnd, presetDelayTimer)
	procKillTimer.Call(hwnd, presetFrameTimer)
	p := w.visiblePreset()
	if p == nil || !w.host.visible {
		return
	}
	w.presetMotion = clientMotionEnabled()
	if left := presetDelay - time.Since(p.presetStarted); left > 0 {
		procSetTimer.Call(hwnd, presetDelayTimer, uintptr(left.Milliseconds()+1), 0)
	} else if w.presetMotion {
		procSetTimer.Call(hwnd, presetFrameTimer, 32, 0)
	}
}

func (w *TunnelWindow) tickPreset(id uintptr) {
	if id == presetDelayTimer {
		w.syncPresetTimer()
		w.invalidate()
		return
	}
	p := w.visiblePreset()
	if p == nil || !w.presetMotion {
		return
	}
	w.tickProgressMark(w.window.hwnd, rect(w.contentRect()), p.presetStarted)
}

func (w *TunnelWindow) paintPreset(hdc uintptr, p *Page) {
	label := ""
	if time.Since(p.presetStarted) >= presetDelay {
		label = "正在打开" + p.siteName
	}
	w.paintBrowserProgress(hdc, rect(w.contentRect()), p.presetStarted, w.presetMotion, label)
}
