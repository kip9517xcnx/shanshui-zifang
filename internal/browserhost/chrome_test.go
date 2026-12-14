//go:build windows

package browserhost

import (
	"runtime"
	"slices"
	"testing"
)

func chromeTestWindow(t testing.TB) (*TunnelWindow, *nativeWindow) {
	t.Helper()
	window, err := createChromeWindow("山水 · 布局测试", false)
	if err != nil {
		t.Fatal(err)
	}
	host := &Host{visible: false, tunnelWindows: map[string]*TunnelWindow{}}
	w := &TunnelWindow{
		host: host, id: "t1", name: "测试隧道", status: "connected", window: window,
		active: 1, dpi: 96, hoverTab: -1, hoverClose: -1, hoverScroll: -1,
	}
	w.tabs = []*browserTab{
		{id: "home", name: "起始页", home: true},
		{id: "tab-1", name: "内部系统 · 管理后台", url: "http://127.0.0.1:19080/", state: PageState{CanGoBack: true}},
		{id: "tab-2", name: "资料库 · wiki.internal", url: "https://wiki.internal/"},
	}
	host.tunnelWindows["t1"] = w
	window.onSize = func(width, height int32) { w.layout() }
	window.onMessage = func(message, wparam, lparam uintptr) bool {
		return w.handleChromeMessage(message, wparam, lparam)
	}
	window.onMessageResult = func(message, wparam, lparam uintptr) (uintptr, bool) {
		if message == wmNCHitTest {
			return w.hitTest(lparam), true
		}
		return 0, false
	}
	refreshWindowFrame(window.hwnd)
	w.layout()
	showChromeWindow(window.hwnd, false, false)
	return w, window
}

func TestChromeCustomFrameAndHitTesting(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()

	width, height := window.clientSize()
	if width != 900 || height != 700 {
		t.Fatalf("custom frame client size = %dx%d, want 900x700", width, height)
	}
	buttons := w.windowButtons()
	if len(buttons) != 3 || buttons[0].id != windowButtonMin || buttons[2].id != windowButtonClose {
		t.Fatalf("window buttons = %+v", buttons)
	}
	if hit := w.hitTestClient(w.s(20), w.topBarHeight()/2); hit != htCaption {
		t.Fatalf("title bar hit = %d, want HTCAPTION", hit)
	}
	closeButton := buttons[2].rect
	if hit := w.hitTestClient((closeButton.Left+closeButton.Right)/2, (closeButton.Top+closeButton.Bottom)/2); hit != htClient {
		t.Fatalf("close button hit = %d, want HTCLIENT", hit)
	}
	if hit := w.hitTestClient(2, height/2); hit != htLeft {
		t.Fatalf("left edge hit = %d, want HTLEFT", hit)
	}
	if hit := w.hitTestClient(width/2, 2); hit != htTop {
		t.Fatalf("top edge hit = %d, want HTTOP", hit)
	}
	if hit := w.hitTestClient(width/2, height-2); hit != htBottom {
		t.Fatalf("bottom edge hit = %d, want HTBOTTOM", hit)
	}
	if hit := w.hitTestClient(width/2, w.contentTop()+10); hit != htClient {
		t.Fatalf("content hit = %d, want HTCLIENT", hit)
	}
}

func TestStartupTabStripPublishesWholeSession(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()
	w.active = 0
	w.tabs[1].name = "山水"
	ready := w.tabHits(w.tabLayout())
	for _, phase := range []*bool{&w.starting, &w.sessionPromptVisible, &w.restoringSession} {
		*phase = true
		hits := w.tabHits(w.tabLayout())
		if len(hits) != 1 || !w.tabs[hits[0].index].home || hits[0].hasClose {
			t.Fatalf("startup exposed tabs %+v", hits)
		}
		destination := ready[1].rect
		if hit, ok := w.tabHitAt((destination.Left+destination.Right)/2, (destination.Top+destination.Bottom)/2); ok && hit.index != 0 {
			t.Fatalf("partially prepared tab accepted input: %+v", hit)
		}
		if w.toolEnabled(toolNewTab) {
			t.Fatal("new tab enabled before startup completed")
		}
		*phase = false
	}
	if hits := w.tabHits(w.tabLayout()); !slices.Equal(hits, ready) {
		t.Fatalf("finished restore did not publish the whole strip: %+v", hits)
	}
}

func TestChromeCapturesWindowBounds(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	_, window := chromeTestWindow(t)
	defer window.destroy()
	setWindowPos(window.hwnd, -2100, -300, 800, 600)
	bounds, ok := currentWindowBounds(window.hwnd)
	if !ok {
		t.Fatal("currentWindowBounds failed")
	}
	if bounds.Width != 800 || bounds.Height != 600 || bounds.X != -2100 || bounds.Y != -300 {
		t.Fatalf("captured bounds = %+v", bounds)
	}
	normalized := normalizeWindowBounds(windowBounds{X: -50000, Y: -50000, Width: 800, Height: 600})
	if normalized.X == -50000 || normalized.Y == -50000 {
		t.Fatalf("off-screen placement was not normalized: %+v", normalized)
	}
}

func TestChromeCredentialPromptLayout(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()

	w.credentialPrompt = &credentialPrompt{
		Site: "测试站点", Host: "example.test", Username: "alice", Password: "secret",
	}
	w.layout()
	if got := w.contentRect().Top; got != w.contentTop()+40 {
		t.Fatalf("credential content top = %d, want %d", got, w.contentTop()+40)
	}
	buttons := w.credentialButtons()
	if len(buttons) != 2 {
		t.Fatalf("credential buttons = %+v", buttons)
	}
	save := buttons[0].rect
	if button, ok := w.credentialButtonAt((save.Left+save.Right)/2, (save.Top+save.Bottom)/2); !ok || button.id != credentialSaveButton {
		t.Fatalf("save button hit = %+v ok=%v", button, ok)
	}
	if button, ok := w.credentialButtonAt(10, w.contentTop()+2); ok {
		t.Fatalf("empty credential bar hit a button: %+v", button)
	}
	w.dismissCredentialPrompt()
	if w.credentialPrompt != nil {
		t.Fatal("prompt remained after dismiss")
	}
	if got := w.contentRect().Top; got != w.contentTop() {
		t.Fatalf("content top after dismiss = %d, want %d", got, w.contentTop())
	}
}

func TestChromeContentRectScalesWithDPI(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()
	_, height := window.clientSize()

	w.dpi = 96
	bounds := w.contentRect()
	if bounds.Top != 80 || bounds.Bottom != height-24 {
		t.Fatalf("96dpi content rect = %+v, height=%d", bounds, height)
	}

	w.dpi = 120
	bounds = w.contentRect()
	if bounds.Top != 100 || bounds.Bottom != height-30 {
		t.Fatalf("120dpi content rect = %+v, height=%d", bounds, height)
	}
}

func TestChromeTabAndToolbarHitTesting(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()

	hits := w.tabHits(w.tabLayout())
	if len(hits) != 3 {
		t.Fatalf("tab hits = %d", len(hits))
	}
	if hits[0].rect.Left != w.brandWidth()+6 || hits[0].rect.Top != 5 || hits[0].rect.Bottom != 40 {
		t.Fatalf("home tab rect = %+v", hits[0].rect)
	}
	if hits[0].hasClose {
		t.Fatal("home tab must not have a close button")
	}
	if !hits[1].hasClose || hits[1].closeRect.Right > hits[1].rect.Right {
		t.Fatalf("site tab close rect = %+v in %+v", hits[1].closeRect, hits[1].rect)
	}
	if hit, ok := w.tabHitAt(hits[1].rect.Left+8, hits[1].rect.Top+10); !ok || hit.index != 1 {
		t.Fatalf("tab hit = %+v ok=%v", hit, ok)
	}
	closePoint := hits[1].closeRect
	if hit, ok := w.tabHitAt((closePoint.Left+closePoint.Right)/2, (closePoint.Top+closePoint.Bottom)/2); !ok || !hit.hasClose {
		t.Fatalf("close hit = %+v ok=%v", hit, ok)
	}
	tools := w.navigationTools()
	if tools[0].id != toolBack || tools[1].id != toolForward || tools[2].id != toolReload {
		t.Fatalf("address bar navigation tools: %+v", tools)
	}
	if addr, ok := w.addressBarRect(); !ok || addr.Left != tools[2].rect.Right+w.s(14) {
		t.Fatalf("address should start directly after reload: %+v", addr)
	}
	back := tools[0].rect
	if tool, ok := w.toolHitAt((back.Left+back.Right)/2, (back.Top+back.Bottom)/2); !ok || tool.id != toolBack {
		t.Fatalf("back tool hit = %+v ok=%v", tool, ok)
	}
	chip := w.statusChipRect()
	if _, ok := w.toolHitAt((chip.Left+chip.Right)/2, (chip.Top+chip.Bottom)/2); ok {
		t.Fatal("status chip must not be a toolbar tool")
	}
}

func TestMaximizedTabTopEdge(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()

	// Set the maximized style on the offscreen test HWND without showing or moving it.
	const gwlStyle = ^uintptr(15)
	const wsMaximize = 0x01000000
	style, _, _ := user32.NewProc("GetWindowLongPtrW").Call(window.hwnd, gwlStyle)
	tab := w.tabHits(w.tabLayout())[2]
	x := (tab.closeRect.Left + tab.closeRect.Right) / 2
	if got := w.hitTestClient(x, 0); got != htTop {
		t.Fatalf("restored top edge = %d, want resize", got)
	}
	procSetWindowLongPtrW.Call(window.hwnd, gwlStyle, style|wsMaximize)
	defer procSetWindowLongPtrW.Call(window.hwnd, gwlStyle, style)
	if !windowIsZoomed(window.hwnd) {
		t.Fatal("offscreen test window did not enter maximized state")
	}
	if hit, ok := w.tabHitAt(x, 0); !ok || hit != tab || w.hitTestClient(x, 0) != htClient {
		t.Fatalf("maximized top edge missed tab %d: hit=%+v", tab.index, hit)
	}
	w.updateHover(x, 0)
	clickChrome(w, x, 0)
	if w.hoverTab != tab.index || w.hoverClose != -1 || w.active != tab.index || len(w.tabs) != 3 {
		t.Fatalf("click above close button: hover=%d close=%d active=%d count=%d", w.hoverTab, w.hoverClose, w.active, len(w.tabs))
	}
	layout := w.tabLayout()
	dragged := w.activeTab()
	targetX := w.tabHits(layout)[1].rect.Left + w.s(20)
	procSendMessageW.Call(window.hwnd, wmLButtonDown, 1, uintptr(x))
	procSendMessageW.Call(window.hwnd, wmMouseMove, 1, uintptr(targetX))
	procSendMessageW.Call(window.hwnd, wmLButtonUp, 0, uintptr(targetX))
	if w.active != 1 || w.tabs[1] != dragged {
		t.Fatal("dragging along the top edge did not move the selected tab")
	}
	if got := w.hitTestClient(layout.newTab.rect.Left+w.s(2), 0); got != htCaption {
		t.Fatalf("gap above + = %d, want caption", got)
	}
	for len(w.tabs) < 12 {
		w.tabs = append(w.tabs, &browserTab{})
	}
	w.dpi = 144
	layout = w.tabLayout()
	w.tabScroll = w.s(31)
	hit, ok := w.tabHitAt(layout.left, w.s(5)-1)
	if !ok || hit.index != 0 || hit.rect.Left >= layout.left {
		t.Fatal("visible part of a clipped tab missed its top edge")
	}
	if _, ok := w.tabHitAt(layout.left-1, 0); ok {
		t.Fatal("clipped tab captured the scroll control area")
	}
}

func TestChromeTabWidthsAdaptToWindowAndCount(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()

	width, _ := window.clientSize()
	left, right := w.tabViewport()
	chromeWidth := width - (right - left)
	for _, tc := range []struct {
		available, width, extra int32
		count                   int
		overflow                bool
	}{
		{800, 260, 0, 3, false}, // maximum width leaves room to drag the window
		{599, 199, 2, 3, false},
		{599, 149, 3, 4, false}, // share the three extra device pixels
		{464, 116, 0, 4, false}, // minimum widths fit exactly
		{463, 116, 0, 4, true},
		{599, 199, 2, 3, false}, // close a tab and fit again
	} {
		if len(w.tabs) < tc.count {
			w.tabs = append(w.tabs, &browserTab{name: "新标签页"})
		} else if len(w.tabs) > tc.count {
			w.closeTab(len(w.tabs) - 1)
		}
		setWindowPos(window.hwnd, -32768, -32768, chromeWidth+tc.available, 520)
		layout := w.tabLayout()
		button := w.tabScrollButtonRect(scrollRight)
		_, buttonHit := w.tabScrollButtonAt((button.Left+button.Right)/2, (button.Top+button.Bottom)/2)
		if got := layout.maxScroll > 0; got != tc.overflow || buttonHit != tc.overflow {
			t.Fatalf("viewport=%d tabs=%d: overflow=%v button hit=%v, want %v", tc.available, tc.count, got, buttonHit, tc.overflow)
		}
		hits := w.tabHits(layout)
		for i, hit := range hits {
			if i > 0 && hit.rect.Left != hits[i-1].rect.Right {
				t.Fatalf("dead space between tabs %d and %d", i-1, i)
			}
			want := tc.width
			if int32(i) < tc.extra {
				want++
			}
			if got := hit.rect.Right - hit.rect.Left; got != want {
				t.Fatalf("viewport=%d tabs=%d: tab %d width=%d, want %d", tc.available, tc.count, i, got, want)
			}
		}
		if !tc.overflow && w.tabScroll != 0 {
			t.Fatalf("scroll remained after tabs fit: %d", w.tabScroll)
		}
	}
}

func TestChromeNewTabButtonPlacement(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()
	for _, dpi := range []uint32{96, 120, 144} {
		w.dpi = dpi
		for _, tc := range []struct {
			width int32
			count int
		}{{1200, 1}, {900, 3}, {560, 12}} {
			setWindowPos(window.hwnd, -32768, -32768, w.s(tc.width), w.s(500))
			w.tabs = w.tabs[:1]
			for len(w.tabs) < tc.count {
				w.tabs = append(w.tabs, &browserTab{})
			}
			layout := w.tabLayout()
			r := layout.newTab.rect
			x, y := (r.Left+r.Right)/2, (r.Top+r.Bottom)/2
			if r.Right > w.windowButtons()[0].rect.Left || r.Top < w.tabBarTop() || r.Bottom > w.tabBarBottom() {
				t.Fatalf("dpi=%d button overlaps adjacent controls: %+v", dpi, r)
			}
			if layout.maxScroll > 0 {
				if r.Left <= w.tabScrollButtonRect(scrollRight).Right {
					t.Fatal("new tab covers the scroll arrow")
				}
				w.ensureTabVisible(tc.count - 1)
				if w.tabScroll != layout.maxScroll || w.tabLayout().newTab.rect != r {
					t.Fatal("new tab button scrolled away")
				}
			} else {
				last := w.tabHits(layout)[tc.count-1].rect
				if r.Left != last.Right+w.s(newTabButtonGap) {
					t.Fatalf("new tab does not follow last tab: %+v after %+v", r, last)
				}
			}
			tool, ok := w.toolHitAt(x, y)
			if !ok || tool.id != toolNewTab || w.hitTestClient(x, y) != htClient || !w.pointerClickable(x, y) {
				t.Fatal("new tab button cannot receive a click")
			}
			if _, ok := w.tabHitAt(x, y); ok {
				t.Fatal("new tab button is a draggable tab")
			}
			if tc.count == 1 && w.hitTestClient(r.Right+w.s(10), y) != htCaption {
				t.Fatal("space after new tab should drag the window")
			}
		}
	}
}

func TestChromeDraggingTabsKeepsHitTargets(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()

	before := w.tabHits(w.tabLayout())
	start, target := before[1].rect, before[2].rect
	clickChromePoint := func(x, y int32) uintptr { return uintptr(uint16(x)) | uintptr(uint16(y))<<16 }
	w.handleChromeMessage(wmLButtonDown, 1, clickChromePoint(start.Left+8, start.Top+10))
	dragged := w.tabs[1]
	movePoint := clickChromePoint(target.Left+8, target.Top+10)
	w.handleChromeMessage(wmMouseMove, 1, movePoint)
	if w.tabs[2] != dragged || !w.dragActive {
		t.Fatal("drag did not reorder tabs through their hit targets")
	}
	w.handleChromeMessage(wmLButtonUp, 0, movePoint)
	if hits := w.tabHits(w.tabLayout()); !slices.Equal(before, hits) {
		t.Fatalf("reordering moved hit targets: before=%+v after=%+v", before, hits)
	}
}

func TestChromeToolEnabledState(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()

	if !w.toolEnabled(toolBack) || w.toolEnabled(toolForward) {
		t.Fatal("history tool state does not follow the active tab")
	}
	if !w.toolEnabled(toolNewTab) {
		t.Fatal("new tab should be enabled when browsing")
	}
	w.active = 0
	if !w.toolEnabled(toolNewTab) {
		t.Fatal("new tab should be available on the start page")
	}
}

func TestChromeKeepsActiveTabVisibleOnOverflow(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()
	setWindowPos(window.hwnd, -32768, -32768, 640, 520)
	for i := 0; i < 8; i++ {
		w.tabs = append(w.tabs, &browserTab{id: "extra", name: "扩展标签 · service.internal"})
	}
	w.active = len(w.tabs) - 1
	w.ensureTabVisible(w.active)
	layout := w.tabLayout()
	hits := w.tabHits(layout)
	active := hits[len(hits)-1]
	if active.rect.Left < layout.left || active.rect.Right != layout.right || !active.hasClose || w.tabScroll != layout.maxScroll {
		t.Fatalf("active tab not fitted at right scroll limit: hit=%+v layout=%+v scroll=%d", active, layout, w.tabScroll)
	}
	leftButton := w.tabScrollButtonRect(scrollLeft)
	side, ok := w.tabScrollButtonAt((leftButton.Left+leftButton.Right)/2, (leftButton.Top+leftButton.Bottom)/2)
	if !ok || side != scrollLeft || !w.canScrollTabs(scrollLeft) {
		t.Fatalf("left scroll button: side=%d ok=%v scroll=%d", side, ok, w.tabScroll)
	}
	before := w.tabScroll
	w.scrollTabPage(scrollLeft)
	if w.tabScroll >= before {
		t.Fatalf("left scroll button did not scroll: before=%d after=%d", before, w.tabScroll)
	}
	before = w.tabScroll
	w.scrollTabs(-120)
	if w.tabScroll <= before {
		t.Fatal("mouse wheel did not scroll right")
	}
	w.activateTab(0)
	w.scrollTabs(120)
	if w.tabScroll != 0 || w.canScrollTabs(scrollLeft) {
		t.Fatalf("scroll crossed left limit: %d", w.tabScroll)
	}
}

func TestChromeCredentialNoticeExpires(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, window := chromeTestWindow(t)
	defer window.destroy()
	w.showCredentialNotice("密码已保存到密码库", true)
	if w.credentialNotice == "" || !w.credentialNoticeOK {
		t.Fatalf("credential notice = %q ok=%v", w.credentialNotice, w.credentialNoticeOK)
	}
	if !w.handleChromeMessage(wmTimer, credentialNoticeTimer, 0) {
		t.Fatal("credential notice timer was not handled")
	}
	if w.credentialNotice != "" {
		t.Fatalf("credential notice remained after timer: %q", w.credentialNotice)
	}
}
