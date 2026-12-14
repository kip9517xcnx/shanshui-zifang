//go:build windows

package browserhost

import (
	"runtime"
	"testing"
)

func TestTooltipOverlayShowHide(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	window, err := createChromeWindow("提示测试", false)
	if err != nil {
		t.Fatal(err)
	}
	defer window.destroy()
	w := &TunnelWindow{window: window, name: "测试", active: 0, dpi: getWindowDPI(window.hwnd), overlayOffscreen: true}
	w.tabs = []*browserTab{{name: "站点"}}
	w.showTooltipOverlay("后退", rect{Left: 10, Top: 10, Right: 40, Bottom: 30})
	if w.tooltipOverlay == 0 || !windowIsVisible(w.tooltipOverlay) {
		t.Fatal("tooltip overlay was not shown")
	}
	if overlay := lookupOverlay(w.tooltipOverlay); overlay == nil || overlay.text != "后退" {
		t.Fatalf("tooltip text = %+v", overlay)
	}
	w.clearTooltipHover()
	if windowIsVisible(w.tooltipOverlay) {
		t.Fatal("tooltip overlay was not hidden")
	}
	w.destroyOverlays()
	if w.tooltipOverlay != 0 || w.noticeOverlay != 0 {
		t.Fatal("overlays were not destroyed")
	}
}
