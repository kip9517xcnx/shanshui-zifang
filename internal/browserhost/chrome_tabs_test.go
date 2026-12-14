//go:build windows

package browserhost

import (
	"runtime"
	"strconv"
	"testing"
)

func TestTabDragAcrossPinnedHomeAndCaptureLoss(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()
	hits := w.tabHits(w.tabLayout())
	point := func(i int) uintptr {
		r := hits[i].rect
		return uintptr(uint16(r.Left+w.s(12))) | uintptr(uint16(r.Top+w.s(8)))<<16
	}
	dragged := w.tabs[1]
	procSendMessageW.Call(window.hwnd, wmLButtonDown, 1, point(1))
	procSendMessageW.Call(window.hwnd, wmMouseMove, 1, point(0))
	procSendMessageW.Call(window.hwnd, wmMouseMove, 1, point(2))
	if !w.tabs[0].home || w.tabs[2] != dragged || w.activeTab() != dragged {
		t.Fatal("crossing the pinned home tab interrupted the drag")
	}
	procReleaseCapture.Call()
	if w.dragActive || w.dragTab != -1 {
		t.Fatal("losing pointer capture left the tab drag active")
	}
	procSendMessageW.Call(window.hwnd, wmMouseMove, 1, point(1))
	if w.tabs[2] != dragged {
		t.Fatal("pointer movement after capture loss moved a tab")
	}
}

func BenchmarkChromeTabHitAt(b *testing.B) {
	for _, count := range []int{8, 128, 512} {
		b.Run(strconv.Itoa(count), func(b *testing.B) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			w, window := chromeTestWindow(b)
			defer window.destroy()
			for len(w.tabs) < count {
				w.tabs = append(w.tabs, &browserTab{})
			}
			layout := w.tabLayout()
			w.tabScroll = layout.maxScroll
			b.ReportAllocs()
			for b.Loop() {
				if hit, ok := w.tabHitAt(layout.right-1, w.s(16)); !ok || hit.index != count-1 {
					b.Fatal("missed last tab")
				}
			}
		})
	}
}

func TestOverflowTabHitGeometryAndPrecisionWheel(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()
	for len(w.tabs) < 512 {
		w.tabs = append(w.tabs, &browserTab{})
	}
	layout := w.tabLayout()
	x, y := clientToScreen(window.hwnd, layout.left+w.s(20), w.s(15))
	position := uintptr(uint16(x)) | uintptr(uint16(y))<<16
	for range 120 {
		procSendMessageW.Call(window.hwnd, wmMouseHWheel, 1<<16, position)
	}
	if w.tabScroll != w.s(56) {
		t.Fatalf("120 one-unit horizontal wheel packets moved %d pixels, want %d", w.tabScroll, w.s(56))
	}
	procSendMessageW.Call(window.hwnd, wmMouseWheel, 120<<16, position)
	if w.tabScroll != 0 {
		t.Fatalf("one reverse notch left a %d-pixel offset", w.tabScroll)
	}
	for _, offset := range []int32{0, layout.width - 1, layout.maxScroll / 2, layout.maxScroll} {
		w.tabScroll = offset
		hits := w.tabHits(layout)
		if len(hits) == 0 || len(hits) > int((layout.right-layout.left)/layout.width)+2 {
			t.Fatalf("offset %d: built %d hits for the visible strip", offset, len(hits))
		}
		for _, hit := range hits {
			left := max(layout.left, hit.rect.Left)
			right := min(layout.right, hit.rect.Right)
			if left >= right {
				t.Fatalf("offscreen tab %d included in painting", hit.index)
			}
			for _, x := range []int32{left, right - 1} {
				if got, ok := w.tabHitAt(x, w.s(15)); !ok || got != hit {
					t.Fatalf("offset %d, x=%d: hit %+v, want %+v", offset, x, got, hit)
				}
			}
		}
	}
}

func TestChromeCloseOtherTabs(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()

	w.closeOtherTabs(1)
	if len(w.tabs) != 2 {
		t.Fatalf("tabs after closeOtherTabs = %d, want 2", len(w.tabs))
	}
	if w.tabs[1].name != "内部系统 · 管理后台" {
		t.Fatalf("remaining tab = %q", w.tabs[1].name)
	}
}

func TestChromeCloseTabsToRight(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()

	w.closeTabsToRight(1)
	if len(w.tabs) != 2 {
		t.Fatalf("tabs after closeTabsToRight = %d, want 2", len(w.tabs))
	}
	if w.active != 1 {
		t.Fatalf("active tab = %d, want 1", w.active)
	}
}

func TestBrowserStatusChipTextLocal(t *testing.T) {
	if got := browserStatusChipText("local"); got != "浏览器 · 仅本机" {
		t.Fatalf("local status chip = %q", got)
	}
	if got := browserStatusChipText("connected"); got != "链路 · 已连接" {
		t.Fatalf("connected status chip = %q", got)
	}
}
