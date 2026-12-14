//go:build windows

package browserhost

import (
	"fmt"
	"strings"
	"syscall"
	"unsafe"

	com "github.com/shanshuiapi/shanshui-zifang/internal/webview2/com"
	"golang.org/x/sys/windows/registry"
)

const (
	chromeFace  = "Microsoft YaHei UI"
	chromeIcon  = "Segoe MDL2 Assets"
	iconBack    = "\uE72B"
	iconForward = "\uE72A"
	iconReload  = "\uE72C"
	iconStop    = "\uE71A"
	iconClose   = "\uE8BB"
	iconAdd     = "\uE710"
	iconHome    = "\uE80F"
	iconGlobe   = "\uE774"
	iconLeft    = "\uE76B"
	iconRight   = "\uE76C"
	iconMin     = "\uE921"
	iconMax     = "\uE922"
	iconRestore = "\uE923"
)

const (
	scrollLeft = iota
	scrollRight
)

const wmMoveMessage = 0x0003

const (
	windowButtonMin = 1 + iota
	windowButtonMax
	windowButtonClose
)

const (
	credentialSaveButton = 1 + iota
	credentialDismissButton
)

type chromeTheme struct {
	bg                 uint32
	card               uint32
	field, toolbarBase uint32
	border             uint32
	text               uint32
	secondary          uint32
	muted              uint32
	accent             uint32
	success            uint32
	warning            uint32
	danger             uint32
	hover              uint32
	pressed            uint32

	tabHover uint32
}

func (w *TunnelWindow) chromeTheme() chromeTheme {
	if w.dark {
		return chromeTheme{
			tabHover: colorRef(19, 19, 19),
			field:    colorRef(12, 12, 12), toolbarBase: colorRef(15, 15, 15),
			bg: colorRef(0, 0, 0), card: colorRef(26, 26, 26), border: colorRef(62, 62, 62),
			text: colorRef(245, 245, 245), secondary: colorRef(205, 205, 205), muted: colorRef(150, 150, 150),
			accent:  colorRef(217, 217, 217),
			success: colorRef(164, 197, 172),
			warning: colorRef(226, 187, 123),
			danger:  colorRef(240, 165, 159),
			hover:   colorRef(39, 39, 39), pressed: colorRef(53, 53, 53),
		}
	}
	return chromeTheme{
		tabHover: colorRef(242, 242, 241),
		field:    colorRef(255, 255, 255), toolbarBase: colorRef(233, 233, 232),
		bg: colorRef(231, 231, 230), card: colorRef(253, 253, 252), border: colorRef(203, 203, 202),
		text: colorRef(27, 27, 27), secondary: colorRef(91, 91, 91), muted: colorRef(128, 128, 128),
		accent:  colorRef(53, 53, 53),
		success: colorRef(52, 102, 75),
		warning: colorRef(128, 85, 16),
		danger:  colorRef(160, 53, 49),
		hover:   colorRef(232, 232, 232), pressed: colorRef(220, 220, 220),
	}
}

func systemUsesDarkMode() bool {
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Themes\Personalize`, registry.QUERY_VALUE)
	if err != nil {
		return false
	}
	defer key.Close()
	value, _, err := key.GetIntegerValue("AppsUseLightTheme")
	return err == nil && value == 0
}

func (w *TunnelWindow) invalidate() {
	if w != nil && w.window != nil {
		invalidateWindow(w.window.hwnd)
	}
}

func (w *TunnelWindow) backgroundRGB() (uint8, uint8, uint8) {
	color := w.chromeTheme().bg
	return uint8(color & 0xff), uint8((color >> 8) & 0xff), uint8((color >> 16) & 0xff)
}

func (w *TunnelWindow) applyPageBackgrounds() {
	red, green, blue := w.backgroundRGB()
	for _, tab := range w.tabs {
		if tab.page != nil {
			tab.page.SetDefaultBackgroundColor(red, green, blue)
			if tab.page.webview != nil && (tab.home || tab.page.internalPage) {
				_ = tab.page.webview.ExecuteScript(`if (location.href === "about:blank" && document.documentElement?.hasAttribute("data-shanshui-page")) document.documentElement.dataset.theme = "`+documentTheme(w.dark)+`"`, nil)
			}
		}
	}
}

func (w *TunnelWindow) s(value int32) int32 {
	dpi := w.dpi
	if dpi == 0 {
		dpi = 96
	}
	return value * int32(dpi) / 96
}

func (w *TunnelWindow) fontHeight(points int32) int32 {
	dpi := w.dpi
	if dpi == 0 {
		dpi = 96
	}
	return -int32(int64(points) * int64(dpi) / 72)
}

func (w *TunnelWindow) topBarHeight() int32  { return w.s(40) }
func (w *TunnelWindow) toolbarHeight() int32 { return w.s(40) }
func (w *TunnelWindow) statusHeight() int32  { return w.s(24) }
func (w *TunnelWindow) tabBarTop() int32     { return 0 }
func (w *TunnelWindow) tabBarBottom() int32  { return w.topBarHeight() }
func (w *TunnelWindow) contentTop() int32    { return w.topBarHeight() + w.toolbarHeight() }

func (w *TunnelWindow) credentialBarHeight() int32 {
	if w == nil || w.credentialPrompt == nil {
		return 0
	}
	return w.s(40)
}

func (w *TunnelWindow) contentViewTop() int32 {
	return w.contentTop() + w.credentialBarHeight()
}

// A web document owns its navigation row inside the Gecko window. Place any
// native credential prompt above that row so it stays visible and clickable.
func (w *TunnelWindow) credentialBarTop() int32 {
	if w.engineNavigationPage() != nil {
		return w.tabBarBottom()
	}
	return w.contentTop()
}

func (w *TunnelWindow) contentRect() com.RECT {
	width, height := w.window.clientSize()
	top := w.contentViewTop()
	bottom := height - w.statusHeight()
	if bottom < top+w.s(40) {
		bottom = top + w.s(40)
	}
	return com.RECT{Left: 0, Top: top, Right: width, Bottom: bottom}
}

type tabHit struct {
	index     int
	rect      rect
	closeRect rect
	hasClose  bool
}

func pointInRect(r rect, x, y int32) bool {
	return x >= r.Left && x < r.Right && y >= r.Top && y < r.Bottom
}

func (w *TunnelWindow) measureText(text string) int32 {
	width := int32(0)
	for _, r := range text {
		switch {
		case r >= 0x2E80:
			width += w.s(13)
		case r >= 0x2000:
			width += w.s(10)
		default:
			width += w.s(7)
		}
	}
	return width
}

func (w *TunnelWindow) windowControlsWidth() int32 {
	return w.s(46) * 3
}

func (w *TunnelWindow) brandWidth() int32 {
	width, _ := w.window.clientSize()
	// Keep the tab strip anchored when switching between browser identities.
	return min(w.s(158), max(w.s(120), width-w.windowControlsWidth()-w.s(220)))
}

func (w *TunnelWindow) brandRect() rect {
	return rect{Left: 0, Top: 0, Right: w.brandWidth(), Bottom: w.topBarHeight()}
}

const (
	newTabButtonSize = 28
	newTabButtonGap  = 6
)

// The scrollable tab area ends before the new-tab button and the window controls.
func (w *TunnelWindow) tabViewport() (int32, int32) {
	width, _ := w.window.clientSize()
	newTabSpace := w.s(newTabButtonGap) + w.s(newTabButtonSize)
	return w.brandWidth() + w.s(6), width - w.windowControlsWidth() - w.s(6) - newTabSpace
}

const tabCornerDiameter = 18 // Win32 RoundRect uses the diameter of each corner arc.

type tabStripLayout struct {
	tabs        []*browserTab
	newTab      chromeTool
	left, right int32
	width       int32
	extra       int32 // leading tabs receive one extra device pixel
	maxScroll   int32
}

func (w *TunnelWindow) tabLayout() tabStripLayout {
	if w.window == nil {
		return tabStripLayout{}
	}
	left, right := w.tabViewport()
	tabs := w.tabs
	if w.browserOperationsPaused() && len(tabs) > 0 {
		// The start page owns the window until the restore decision and batch are complete.
		tabs = tabs[:1]
	}
	count := int32(len(tabs))
	minWidth, maxWidth := w.s(116), w.s(260)
	// Follow the last tab until the strip fills, then stay beside the scroll controls.
	x := min(left+count*maxWidth, right) + w.s(newTabButtonGap)
	size := w.s(newTabButtonSize)
	y := (w.tabBarBottom() - size) / 2
	layout := tabStripLayout{
		tabs: tabs, left: left, right: right,
		newTab: chromeTool{toolNewTab, rect{x, y, x + size, y + size}, iconAdd},
	}
	if count == 0 {
		return layout
	}
	available := right - left
	// Reserve space for scroll buttons only when the minimum widths no longer fit.
	switch {
	case available < minWidth*count:
		layout.width = minWidth
		layout.left += w.s(28)
		layout.right -= w.s(28)
		layout.maxScroll = count*minWidth - (layout.right - layout.left)
	case available >= maxWidth*count:
		layout.width = maxWidth
	default:
		layout.width = available / count
		layout.extra = available % count
	}
	return layout
}

// tabSpan returns the unscrolled interval relative to the tab viewport.
func (l tabStripLayout) tabSpan(index int) (int32, int32) {
	i := int32(index)
	left := i*l.width + min(i, l.extra)
	right := left + l.width
	if i < l.extra {
		right++
	}
	return left, right
}

// tabIndex inverts tabSpan for a nonnegative offset in the strip. An index
// beyond the last tab is the empty draggable space after a short row.
func (l tabStripLayout) tabIndex(offset int32) int {
	widePixels := l.extra * (l.width + 1)
	if offset < widePixels {
		return int(offset / (l.width + 1))
	}
	return int(l.extra + (offset-widePixels)/l.width)
}

func (l tabStripLayout) clampScroll(offset int32) int32 {
	return min(max(offset, 0), l.maxScroll)
}

func (l tabStripLayout) canScroll(side int, offset int32) bool {
	offset = l.clampScroll(offset)
	if side == scrollLeft {
		return offset > 0
	}
	return offset < l.maxScroll
}

func (w *TunnelWindow) tabHits(layout tabStripLayout) []tabHit {
	if len(layout.tabs) == 0 || layout.right <= layout.left {
		return nil
	}
	scroll := layout.clampScroll(w.tabScroll)
	first := layout.tabIndex(scroll)
	end := min(len(layout.tabs), layout.tabIndex(scroll+layout.right-layout.left-1)+1)
	hits := make([]tabHit, 0, end-first)
	for i := first; i < end; i++ {
		hits = append(hits, w.tabHit(layout, scroll, i))
	}
	return hits
}

func (w *TunnelWindow) tabHit(layout tabStripLayout, scroll int32, index int) tabHit {
	origin := layout.left - scroll
	top := w.tabBarTop() + w.s(5)
	bottom := w.tabBarBottom()
	left, right := layout.tabSpan(index)
	r := rect{Left: origin + left, Top: top, Right: origin + right, Bottom: bottom}
	hit := tabHit{index: index, rect: r}
	if !layout.tabs[index].home {
		closeSize := w.s(20)
		closeRight := r.Right - w.s(14)
		closeTop := (w.tabBarTop() + bottom - closeSize) / 2
		hit.closeRect = rect{Left: closeRight - closeSize, Top: closeTop, Right: closeRight, Bottom: closeTop + closeSize}
		hit.hasClose = r.Left >= layout.left && r.Right <= layout.right
	}
	return hit
}

func (w *TunnelWindow) tabScrollButtonRect(side int) rect {
	left, right := w.tabViewport()
	size := w.s(22)
	top := w.tabBarTop() + w.s(9)
	if side == scrollLeft {
		return rect{Left: left + w.s(2), Top: top, Right: left + w.s(2) + size, Bottom: top + size}
	}
	return rect{Left: right - w.s(2) - size, Top: top, Right: right - w.s(2), Bottom: top + size}
}

func (w *TunnelWindow) canScrollTabs(side int) bool {
	return w.tabLayout().canScroll(side, w.tabScroll)
}

func (w *TunnelWindow) tabScrollButtonAt(x, y int32) (int, bool) {
	if w.tabLayout().maxScroll == 0 {
		return 0, false
	}
	for _, side := range []int{scrollLeft, scrollRight} {
		if pointInRect(w.tabScrollButtonRect(side), x, y) {
			return side, true
		}
	}
	return 0, false
}

func (w *TunnelWindow) scrollTabPage(side int) {
	step := w.s(140)
	if side == scrollLeft {
		step = -step
	}
	w.scrollTabStrip(step)
}

type chromeTool struct {
	id   int
	rect rect
	icon string
}

func (w *TunnelWindow) navigationTools() [3]chromeTool {
	reloadIcon := iconReload
	if tab := w.activeTab(); tab != nil && tab.state.Loading {
		reloadIcon = iconStop
	}
	tools := [3]chromeTool{
		{id: toolBack, icon: iconBack},
		{id: toolForward, icon: iconForward},
		{id: toolReload, icon: reloadIcon},
	}
	top, size := w.tabBarBottom()+w.s(6), w.s(28)
	x := w.s(10)
	for i := range tools {
		tools[i].rect = rect{x, top, x + size, top + size}
		x += size + w.s(4)
	}
	return tools
}

func (w *TunnelWindow) toolEnabled(id int) bool {
	if w.browserOperationsPaused() {
		return false
	}
	tab := w.activeTab()
	switch id {
	case toolBack:
		return tab != nil && tab.state.CanGoBack
	case toolForward:
		return tab != nil && tab.state.CanGoForward
	case toolReload:
		return tab != nil && !tab.page.isOpeningPreset()
	case toolNewTab:
		return true
	}
	return false
}

// addressBarRect is the toolbar space between the tools and the status chip.
// The tab title lives in the tab strip, so the address bar gets the full room.
func (w *TunnelWindow) addressBarRect() (rect, bool) {
	tab := w.activeTab()
	if w == nil || w.window == nil || tab == nil || w.browserOperationsPaused() || w.engineNavigationPage() != nil {
		return rect{}, false
	}
	tools := w.navigationTools()
	top := w.tabBarBottom()
	bottom := w.contentTop()
	left := tools[len(tools)-1].rect.Right + w.s(14)
	right := w.statusChipRect().Left - w.s(8)
	if right-left < w.s(80) {
		return rect{}, false
	}
	return rect{Left: left, Top: top + w.s(6), Right: right, Bottom: bottom - w.s(6)}, true
}

func (w *TunnelWindow) paintAddressBar(hdc uintptr, theme chromeTheme, r rect) {
	if w == nil || r.Right <= r.Left || r.Bottom <= r.Top {
		return
	}
	border := theme.border
	if w.addressEditing {
		border = theme.accent
	}
	roundFill(hdc, r, w.s(8), theme.field, border)
	if w.addressEditing {
		fillRect(hdc, rect{r.Left + w.s(4), r.Bottom - w.s(2), r.Right - w.s(4), r.Bottom}, border)
	}
}

func (w *TunnelWindow) statusChipRect() rect {
	width, _ := w.window.clientSize()
	chipWidth := w.s(132)
	chipHeight := w.s(24)
	right := width - w.s(10)
	top := w.tabBarBottom() + (w.toolbarHeight()-chipHeight)/2
	return rect{Left: right - chipWidth, Top: top, Right: right, Bottom: top + chipHeight}
}

func browserStatusChipText(status string) string {
	if status == "local" {
		return "浏览器 · 仅本机"
	}
	return "链路 · " + tunnelStatusLabel(status)
}

func (w *TunnelWindow) statusColor(theme chromeTheme) uint32 {
	if strings.HasPrefix(w.status, "tor-connecting:") {
		return theme.warning
	}
	switch w.status {
	case "connected":
		return theme.success
	case "connecting", "initial-retry", "retrying", "waiting":
		return theme.warning
	case "failed":
		return theme.danger
	default:
		return theme.muted
	}
}

type chromeWindowButton struct {
	id   int
	rect rect
	icon string
}

func (w *TunnelWindow) windowButtons() []chromeWindowButton {
	width, _ := w.window.clientSize()
	height := w.topBarHeight()
	buttonWidth := w.s(46)
	x := width - buttonWidth*3
	icons := []string{iconMin, iconMax, iconClose}
	if windowIsZoomed(w.window.hwnd) || w.previewMaximized {
		icons[1] = iconRestore
	}
	buttons := make([]chromeWindowButton, 0, 3)
	for i, id := range []int{windowButtonMin, windowButtonMax, windowButtonClose} {
		buttons = append(buttons, chromeWindowButton{
			id:   id,
			rect: rect{Left: x, Top: 0, Right: x + buttonWidth, Bottom: height},
			icon: icons[i],
		})
		x += buttonWidth
	}
	return buttons
}

func (w *TunnelWindow) windowButtonAt(x, y int32) (chromeWindowButton, bool) {
	if y < 0 || y >= w.topBarHeight() {
		return chromeWindowButton{}, false
	}
	for _, button := range w.windowButtons() {
		if pointInRect(button.rect, x, y) {
			return button, true
		}
	}
	return chromeWindowButton{}, false
}

func (w *TunnelWindow) performWindowButton(id int) {
	if w == nil || w.window == nil {
		return
	}
	switch id {
	case windowButtonMin:
		procShowWindow.Call(w.window.hwnd, swMinimize)
	case windowButtonMax:
		if windowIsZoomed(w.window.hwnd) {
			procShowWindow.Call(w.window.hwnd, swRestore)
		} else {
			procShowWindow.Call(w.window.hwnd, swMaximize)
		}
		w.emitWindowPlacement()
	case windowButtonClose:
		procPostMessageW.Call(w.window.hwnd, wmClose, 0, 0)
	}
}

type credentialButton struct {
	id    int
	rect  rect
	label string
}

func (w *TunnelWindow) credentialButtons() []credentialButton {
	height := w.credentialBarHeight()
	if height == 0 {
		return nil
	}
	width, _ := w.window.clientSize()
	buttonHeight := w.s(26)
	top := w.credentialBarTop() + (height-buttonHeight)/2
	dismissWidth := w.s(76)
	saveWidth := w.s(64)
	gap := w.s(8)
	right := width - w.s(12)
	dismiss := rect{Left: right - dismissWidth, Top: top, Right: right, Bottom: top + buttonHeight}
	save := rect{Left: dismiss.Left - gap - saveWidth, Top: top, Right: dismiss.Left - gap, Bottom: top + buttonHeight}
	return []credentialButton{
		{id: credentialSaveButton, rect: save, label: "保存"},
		{id: credentialDismissButton, rect: dismiss, label: "不保存"},
	}
}

func (w *TunnelWindow) credentialButtonAt(x, y int32) (credentialButton, bool) {
	if w.credentialPrompt == nil || y < w.credentialBarTop() || y >= w.credentialBarTop()+w.credentialBarHeight() {
		return credentialButton{}, false
	}
	for _, button := range w.credentialButtons() {
		if pointInRect(button.rect, x, y) {
			return button, true
		}
	}
	return credentialButton{}, false
}

func (w *TunnelWindow) performCredentialButton(id int) {
	switch id {
	case credentialSaveButton:
		w.saveCredentialPrompt()
	case credentialDismissButton:
		w.dismissCredentialPrompt()
	}
}

func (w *TunnelWindow) hitTest(lparam uintptr) uintptr {
	if w == nil || w.window == nil {
		return htClient
	}
	sx := int32(int16(uint16(lparam & 0xffff)))
	sy := int32(int16(uint16((lparam >> 16) & 0xffff)))
	x, y := screenToClient(w.window.hwnd, sx, sy)
	return w.hitTestClient(x, y)
}

func (w *TunnelWindow) hitTestClient(x, y int32) uintptr {
	if w == nil || w.window == nil {
		return htClient
	}
	width, height := w.window.clientSize()
	// Controls inside the merged top bar must win over the resize border;
	// otherwise the top few pixels of the window buttons act as a resize edge.
	if y >= 0 && y < w.topBarHeight() {
		if _, ok := w.windowButtonAt(x, y); ok {
			return htClient
		}
		if _, ok := w.toolHitAt(x, y); ok {
			return htClient
		}
		if _, ok := w.tabScrollButtonAt(x, y); ok {
			return htClient
		}
		if _, ok := w.tabHitAt(x, y); ok {
			return htClient
		}
	}
	if !windowIsZoomed(w.window.hwnd) {
		border := w.s(6)
		left := x < border
		right := x >= width-border
		top := y < border
		bottom := y >= height-border
		switch {
		case top && left:
			return htTopLeft
		case top && right:
			return htTopRight
		case bottom && left:
			return htBottomLeft
		case bottom && right:
			return htBottomRight
		case left:
			return htLeft
		case right:
			return htRight
		case top:
			return htTop
		case bottom:
			return htBottom
		}
	}
	if y >= 0 && y < w.topBarHeight() {
		return htCaption
	}
	return htClient
}

func (w *TunnelWindow) paintInitialBackground() {
	if w == nil || w.window == nil || w.window.hwnd == 0 {
		return
	}
	width, height := w.window.clientSize()
	if width <= 0 || height <= 0 {
		return
	}
	hdc, _, _ := procGetDC.Call(w.window.hwnd)
	if hdc == 0 {
		return
	}
	fillRect(hdc, rect{0, 0, width, height}, w.chromeTheme().bg)
	procReleaseDC.Call(w.window.hwnd, hdc)
}

func (w *TunnelWindow) paint() {
	if w == nil || w.window == nil || w.window.hwnd == 0 {
		return
	}
	hdc, ps := beginPaint(w.window.hwnd)
	defer endPaint(w.window.hwnd, &ps)
	if windowIsMinimized(w.window.hwnd) {
		return
	}
	width, height := w.window.clientSize()
	if width <= 0 || height <= 0 {
		return
	}
	if w.ensureBackBuffer(width, height) == 0 {
		w.paintChrome(hdc)
		return
	}
	w.paintChrome(w.backDC)
	procBitBlt.Call(hdc, 0, 0, uintptr(width), uintptr(height), w.backDC, 0, 0, srcCopy)
}

func (w *TunnelWindow) ensureBackBuffer(width, height int32) uintptr {
	if w.backDC != 0 && w.backWidth == width && w.backHeight == height {
		return w.backDC
	}
	w.releaseBackBuffer()
	screen, _, _ := procGetDC.Call(w.window.hwnd)
	if screen == 0 {
		return 0
	}
	mem, _, _ := procCreateCompatibleDC.Call(screen)
	bitmap, _, _ := procCreateCompatibleBitmap.Call(screen, uintptr(width), uintptr(height))
	procReleaseDC.Call(w.window.hwnd, screen)
	if mem == 0 || bitmap == 0 {
		if bitmap != 0 {
			procDeleteObject.Call(bitmap)
		}
		if mem != 0 {
			procDeleteDC.Call(mem)
		}
		return 0
	}
	old, _, _ := procSelectObject.Call(mem, bitmap)
	w.backDC = mem
	w.backBitmap = bitmap
	w.backOldBitmap = old
	w.backWidth = width
	w.backHeight = height
	return mem
}

func (w *TunnelWindow) releaseBackBuffer() {
	if w.backDC != 0 {
		if w.backOldBitmap != 0 {
			procSelectObject.Call(w.backDC, w.backOldBitmap)
		}
		if w.backBitmap != 0 {
			procDeleteObject.Call(w.backBitmap)
		}
		procDeleteDC.Call(w.backDC)
	}
	w.backDC = 0
	w.backBitmap = 0
	w.backOldBitmap = 0
	w.backWidth = 0
	w.backHeight = 0
}

func (w *TunnelWindow) paintBrand(hdc uintptr, theme chromeTheme) {
	height := w.topBarHeight()
	brand := w.brandRect()
	viewportLeft, _ := w.tabViewport()
	fillRect(hdc, rect{0, 0, viewportLeft, height}, theme.bg)
	iconSize := w.s(22)
	iconLeft := w.s(12)
	iconTop := (height - iconSize) / 2
	iconRect := rect{Left: iconLeft, Top: iconTop, Right: iconLeft + iconSize, Bottom: iconTop + iconSize}
	roundFill(hdc, iconRect, w.s(6), theme.accent, theme.accent)
	drawMountainMark(hdc, iconRect, theme.card, w.s(1))
	drawTextLine(hdc, rect{Left: w.s(40), Top: 0, Right: brand.Right - w.s(10), Bottom: height}, w.brandLabel(), w.fontHeight(10), 600, chromeFace, func() uint32 {
		if w.focused {
			return theme.text
		}
		return theme.secondary
	}(), dtLeft|dtEndEllipsis)
	if brand.Right > w.s(20) {
		fillRect(hdc, rect{Left: brand.Right - 1, Top: w.s(10), Right: brand.Right, Bottom: height - w.s(10)}, theme.border)
	}
}

func (w *TunnelWindow) paintWindowControls(hdc uintptr, theme chromeTheme, width int32) {
	height := w.topBarHeight()
	fillRect(hdc, rect{Left: width - w.windowControlsWidth(), Top: 0, Right: width, Bottom: height}, theme.bg)
	for _, button := range w.windowButtons() {
		hovered := w.hoverWindow == button.id
		pressed := w.pressedWindow == button.id
		color := theme.text
		if hovered || pressed {
			fill := theme.hover
			if pressed {
				fill = theme.pressed
			}
			if button.id == windowButtonClose {
				fill = colorRef(196, 43, 28)
				color = colorRef(255, 255, 255)
			}
			fillRect(hdc, button.rect, fill)
		}
		drawTextLine(hdc, button.rect, button.icon, w.fontHeight(8), 400, chromeIcon, color, dtCenter)
	}
}

func (w *TunnelWindow) paintCredentialBar(hdc uintptr, theme chromeTheme, width int32) {
	if w.credentialPrompt == nil {
		return
	}
	top := w.credentialBarTop()
	height := w.credentialBarHeight()
	bar := rect{0, top, width, top + height}
	fillRect(hdc, bar, theme.card)
	fillRect(hdc, rect{0, top, width, top + 1}, theme.border)
	fillRect(hdc, rect{0, top, w.s(3), top + height}, theme.accent)

	buttons := w.credentialButtons()
	textRight := width - w.s(12)
	if len(buttons) > 0 {
		textRight = buttons[0].rect.Left - w.s(10)
	}
	host := w.credentialPrompt.Host
	if host == "" {
		host = w.credentialPrompt.Site
	}
	label := "保存密码？ " + w.credentialPrompt.Username + " @ " + host
	drawTextLine(hdc, rect{Left: w.s(14), Top: top, Right: textRight, Bottom: top + height}, label, w.fontHeight(9), 500, chromeFace, theme.text, dtLeft|dtEndEllipsis)

	for _, button := range buttons {
		hovered := w.hoverCredential == button.id
		pressed := w.pressedCredential == button.id
		fill := theme.card
		border := theme.border
		color := theme.text
		if button.id == credentialSaveButton {
			fill = theme.accent
			border = theme.accent
			color = theme.card
			if hovered || pressed {
				fill = theme.secondary
				border = fill
			}
		} else if hovered || pressed {
			fill = theme.hover
		}
		roundFill(hdc, button.rect, w.s(6), fill, border)
		drawTextLine(hdc, button.rect, button.label, w.fontHeight(9), 500, chromeFace, color, dtCenter)
	}
	fillRect(hdc, rect{0, top + height - 1, width, top + height}, theme.border)
}

func (w *TunnelWindow) paintChrome(hdc uintptr) {
	width, height := w.window.clientSize()
	if width <= 0 || height <= 0 {
		return
	}
	if w.closed {
		w.paintBrowserProgress(hdc, rect{0, 0, width, height}, w.closing.started, w.closing.motion, closingLabel)
		return
	}
	theme := w.chromeTheme()
	toolTop := w.tabBarBottom()
	contentTop := w.contentTop()
	statusTop := height - w.statusHeight()

	fillRect(hdc, rect{0, 0, width, height}, theme.bg)

	layout := w.tabLayout()
	hits := w.tabHits(layout)
	var savedDC uintptr
	if layout.maxScroll > 0 {
		savedDC, _, _ = procSaveDC.Call(hdc)
		if savedDC != 0 {
			clipRect(hdc, rect{Left: layout.left, Top: 0, Right: layout.right, Bottom: toolTop})
		}
	}
	for _, hit := range hits {
		// The divider belongs to the next tab, inside its click target.
		if hit.index > 0 && hit.rect.Left > layout.left && hit.index != w.active && hit.index-1 != w.active {
			mid := toolTop / 2
			fillRect(hdc, rect{hit.rect.Left, mid - w.s(8), hit.rect.Left + w.s(2), mid + w.s(8)}, theme.border)
		}
		w.paintTab(hdc, theme, hit)
	}
	if savedDC != 0 {
		procRestoreDC.Call(hdc, savedDC)
	}
	if layout.maxScroll > 0 {
		for _, side := range []int{scrollLeft, scrollRight} {
			r := w.tabScrollButtonRect(side)
			enabled := layout.canScroll(side, w.tabScroll)
			fill, border := theme.bg, theme.bg
			color := theme.muted
			icon := iconLeft
			if side == scrollRight {
				icon = iconRight
			}
			if enabled {
				fill, border = theme.card, theme.border
				color = theme.secondary
				if w.hoverScroll == side {
					fill, border = theme.hover, theme.border
					color = theme.text
				}
			}
			roundFill(hdc, r, w.s(14), fill, border)
			drawTextLine(hdc, r, icon, w.fontHeight(9), 400, chromeIcon, color, dtCenter)
		}
	}
	w.paintBrand(hdc, theme)
	w.paintWindowControls(hdc, theme, width)
	w.paintTool(hdc, theme, layout.newTab)

	joinBottom := toolTop + w.s(3)
	fillRect(hdc, rect{0, toolTop, width, joinBottom}, theme.card)
	fillVerticalGradient(hdc, rect{0, joinBottom, width, contentTop}, theme.card, theme.toolbarBase)
	fillRect(hdc, rect{0, contentTop - 1, width, contentTop}, theme.border)

	for _, tool := range w.navigationTools() {
		w.paintTool(hdc, theme, tool)
	}

	if addrRect, ok := w.addressBarRect(); ok {
		w.paintAddressBar(hdc, theme, addrRect)
	}

	chip := w.statusChipRect()
	fg := w.statusColor(theme)
	fillRect(hdc, rect{chip.Left, chip.Top + w.s(4), chip.Left + 1, chip.Bottom - w.s(4)}, theme.border)
	dot := w.s(8)
	dotTop := chip.Top + (chip.Bottom-chip.Top-dot)/2
	fillCircle(hdc, rect{Left: chip.Left + w.s(10), Top: dotTop, Right: chip.Left + w.s(10) + dot, Bottom: dotTop + dot}, fg)
	drawTextLine(hdc, rect{Left: chip.Left + w.s(24), Top: chip.Top, Right: chip.Right - w.s(8), Bottom: chip.Bottom}, browserStatusChipText(w.status), w.fontHeight(9), 500, chromeFace, theme.secondary, dtLeft|dtEndEllipsis)

	w.paintCredentialBar(hdc, theme, width)
	if p := w.visiblePreset(); p != nil {
		w.paintPreset(hdc, p)
	}

	fillRect(hdc, rect{0, statusTop, width, height}, theme.bg)
	fillRect(hdc, rect{0, statusTop, width, statusTop + 1}, theme.border)

	privacy := "WebRTC 已禁用"
	if tab := w.activeTab(); tab != nil && tab.page != nil && tab.page.allowWebRTC {
		privacy = "WebRTC 已允许"
	}
	engine := "WebView2"
	if w.host.mullvadExecutable != "" {
		engine = "Mullvad Browser"
	}
	leftText := fmt.Sprintf("已拦截 %d 个外部请求 · %s · %s", w.host.BlockedCount(), privacy, engine)
	leftColor := theme.secondary
	if w.credentialNotice != "" {
		leftText = w.credentialNotice
		if w.credentialNoticeOK {
			leftColor = theme.success
		} else {
			leftColor = theme.danger
		}
	}
	rightText := "独立会话 · " + w.name
	rightWidth := w.s(220)
	if rightWidth > width/2 {
		rightWidth = width / 2
	}
	rightRect := rect{Left: width - rightWidth - w.s(10), Top: statusTop, Right: width - w.s(10), Bottom: height}
	leftRect := rect{Left: w.s(10), Top: statusTop, Right: rightRect.Left - w.s(8), Bottom: height}
	drawTextLine(hdc, leftRect, leftText, w.fontHeight(9), 400, chromeFace, leftColor, dtLeft|dtEndEllipsis)
	drawTextLine(hdc, rightRect, rightText, w.fontHeight(9), 400, chromeFace, theme.muted, dtRight|dtEndEllipsis)
	w.paintDragPreview(hdc, theme, layout)
}

func (w *TunnelWindow) paintTool(hdc uintptr, theme chromeTheme, tool chromeTool) {
	enabled := w.toolEnabled(tool.id)
	if enabled && (w.hoverTool == tool.id || w.pressedTool == tool.id) {
		fill := theme.hover
		if w.pressedTool == tool.id {
			fill = theme.pressed
		}
		if tool.id == toolNewTab {
			fillCircle(hdc, tool.rect, fill)
		} else {
			roundFill(hdc, tool.rect, w.s(6), fill, fill)
		}
	}
	color := theme.secondary
	if !enabled {
		color = theme.muted
	} else if w.hoverTool == tool.id {
		color = theme.text
	}
	drawTextLine(hdc, tool.rect, tool.icon, w.fontHeight(12), 400, chromeIcon, color, dtCenter)
}

func (w *TunnelWindow) paintDragPreview(hdc uintptr, theme chromeTheme, layout tabStripLayout) {
	if w == nil || w.window == nil || !w.dragActive || w.dragTab <= 0 || w.dragTab >= len(w.tabs) {
		return
	}
	tab := w.tabs[w.dragTab]
	if tab == nil {
		return
	}
	width, height := w.window.clientSize()
	left, right := layout.tabSpan(w.dragTab)
	cardWidth := right - left
	cardHeight := w.s(30)
	x := w.dragX - cardWidth/2
	y := w.dragY - cardHeight/2
	if x < w.s(4) {
		x = w.s(4)
	}
	if x+cardWidth > width-w.s(4) {
		x = width - w.s(4) - cardWidth
	}
	if y < w.s(4) {
		y = w.s(4)
	}
	if y+cardHeight > height-w.s(4) {
		y = height - w.s(4) - cardHeight
	}
	shadow := rect{Left: x + w.s(2), Top: y + w.s(3), Right: x + cardWidth + w.s(2), Bottom: y + cardHeight + w.s(3)}
	roundFill(hdc, shadow, w.s(tabCornerDiameter), theme.border, theme.border)
	r := rect{Left: x, Top: y, Right: x + cardWidth, Bottom: y + cardHeight}
	roundFill(hdc, r, w.s(tabCornerDiameter), theme.card, theme.accent)

	iconSize := w.s(14)
	iconTop := y + (cardHeight-iconSize)/2
	iconLeft := x + w.s(8)
	drewFavicon := false
	w.faviconMu.Lock()
	favicon := tab.favicon
	if favicon != 0 {
		procDrawIconEx.Call(hdc, uintptr(iconLeft), uintptr(iconTop), favicon, uintptr(iconSize), uintptr(iconSize), 0, 0, diNormal)
		drewFavicon = true
	}
	w.faviconMu.Unlock()
	textLeft := iconLeft
	if drewFavicon {
		textLeft = iconLeft + iconSize + w.s(6)
	} else {
		drawTextLine(hdc, rect{Left: iconLeft, Top: y, Right: iconLeft + iconSize, Bottom: y + cardHeight}, iconGlobe, w.fontHeight(8), 400, chromeIcon, theme.accent, dtCenter)
		textLeft = iconLeft + iconSize + w.s(4)
	}
	w.paintTabTitle(hdc, rect{Left: textLeft, Top: y, Right: x + cardWidth - w.s(8), Bottom: y + cardHeight}, tabDisplayTitle(tab), 600, theme.text, theme.card)
}

func (w *TunnelWindow) paintTab(hdc uintptr, theme chromeTheme, hit tabHit) {
	if hit.index < 0 || hit.index >= len(w.tabs) {
		return
	}
	tab := w.tabs[hit.index]
	active := hit.index == w.active || (tab.home && w.browserOperationsPaused())
	r := hit.rect
	r.Bottom -= w.s(5) // Center the favicon, title and close button along the same axis.
	background := theme.bg
	if active {
		background = theme.card
		fillJoinedTab(hdc, hit.rect, w.s(tabCornerDiameter/2), background, theme.bg)
	} else if w.hoverTab == hit.index {
		background = theme.tabHover
		hover := r
		hover.Left += w.s(4)
		hover.Right -= w.s(4)
		roundFill(hdc, hover, w.s(tabCornerDiameter), background, background)
	}
	if w.dragActive && w.hoverTab == hit.index && w.dragTab != hit.index {
		fillRect(hdc, rect{Left: r.Left + w.s(8), Top: r.Bottom - w.s(2), Right: r.Right - w.s(8), Bottom: r.Bottom}, theme.accent)
	}

	iconSize := w.s(16)
	iconTop := r.Top + (r.Bottom-r.Top-iconSize)/2
	iconLeft := r.Left + w.s(17)
	drewFavicon := false
	w.faviconMu.Lock()
	favicon := tab.favicon
	if favicon != 0 {
		procDrawIconEx.Call(hdc, uintptr(iconLeft), uintptr(iconTop), favicon, uintptr(iconSize), uintptr(iconSize), 0, 0, diNormal)
		drewFavicon = true
	}
	w.faviconMu.Unlock()
	if !drewFavicon {
		icon := iconGlobe
		if tab.home {
			icon = iconHome
		}
		iconColor := theme.muted
		if active {
			iconColor = theme.accent
		}
		drawTextLine(hdc, rect{Left: iconLeft - w.s(1), Top: r.Top, Right: iconLeft + iconSize + w.s(1), Bottom: r.Bottom}, icon, w.fontHeight(9), 400, chromeIcon, iconColor, dtCenter)
	}

	textRight := r.Right - w.s(15)
	if !tab.home {
		textRight = hit.closeRect.Left - w.s(3)
	}
	textColor := theme.secondary
	textWeight := int32(400)
	if active {
		textColor = theme.text
		textWeight = 500
	}
	w.paintTabTitle(hdc, rect{Left: r.Left + w.s(40), Top: r.Top, Right: textRight, Bottom: r.Bottom}, tabDisplayTitle(tab), textWeight, textColor, background)

	if hit.hasClose {
		if w.hoverClose == hit.index {
			fillCircle(hdc, hit.closeRect, theme.pressed)
		}
		color := theme.secondary
		if active || w.hoverClose == hit.index {
			color = theme.text
		}
		drawTextLine(hdc, hit.closeRect, "×", w.fontHeight(12), 700, "Segoe UI", color, dtCenter)
	}
}

func (w *TunnelWindow) paintTabTitle(hdc uintptr, r rect, title string, weight int32, color, background uint32) {
	// Keep the fade inside the fill, away from the outline and drag indicator.
	r.Top += w.s(3)
	r.Bottom -= w.s(3)
	drawChromeTextLine(hdc, r, title, w.fontHeight(10), weight, chromeFace, color, dtLeft, w.s(18), background)
}

func (w *TunnelWindow) tabHitAt(x, y int32) (tabHit, bool) {
	if w.browserOperationsPaused() || y < w.tabBarTop() || y >= w.tabBarBottom() {
		return tabHit{}, false
	}
	layout := w.tabLayout()
	if x < layout.left || x >= layout.right || len(layout.tabs) == 0 {
		return tabHit{}, false
	}
	scroll := layout.clampScroll(w.tabScroll)
	index := layout.tabIndex(x - layout.left + scroll)
	if index >= len(layout.tabs) {
		return tabHit{}, false
	}
	hit := w.tabHit(layout, scroll, index)
	// A maximized tab owns the space above its painted top, including above its close button.
	if y < hit.rect.Top && !windowIsZoomed(w.window.hwnd) {
		return tabHit{}, false
	}
	return hit, true
}

func (w *TunnelWindow) toolHitAt(x, y int32) (chromeTool, bool) {
	if y >= w.tabBarTop() && y < w.tabBarBottom() {
		button := w.tabLayout().newTab
		return button, pointInRect(button.rect, x, y)
	}
	if w.engineNavigationPage() != nil {
		return chromeTool{}, false
	}
	for _, tool := range w.navigationTools() {
		if pointInRect(tool.rect, x, y) {
			return tool, true
		}
	}
	return chromeTool{}, false
}

func (w *TunnelWindow) updateHover(x, y int32) {
	hoverTab, hoverClose, hoverTool, hoverScroll, hoverWindow, hoverCredential := -1, -1, 0, -1, 0, 0
	tooltipKey, tooltipText := "", ""
	var tooltipAnchor rect
	if button, ok := w.credentialButtonAt(x, y); ok {
		hoverCredential = button.id
	} else if button, ok := w.windowButtonAt(x, y); ok {
		hoverWindow = button.id
		tooltipKey = fmt.Sprintf("window-%d", button.id)
		tooltipText = windowButtonTooltip(button.id, windowIsZoomed(w.window.hwnd))
		tooltipAnchor = button.rect
	} else if side, ok := w.tabScrollButtonAt(x, y); ok {
		if w.canScrollTabs(side) {
			hoverScroll = side
		}
	} else if hit, ok := w.tabHitAt(x, y); ok {
		hoverTab = hit.index
		if hit.hasClose && pointInRect(hit.closeRect, x, y) {
			hoverClose = hit.index
		}
	} else if tool, ok := w.toolHitAt(x, y); ok && w.toolEnabled(tool.id) {
		hoverTool = tool.id
		tooltipKey = fmt.Sprintf("tool-%d", tool.id)
		tooltipText = w.tooltipTextForTool(tool.id)
		tooltipAnchor = tool.rect
	}
	w.updateTooltipHover(tooltipKey, tooltipText, tooltipAnchor)
	if hoverTab != w.hoverTab || hoverClose != w.hoverClose || hoverTool != w.hoverTool ||
		hoverScroll != w.hoverScroll || hoverWindow != w.hoverWindow || hoverCredential != w.hoverCredential {
		w.hoverTab, w.hoverClose, w.hoverTool, w.hoverScroll, w.hoverWindow, w.hoverCredential = hoverTab, hoverClose, hoverTool, hoverScroll, hoverWindow, hoverCredential
		invalidateWindow(w.window.hwnd)
	}
}

func (w *TunnelWindow) pointerClickable(x, y int32) bool {
	if _, ok := w.credentialButtonAt(x, y); ok {
		return true
	}
	if _, ok := w.windowButtonAt(x, y); ok {
		return true
	}
	if side, ok := w.tabScrollButtonAt(x, y); ok {
		return w.canScrollTabs(side)
	}
	if _, ok := w.tabHitAt(x, y); ok {
		return true
	}
	if tool, ok := w.toolHitAt(x, y); ok && w.toolEnabled(tool.id) {
		return true
	}
	return false
}

func (w *TunnelWindow) scrollTabs(delta int32) {
	// A wheel notch is 120 units. High-resolution wheels and trackpads can
	// deliver it in many packets; retain fractions smaller than one pixel.
	const wheelDelta = 120
	distance := w.tabWheelRemainder - w.s(56)*delta
	w.tabWheelRemainder = distance % wheelDelta
	if step := distance / wheelDelta; step != 0 {
		w.scrollTabStrip(step)
	}
}

func (w *TunnelWindow) scrollTabStrip(step int32) {
	next := w.tabLayout().clampScroll(w.tabScroll + step)
	if next == w.tabScroll {
		return
	}
	w.tabScroll = next
	w.hoverTab, w.hoverClose = -1, -1
	w.hoverScroll = -1
	invalidateWindow(w.window.hwnd)
}

func (w *TunnelWindow) ensureTabVisible(index int) {
	if w == nil || w.window == nil || index < 0 || index >= len(w.tabs) {
		return
	}
	layout := w.tabLayout()
	left, right := layout.tabSpan(index)
	viewWidth := layout.right - layout.left
	offset := min(max(w.tabScroll, right-viewWidth), left)
	w.tabScroll = layout.clampScroll(offset)
}

func absInt32(value int32) int32 {
	if value < 0 {
		return -value
	}
	return value
}

const (
	menuDuplicateTab = 1001 + iota
	menuCloseTab
	menuCloseOtherTabs
	menuCloseRightTabs
	menuCopyAddress
	menuReloadTab
)

const (
	mfGrayed    = 0x0001
	mfSeparator = 0x0800
)

func appendTabMenuItem(menu uintptr, flags uintptr, id uintptr, label string) {
	ptr, err := syscall.UTF16PtrFromString(label)
	if err != nil {
		return
	}
	procAppendMenuW.Call(menu, flags, id, uintptr(unsafe.Pointer(ptr)))
}

func (w *TunnelWindow) showTabMenu(index int, x, y int32) {
	if w == nil || w.window == nil || index <= 0 || index >= len(w.tabs) {
		return
	}
	menu, _, _ := procCreatePopupMenu.Call()
	if menu == 0 {
		return
	}
	defer procDestroyMenu.Call(menu)
	appendTabMenuItem(menu, 0, menuCopyAddress, "复制地址")
	appendTabMenuItem(menu, 0, menuReloadTab, "重新加载")
	appendTabMenuItem(menu, mfSeparator, 0, "")
	appendTabMenuItem(menu, 0, menuDuplicateTab, "复制标签页")
	appendTabMenuItem(menu, 0, menuCloseTab, "关闭标签")
	if index > 1 {
		appendTabMenuItem(menu, mfSeparator, 0, "")
		appendTabMenuItem(menu, 0, menuCloseOtherTabs, "关闭其他标签")
	}
	if index < len(w.tabs)-1 {
		if index <= 1 {
			appendTabMenuItem(menu, mfSeparator, 0, "")
		}
		appendTabMenuItem(menu, 0, menuCloseRightTabs, "关闭右侧标签")
	}
	screen := point{X: x, Y: y}
	procClientToScreen.Call(w.window.hwnd, uintptr(unsafe.Pointer(&screen)))
	procSetForegroundWindow.Call(w.window.hwnd)
	command, _, _ := procTrackPopupMenu.Call(
		menu,
		0x0100, // TPM_RETURNCMD
		uintptr(int64(screen.X)),
		uintptr(int64(screen.Y)),
		0,
		w.window.hwnd,
		0,
	)
	switch command {
	case menuCopyAddress:
		w.copyTabAddress(index)
	case menuReloadTab:
		if tab := w.tabs[index]; tab != nil && tab.page != nil {
			_ = tab.page.Reload()
		}
	case menuDuplicateTab:
		w.duplicateTab(index)
	case menuCloseTab:
		w.closeTab(index)
	case menuCloseOtherTabs:
		w.closeOtherTabs(index)
	case menuCloseRightTabs:
		w.closeTabsToRight(index)
	}
}

func (w *TunnelWindow) copyTabAddress(index int) {
	if index <= 0 || index >= len(w.tabs) {
		return
	}
	tab := w.tabs[index]
	if tab == nil || tab.page == nil {
		return
	}
	_ = copyTextToClipboard(w.window.hwnd, tab.page.Source())
}

// handleNCActivate tracks focus for the custom chrome and always allows the
// activation change. Returning FALSE for WM_NCACTIVATE(wParam=FALSE) vetoes
// deactivation, which leaves WebView2's owned popups (the save-password
// bubble, the Save As dialog) drawn but unable to take clicks. The result is
// returned directly instead of calling DefWindowProc so the classic caption
// is never painted over the custom chrome.
func (w *TunnelWindow) handleNCActivate(wparam uintptr) uintptr {
	focused := wparam != 0
	if focused != w.focused {
		w.focused = focused
		w.invalidate()
	}
	if !focused {
		w.pressedWindow = 0
		w.clearTooltipHover()
	}
	return 1
}

func (w *TunnelWindow) handleChromeMessage(message, wparam, lparam uintptr) bool {
	switch message {
	case wmAppShortcut:
		w.runShortcut(browserShortcut(wparam))
		return true
	case wmNCCalcSize:
		if lparam == 0 {
			return false
		}
		if wparam == 0 {
			target := (*rect)(unsafe.Pointer(lparam))
			if windowIsZoomed(w.window.hwnd) {
				if work, ok := monitorWorkArea(w.window.hwnd); ok {
					*target = work
					return true
				}
			}
			var windowRect rect
			procGetWindowRect.Call(w.window.hwnd, uintptr(unsafe.Pointer(&windowRect)))
			*target = windowRect
			return true
		}
		if windowIsZoomed(w.window.hwnd) {
			if work, ok := monitorWorkArea(w.window.hwnd); ok {
				params := (*nccalcSizeParams)(unsafe.Pointer(lparam))
				params.Rgrc[0] = work
			}
		}
		return true
	case wmEraseBkgnd:
		return true
	case wmPaint:
		w.paint()
		return true
	case wmPrint:
		w.paintChrome(wparam)
		return true
	case wmPrintClient:
		w.paintChrome(wparam)
		return true
	case wmNCMouseMove:
		if w.hoverWindow != 0 {
			w.hoverWindow = 0
			w.clearTooltipHover()
			invalidateWindow(w.window.hwnd)
		}
		return false
	case wmMouseMove:
		x, y := int32(int16(uint16(lparam&0xffff))), int32(int16(uint16((lparam>>16)&0xffff)))
		if w.dragTab > 0 && wparam&1 != 0 {
			w.dragX, w.dragY = x, y
			if !w.dragActive && absInt32(x-w.dragStartX) >= w.s(8) {
				w.dragActive = true
			}
			if w.dragActive {
				if hit, ok := w.tabHitAt(x, y); ok && hit.index > 0 && hit.index != w.dragTab {
					w.moveTab(w.dragTab, hit.index)
					w.dragTab = hit.index
					w.dragStartX = x
				}
				invalidateWindow(w.window.hwnd)
			}
		}
		w.updateHover(x, y)
		if !w.trackingMouse {
			trackMouseLeave(w.window.hwnd)
			w.trackingMouse = true
		}
		return true
	case wmMouseLeave:
		w.trackingMouse = false
		w.clearTooltipHover()
		if w.hoverTab != -1 || w.hoverClose != -1 || w.hoverTool != 0 || w.hoverScroll != -1 || w.hoverWindow != 0 || w.hoverCredential != 0 {
			w.hoverTab, w.hoverClose, w.hoverTool, w.hoverScroll, w.hoverWindow, w.hoverCredential = -1, -1, 0, -1, 0, 0
			invalidateWindow(w.window.hwnd)
		}
		return true
	case wmMButtonDown:
		x, y := int32(int16(uint16(lparam&0xffff))), int32(int16(uint16((lparam>>16)&0xffff)))
		if hit, ok := w.tabHitAt(x, y); ok {
			w.closeTab(hit.index)
			return true
		}
		return false
	case wmRButtonUp:
		x, y := int32(int16(uint16(lparam&0xffff))), int32(int16(uint16((lparam>>16)&0xffff)))
		if hit, ok := w.tabHitAt(x, y); ok && hit.index > 0 {
			w.showTabMenu(hit.index, x, y)
			return true
		}
		return false
	case wmLButtonDown:
		w.clearTooltipHover()
		x, y := int32(int16(uint16(lparam&0xffff))), int32(int16(uint16((lparam>>16)&0xffff)))
		if button, ok := w.credentialButtonAt(x, y); ok {
			w.pressedCredential = button.id
			procSetCapture.Call(w.window.hwnd)
			invalidateWindow(w.window.hwnd)
			return true
		}
		if button, ok := w.windowButtonAt(x, y); ok {
			w.pressedWindow = button.id
			procSetCapture.Call(w.window.hwnd)
			invalidateWindow(w.window.hwnd)
			return true
		}
		if side, ok := w.tabScrollButtonAt(x, y); ok {
			if w.canScrollTabs(side) {
				w.scrollTabPage(side)
			}
			return true
		}
		if hit, ok := w.tabHitAt(x, y); ok {
			if hit.hasClose && pointInRect(hit.closeRect, x, y) {
				w.closeTab(hit.index)
			} else {
				w.activateTab(hit.index)
				w.dragTab = hit.index
				w.dragStartX = x
				w.dragX, w.dragY = x, y
				w.dragActive = false
				procSetCapture.Call(w.window.hwnd)
			}
			return true
		}
		if tool, ok := w.toolHitAt(x, y); ok {
			if w.toolEnabled(tool.id) {
				w.pressedTool = tool.id
				procSetCapture.Call(w.window.hwnd)
				invalidateWindow(w.window.hwnd)
			}
			return true
		}
		if y >= w.contentTop() && y < w.contentViewTop() {
			return true
		}
		if y < w.contentTop() {
			return true
		}
		return false
	case wmLButtonUp:
		x, y := int32(int16(uint16(lparam&0xffff))), int32(int16(uint16((lparam>>16)&0xffff)))
		if w.dragTab >= 0 {
			w.dragTab = -1
			w.dragActive = false
			procReleaseCapture.Call()
			invalidateWindow(w.window.hwnd)
			return true
		}
		if w.pressedCredential != 0 {
			pressed := w.pressedCredential
			w.pressedCredential = 0
			procReleaseCapture.Call()
			if button, ok := w.credentialButtonAt(x, y); ok && button.id == pressed {
				w.performCredentialButton(pressed)
			}
			invalidateWindow(w.window.hwnd)
			return true
		}
		if w.pressedWindow != 0 {
			pressed := w.pressedWindow
			w.pressedWindow = 0
			procReleaseCapture.Call()
			if button, ok := w.windowButtonAt(x, y); ok && button.id == pressed {
				w.performWindowButton(pressed)
			}
			invalidateWindow(w.window.hwnd)
			return true
		}
		if w.pressedTool != 0 {
			pressed := w.pressedTool
			w.pressedTool = 0
			procReleaseCapture.Call()
			if tool, ok := w.toolHitAt(x, y); ok && tool.id == pressed && w.toolEnabled(pressed) {
				w.onCommand(pressed)
				w.updateHover(x, y)
			}
			invalidateWindow(w.window.hwnd)
			return true
		}
		return false
	case wmCaptureChanged:
		if w.dragTab >= 0 || w.pressedTool != 0 || w.pressedWindow != 0 || w.pressedCredential != 0 {
			w.dragTab = -1
			w.dragActive = false
			w.pressedTool = 0
			w.pressedWindow = 0
			w.pressedCredential = 0
			invalidateWindow(w.window.hwnd)
		}
		return true
	case wmMouseWheel, wmMouseHWheel:
		sx, sy := int32(int16(uint16(lparam))), int32(int16(uint16(lparam>>16)))
		x, y := screenToClient(w.window.hwnd, sx, sy)
		left, right := w.tabViewport()
		if y >= w.tabBarTop() && y < w.tabBarBottom() && x >= left && x < right {
			delta := int32(int16(uint16((wparam >> 16) & 0xffff)))
			if message == wmMouseHWheel {
				delta = -delta // Positive horizontal motion scrolls towards later tabs.
			}
			w.scrollTabs(delta)
			return true
		}
		return false
	case wmSetCursor:
		sx, sy := cursorPosition()
		x, y := screenToClient(w.window.hwnd, sx, sy)
		if w.pointerClickable(x, y) {
			setHandCursor()
			return true
		}
		return false
	case wmDpiChanged:
		if dpi := uint32(wparam & 0xffff); dpi != 0 {
			w.dpi = dpi
		}
		if lparam != 0 {
			suggested := *(*rect)(unsafe.Pointer(lparam))
			setWindowPos(w.window.hwnd, suggested.Left, suggested.Top, suggested.Right-suggested.Left, suggested.Bottom-suggested.Top)
		}
		w.layout()
		return true
	case wmExitSizeMove:
		w.pressedWindow = 0
		w.emitWindowPlacement()
		return false
	case wmTimer:
		if wparam == presetDelayTimer || wparam == presetFrameTimer {
			w.tickPreset(wparam)
			return true
		}
		if wparam == credentialNoticeTimer {
			procKillTimer.Call(w.window.hwnd, credentialNoticeTimer)
			w.clearCredentialNotice()
			return true
		}
		if wparam == tooltipHoverTimer {
			procKillTimer.Call(w.window.hwnd, tooltipHoverTimer)
			w.tooltipTimerOn = false
			if w.tooltipKey != "" && w.tooltipText != "" {
				w.showTooltipOverlay(w.tooltipText, w.tooltipAnchor)
			}
			return true
		}
		return false
	case wmMoveMessage:
		w.clearTooltipHover()
		return false
	case wmSettingChange, wmThemeChanged:
		if w.visiblePreset() != nil {
			w.syncPresetTimer()
		}
		if w.theme == "" || w.theme == "system" {
			w.dark = systemUsesDarkMode()
			setTitleBarDark(w.window.hwnd, w.dark)
			w.applyPageBackgrounds()
			w.invalidateOverlays()
			invalidateWindow(w.addressEdit)
			invalidateWindow(w.window.hwnd)
		}
		return true
	}
	return false
}
