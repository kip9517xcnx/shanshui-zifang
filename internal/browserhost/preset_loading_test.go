//go:build windows

package browserhost

import (
	"bytes"
	"runtime"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
)

func TestPresetSelectionBeforeNavigationAndClose(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()
	defer w.releaseBackBuffer()
	w.tabs, w.active = w.tabs[:1], 0
	w.host.mullvadExecutable = "fixture" // A pending Page must not launch a kernel merely to select or paint it.
	w.ensureAddressEdit()
	defer w.destroyAddressEdit()
	w.layout()
	var saved []browserprotocol.TabSnapshot
	w.onEvent = func(s TunnelState) {
		if s.Tabs != nil {
			saved = s.Tabs
		}
	}
	const target = "https://example.test/project?q=1#section"
	open := func() {
		t.Helper()
		if err := w.openTab("资料库", target, PageOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	open()
	p := w.activeTab().page
	if w.chromeTitle() != "资料库" || w.addressEditText() != target || w.visiblePreset() != p || p.remote != nil || p.webview != nil || len(saved) != 1 || saved[0].URL != target {
		t.Fatalf("premature document or wrong selected tab/snapshot: %q %q %+v", w.chromeTitle(), w.addressEditText(), saved)
	}
	w.setTabTitle(w.activeTab(), "提前到达的标题")
	if w.chromeTitle() != "资料库" {
		t.Fatal("document title announced readiness before its surface was visible")
	}
	w.activateTab(0)
	if title, _, _ := w.homeProgress(); title != "" || w.visiblePreset() != nil {
		t.Fatal("home unexpectedly renders the preset loader")
	}
	open()
	if len(w.tabs) != 2 || w.activeTab().page != p || len(w.pendingPresets) != 1 {
		t.Fatal("duplicate preset navigation")
	}
	if err := w.openTab("第二页", "https://example.test/other", PageOptions{}); err != nil {
		t.Fatal(err)
	}
	other := w.activeTab().page
	if p.endPresetOpening() || w.activeTab().page != other || w.visiblePreset() != other {
		t.Fatal("background completion changed selection")
	}
	w.CloseActiveTab()
	w.CloseActiveTab()
	w.host.processPendingPresets()
	if len(w.tabs) != 1 || len(saved) != 0 || len(w.pendingPresets) != 0 || !other.Closed() || other.endPresetOpening() {
		t.Fatal("closed pending tab resurrected or remained in snapshot")
	}
}

func TestPresetMarkDebounceAndReducedMotion(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, win := chromeTestWindow(t)
	defer win.destroy()
	defer w.releaseBackBuffer()
	p := &Page{host: w.host, tunnelID: w.id, siteName: "资料库"}
	w.activeTab().page = p
	for _, dark := range []bool{true, false} {
		w.dark = dark
		// A fast success sees only the background; no timer is awaited on completion.
		p.presetStarted = time.Now().Add(time.Second)
		before := captureWindow(t, w, w.paintChrome)
		p.presetStarted = time.Now().Add(-presetDelay)
		w.presetMotion = false
		static := captureWindow(t, w, w.paintChrome)
		r := w.contentRect()
		background := before.NRGBAAt(8, int(r.Top)+4)
		markLeft := (r.Left + r.Right - w.s(86)) / 2
		markTop := (r.Top+r.Bottom)/2 - w.s(34)
		mark := rect{markLeft, markTop, markLeft + w.s(86), markTop + w.s(37)}
		colored := 0
		for y := int(r.Top); y < int(r.Bottom); y++ {
			for x := int(r.Left); x < int(r.Right); x++ {
				if before.NRGBAAt(x, y) != background {
					t.Fatal("mark flashed before threshold")
				}
				c := static.NRGBAAt(x, y)
				if pointInRect(mark, int32(x), int32(y)) && absInt32(int32(c.R)-int32(background.R)) > 12 {
					colored++
				}
			}
		}
		if colored < 50 {
			t.Fatalf("no visible ridge in dark=%t: %d", dark, colored)
		}
		p.presetStarted = time.Now().Add(-1000 * time.Millisecond)
		still := captureWindow(t, w, w.paintChrome)
		if !bytes.Equal(still.Pix, static.Pix) {
			t.Fatal("reduced-motion rendering changed")
		}
		if !p.endPresetOpening() || w.visiblePreset() != nil {
			t.Fatal("ready tab retained its mark")
		}
	}
}
