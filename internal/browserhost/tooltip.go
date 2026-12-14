//go:build windows

package browserhost

// Toolbar and window-button tooltips are drawn by our own overlay window. The
// native tooltip control garbled Chinese text and subclassed the chrome window,
// which also disturbed the control buttons.

const tooltipHoverTimer = 3

func (w *TunnelWindow) tooltipTextForTool(id int) string {
	switch id {
	case toolBack:
		return "后退"
	case toolForward:
		return "前进"
	case toolReload:
		if tab := w.activeTab(); tab != nil && tab.state.Loading {
			return "停止加载"
		}
		return "刷新"
	case toolNewTab:
		return "新建标签"
	}
	return ""
}

func windowButtonTooltip(id int, maximized bool) string {
	switch id {
	case windowButtonMin:
		return "最小化"
	case windowButtonMax:
		if maximized {
			return "还原"
		}
		return "最大化"
	case windowButtonClose:
		return "关闭窗口"
	}
	return ""
}

// updateTooltipHover starts the hover delay for the current button. The overlay
// is shown by the tooltip timer, not here.
func (w *TunnelWindow) updateTooltipHover(key, text string, anchor rect) {
	if w == nil || w.window == nil {
		return
	}
	if key == w.tooltipKey && text == w.tooltipText {
		return
	}
	w.hideTooltipOverlay()
	if w.tooltipTimerOn {
		procKillTimer.Call(w.window.hwnd, tooltipHoverTimer)
		w.tooltipTimerOn = false
	}
	w.tooltipKey = key
	w.tooltipText = text
	w.tooltipAnchor = anchor
	if key == "" || text == "" {
		return
	}
	procSetTimer.Call(w.window.hwnd, tooltipHoverTimer, 650, 0)
	w.tooltipTimerOn = true
}

func (w *TunnelWindow) clearTooltipHover() {
	if w == nil {
		return
	}
	if w.window != nil && w.tooltipTimerOn {
		procKillTimer.Call(w.window.hwnd, tooltipHoverTimer)
		w.tooltipTimerOn = false
	}
	w.tooltipKey = ""
	w.tooltipText = ""
	w.hideTooltipOverlay()
}

func (w *TunnelWindow) hideTooltipOverlay() {
	if w == nil || w.tooltipOverlay == 0 {
		return
	}
	procShowWindow.Call(w.tooltipOverlay, overlaySwHide)
}

func (w *TunnelWindow) showTooltipOverlay(text string, anchor rect) {
	if w == nil || w.window == nil || text == "" {
		return
	}
	if w.tooltipOverlay == 0 {
		w.tooltipOverlay = w.ensureOverlay(overlayKindTooltip)
	}
	if w.tooltipOverlay == 0 {
		return
	}
	w.showOverlay(w.tooltipOverlay, text, anchor)
}
