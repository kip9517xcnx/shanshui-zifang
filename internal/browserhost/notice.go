//go:build windows

package browserhost

func noticeText(status string) string {
	switch status {
	case "retrying":
		return "链路已断开，正在重连…"
	case "waiting":
		return "链路等待主机确认…"
	case "stopped":
		return "链路已停止"
	case "failed":
		return "链路连接失败，请检查服务器设置"
	default:
		return ""
	}
}

// Restoring or resizing the browser reads the same route state as a live update.
func (w *TunnelWindow) syncStatusNotice() {
	if w.closed || w.window == nil {
		return
	}
	text := noticeText(w.status)
	if text == "" || w.starting {
		w.destroyOverlay(&w.noticeOverlay)
		return
	}
	if windowIsMinimized(w.window.hwnd) || !windowIsVisible(w.window.hwnd) {
		return
	}
	if w.noticeOverlay == 0 {
		w.noticeOverlay = w.ensureOverlay(overlayKindNotice)
	}
	w.showOverlay(w.noticeOverlay, text, rect{})
}
