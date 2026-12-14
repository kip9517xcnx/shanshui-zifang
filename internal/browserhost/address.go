//go:build windows

package browserhost

import (
	"net"
	"net/url"
	"strings"
	"sync"
	"unsafe"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserpolicy"
	"golang.org/x/sys/windows"
)

const (
	editWmCtlColorEdit = 0x0133
	editWmChar         = 0x0102
	editWmSetFocus     = 0x0007
	editWmKillFocus    = 0x0008
	editVkReturn       = 0x0D
	editVkEscape       = 0x1B
	editWsChild        = 0x40000000
	editEsAutoHScroll  = 0x0080
	editEmGetSel       = 0x00B0
	editEmSetSel       = 0x00B1
	editEmSetMargins   = 0x00D3
	editEmSetCueBanner = 0x1501
	editEcLeftMargin   = 0x0001
	editEcRightMargin  = 0x0002
	editGwlWndProc     = ^uintptr(3) // GWLP_WNDPROC (-4)
	editSwHide         = 0
	editWmSetFont      = 0x0030

	// addressPolicyOrigin seeds a new tab opened from the start page. It never
	// resolves, so a typed target still goes through the whitelist/prompt rules
	// instead of becoming an allowed initial origin.
	addressPolicyOrigin = "http://home.shanshui.invalid/"
)

var (
	procSetWindowLongPtrW    = user32.NewProc("SetWindowLongPtrW")
	procCallWindowProcW      = user32.NewProc("CallWindowProcW")
	procSetFocus             = user32.NewProc("SetFocus")
	procGetFocus             = user32.NewProc("GetFocus")
	procGetWindowTextW       = user32.NewProc("GetWindowTextW")
	procGetWindowTextLengthW = user32.NewProc("GetWindowTextLengthW")
	procSetWindowTextW       = user32.NewProc("SetWindowTextW")
)

var addressEditWindows = struct {
	sync.Mutex
	items map[uintptr]*TunnelWindow
}{items: map[uintptr]*TunnelWindow{}}

var addressEditWindowProc = windows.NewCallback(addressEditProc)

func lookupAddressEdit(hwnd uintptr) *TunnelWindow {
	addressEditWindows.Lock()
	defer addressEditWindows.Unlock()
	return addressEditWindows.items[hwnd]
}

func addressEditProc(hwnd, message, wparam, lparam uintptr) uintptr {
	window := lookupAddressEdit(hwnd)
	if window != nil {
		switch message {
		case wmKeyDown:
			switch wparam {
			case editVkReturn:
				window.commitAddressEdit()
				return 0
			case editVkEscape:
				window.cancelAddressEdit()
				return 0
			}
			if window.addressError {
				window.addressError = false
				invalidateWindow(hwnd)
			}
		case editWmChar:
			if wparam == editVkReturn || wparam == 0x0A || wparam == editVkEscape {
				return 0
			}
			if window.addressError {
				window.addressError = false
				invalidateWindow(hwnd)
			}
		case editWmSetFocus:
			window.startAddressEdit()
		case editWmKillFocus:
			window.endAddressEdit()
		}
		if window.addressOldProc != 0 {
			result, _, _ := procCallWindowProcW.Call(window.addressOldProc, hwnd, message, wparam, lparam)
			return result
		}
	}
	result, _, _ := procDefWindowProcW.Call(hwnd, message, wparam, lparam)
	return result
}

func (w *TunnelWindow) ensureAddressEdit() {
	if w == nil || w.window == nil || w.window.hwnd == 0 || w.addressEdit != 0 {
		return
	}
	className := windows.StringToUTF16Ptr("EDIT")
	hInstance, _, _ := procGetModuleHandleW.Call(0)
	hwnd, _, _ := procCreateWindowExW.Call(
		0,
		uintptr(unsafe.Pointer(className)),
		0,
		uintptr(editWsChild|editEsAutoHScroll),
		0, 0, 0, 0,
		w.window.hwnd,
		0,
		hInstance,
		0,
	)
	if hwnd == 0 {
		return
	}
	oldProc, _, _ := procSetWindowLongPtrW.Call(hwnd, editGwlWndProc, addressEditWindowProc)
	if oldProc == 0 {
		procDestroyWindow.Call(hwnd)
		return
	}
	addressEditWindows.Lock()
	addressEditWindows.items[hwnd] = w
	addressEditWindows.Unlock()
	w.addressEdit = hwnd
	w.addressOldProc = oldProc
	cue := windows.StringToUTF16Ptr("输入网址")
	procSendMessageW.Call(hwnd, editEmSetCueBanner, 0, uintptr(unsafe.Pointer(cue)))
}

func (w *TunnelWindow) applyAddressFont() {
	if w.addressFont != 0 && w.addressFontDPI == w.dpi {
		return
	}
	if w.addressFont != 0 {
		procDeleteObject.Call(w.addressFont)
	}
	w.addressFont = makeFont(w.fontHeight(10), 400, chromeFace)
	w.addressFontDPI = w.dpi
	if w.addressFont != 0 {
		procSendMessageW.Call(w.addressEdit, editWmSetFont, w.addressFont, 1)
	}
	margin := uint32(w.s(8))
	procSendMessageW.Call(w.addressEdit, editEmSetMargins, editEcLeftMargin|editEcRightMargin, uintptr(margin|margin<<16))
}

func (w *TunnelWindow) positionAddressEdit() {
	previous := w.engineAddressBar
	p := w.engineNavigationPage()
	w.engineAddressBar = p != nil
	if w.addressEdit == 0 {
		return
	}
	// A site can finish opening while the user is already typing in its
	// temporary host field. Preserve the text and UTF-16 selection in Gecko.
	if !previous && p != nil && w.addressEditing {
		var start, end uint32
		procSendMessageW.Call(w.addressEdit, editEmGetSel, uintptr(unsafe.Pointer(&start)), uintptr(unsafe.Pointer(&end)))
		text := w.addressEditText()
		w.addressEditing, w.addressError = false, false
		procShowWindow.Call(w.addressEdit, editSwHide)
		p.remote.session.Focus()
		_ = p.remoteCall("chrome.focusAddress", map[string]any{"context": p.remote.context, "draft": text, "start": start, "end": end}, nil)
		return
	}
	r, ok := w.addressBarRect()
	if !ok {
		w.cancelAddressEdit()
		procShowWindow.Call(w.addressEdit, editSwHide)
		return
	}
	w.applyAddressFont()
	inset := w.s(2)
	procSetWindowPos.Call(
		w.addressEdit, 0,
		uintptr(r.Left+inset), uintptr(r.Top+inset),
		uintptr(r.Right-r.Left-2*inset), uintptr(r.Bottom-r.Top-2*inset),
		swpNoActivate|swpNoZOrder|swpShowWindow,
	)
}

func (w *TunnelWindow) beginAddressEdit() {
	if p := w.engineNavigationPage(); p != nil {
		if w.host.visible {
			p.remote.session.Focus()
		}
		_ = p.remoteCall("chrome.focusAddress", map[string]string{"context": p.remote.context}, nil)
		return
	}
	if w.closed || !windowIsVisible(w.addressEdit) {
		return
	}
	w.focusAddressEdit()
	procSendMessageW.Call(w.addressEdit, editEmSetSel, 0, ^uintptr(0))
}

func (w *TunnelWindow) startAddressEdit() {
	w.addressEditing = true
	if tab := w.activeTab(); tab != nil && tab.draft != nil {
		w.setAddressEditText(*tab.draft)
	}
	w.addressOnFocus = w.addressEditText()
	w.invalidate()
}

func (w *TunnelWindow) focusAddressEdit() {
	procSetFocus.Call(w.addressEdit)
	// Switching between two blank tabs may keep focus on the same native EDIT.
	if focus, _, _ := procGetFocus.Call(); !w.addressEditing && focus == w.addressEdit {
		w.startAddressEdit()
	}
}

type addressNavigation struct {
	tab    *browserTab
	target string
}

func (w *TunnelWindow) commitAddressEdit() {
	if w == nil || !w.addressEditing {
		return
	}
	target, ok := normalizeAddressInput(w.addressEditText())
	if !ok {
		w.addressError = true
		invalidateWindow(w.addressEdit)
		return
	}
	w.discardAddressEdit()
	w.setAddressEditText(target)
	if w.host.mullvadExecutable != "" {
		// The edit control returns immediately. The host drives Gecko after input dispatch.
		if tab := w.activeTab(); tab != nil {
			w.pendingAddresses = append(w.pendingAddresses, addressNavigation{tab: tab, target: target})
		}
		return
	}
	w.restorePageFocus()
	w.navigateFromAddress(target)
	w.syncAddressEdit()
}

func (h *Host) processPendingAddresses() {
	for _, window := range h.tunnelWindows {
		pending := window.pendingAddresses
		window.pendingAddresses = nil
		for _, request := range pending {
			if window.closed || request.tab.closed || window.browserOperationsPaused() {
				continue
			}
			window.navigateTabFromAddress(request.tab, request.target)
			if window.activeTab() == request.tab && !window.addressEditing {
				window.syncAddressEdit()
				window.restorePageFocus()
			}
		}
	}
}

func (w *TunnelWindow) cancelAddressEdit() {
	if !w.addressEditing {
		return
	}
	w.discardAddressEdit()
	w.restorePageFocus()
}

func (w *TunnelWindow) endAddressEdit() {
	if !w.addressEditing {
		return
	}
	if tab := w.activeTab(); tab != nil {
		text := w.addressEditText()
		if text != w.addressOnFocus {
			if text == tab.url {
				tab.draft = nil
			} else {
				tab.draft = &text
			}
		}
	}
	w.finishAddressEdit()
}

func (w *TunnelWindow) discardAddressEdit() {
	if tab := w.activeTab(); tab != nil {
		tab.draft = nil
	}
	w.finishAddressEdit()
}

func (w *TunnelWindow) finishAddressEdit() {
	w.addressEditing = false
	w.addressError = false
	w.syncAddressEdit()
	invalidateWindow(w.addressEdit)
	w.invalidate()
}

func (w *TunnelWindow) syncAddressEdit() {
	if w.engineAddressBar != (w.engineNavigationPage() != nil) {
		w.positionAddressEdit()
	}
	if w.engineAddressBar {
		return
	}
	if w.addressEditing || w.addressEdit == 0 {
		return
	}
	if text := w.addressText(); text != w.addressEditText() {
		w.setAddressEditText(text)
	}
}

func (w *TunnelWindow) destroyAddressEdit() {
	if w == nil {
		return
	}
	if w.addressEdit != 0 {
		addressEditWindows.Lock()
		delete(addressEditWindows.items, w.addressEdit)
		addressEditWindows.Unlock()
		w.addressEditing = false
		procDestroyWindow.Call(w.addressEdit)
		w.addressEdit = 0
	}
	if w.addressFont != 0 {
		procDeleteObject.Call(w.addressFont)
		w.addressFont = 0
	}
	if w.addressBrush != 0 {
		procDeleteObject.Call(w.addressBrush)
		w.addressBrush = 0
	}
	w.addressOldProc = 0
	w.addressEditing = false
}

func (w *TunnelWindow) addressEditText() string {
	if w.addressEdit == 0 {
		return ""
	}
	length, _, _ := procGetWindowTextLengthW.Call(w.addressEdit)
	if length == 0 {
		return ""
	}
	buffer := make([]uint16, int(length)+1)
	procGetWindowTextW.Call(w.addressEdit, uintptr(unsafe.Pointer(&buffer[0])), uintptr(len(buffer)))
	return windows.UTF16ToString(buffer)
}

func (w *TunnelWindow) setAddressEditText(text string) {
	if w.addressEdit == 0 {
		return
	}
	ptr, err := windows.UTF16PtrFromString(text)
	if err != nil {
		return
	}
	procSetWindowTextW.Call(w.addressEdit, uintptr(unsafe.Pointer(ptr)))
}

// addressEditBrush paints the native edit control in the chrome theme and
// turns the text red while the typed address is invalid.
func (w *TunnelWindow) addressEditBrush(hdc uintptr) uintptr {
	if w == nil {
		return 0
	}
	theme := w.chromeTheme()
	text := theme.text
	if w.addressError {
		text = theme.danger
	}
	background := theme.field
	procSetTextColor.Call(hdc, uintptr(text))
	procSetBkColor.Call(hdc, uintptr(background))
	if w.addressBrush == 0 || w.addressBrushColor != background {
		if w.addressBrush != 0 {
			procDeleteObject.Call(w.addressBrush)
		}
		w.addressBrush, _, _ = procCreateSolidBrush.Call(uintptr(background))
		w.addressBrushColor = background
	}
	return w.addressBrush
}

func (w *TunnelWindow) addressText() string {
	tab := w.activeTab()
	if tab == nil {
		return ""
	}
	if tab.draft != nil && (tab.blank || w.addressEditing) {
		return *tab.draft
	}
	if tab.openingAddress != "" {
		return tab.openingAddress
	}
	if tab.page != nil && tab.page.failure != nil {
		return tab.page.failure.url
	}
	if tab.home {
		return ""
	}
	if strings.HasPrefix(tab.url, "http://") || strings.HasPrefix(tab.url, "https://") {
		return tab.url
	}
	return ""
}

func (w *TunnelWindow) navigateFromAddress(target string) {
	if w.browserOperationsPaused() {
		return
	}
	tab := w.activeTab()
	if tab != nil {
		w.navigateTabFromAddress(tab, target)
	}
}

func (w *TunnelWindow) navigateTabFromAddress(tab *browserTab, target string) {
	if tab.home {
		opts := w.tabPageOptions(tab)
		// Seed the new tab with the home page origin and navigate to the typed
		// URL afterwards, so the typed host still goes through the normal
		// whitelist/prompt rules instead of becoming an allowed initial origin.
		opts.PolicyURL = addressPolicyOrigin
		if _, err := w.createTab(addressTabName(target), target, opts); err != nil {
			w.host.recordBlocked(target, "打开地址失败")
		}
		return
	}
	newPage := tab.page == nil
	if newPage {
		if tab.state.Loading {
			return
		}
		tab.state.Loading = true
		tab.openingAddress = target
		w.updateWindowTitle()
		w.updateControls()
		defer func() {
			tab.openingAddress = ""
			if !w.closed && w.activeTab() == tab {
				w.updateWindowTitle()
				w.updateControls()
			}
		}()
		err := w.openTabPage(tab, PageOptions{
			SiteName: "__blank__", PolicyURL: addressPolicyOrigin, KeepLogin: true,
			AllowHosts: w.allowHosts, AllowExternal: w.allowExternal,
			DisableDomainWhitelist: w.disableDomainWhitelist, LocalOrigins: w.localOrigins,
		})
		tab.state.Loading = false
		if err != nil {
			w.host.recordBlocked(target, "打开地址失败")
			return
		}
		tab.page.onClosed = nil
	}
	if err := tab.page.Navigate(target); err != nil {
		if !tab.closed {
			w.host.recordBlocked(target, "打开地址失败")
			if tab.page.useMullvad {
				tab.page.showLoadFailure(target, true, engineUnavailable, err)
			}
		}
		return
	}
	if newPage && w.activeTab() == tab && !tab.page.useMullvad {
		_ = tab.page.SetVisible(true)
		tab.page.focusContent()
	}
}

func (w *TunnelWindow) restorePageFocus() {
	if tab := w.activeTab(); tab != nil && tab.page != nil {
		tab.page.focusContent()
	}
	if focus, _, _ := procGetFocus.Call(); focus != 0 && focus == w.addressEdit {
		procSetFocus.Call(w.window.hwnd)
	}
}

func (w *TunnelWindow) updateWindowTitle() {
	if w == nil || w.window == nil || w.window.hwnd == 0 {
		return
	}
	ptr, err := windows.UTF16PtrFromString(w.chromeTitle())
	if err != nil {
		return
	}
	procSetWindowTextW.Call(w.window.hwnd, uintptr(unsafe.Pointer(ptr)))
}

func addressTabName(target string) string {
	u, err := url.Parse(target)
	if err == nil && u.Host != "" {
		return u.Host
	}
	return "新标签"
}

// normalizeAddressInput turns typed text into an http(s) URL. It deliberately
// accepts no search-engine syntax: only addresses, so the whitelist rules stay
// the only way a destination is chosen.
func normalizeAddressInput(raw string) (string, bool) {
	text := strings.TrimSpace(raw)
	if text == "" || strings.ContainsAny(text, " \t\r\n") {
		return "", false
	}
	lower := strings.ToLower(text)
	for _, scheme := range []string{"javascript:", "data:", "file:", "vbscript:", "about:"} {
		if strings.HasPrefix(lower, scheme) {
			return "", false
		}
	}
	if !strings.Contains(text, "://") {
		host := text
		if i := strings.IndexAny(host, "/?#"); i >= 0 {
			host = host[:i]
		}
		scheme := "https"
		if isLocalAddressHost(host) {
			scheme = "http"
		}
		text = scheme + "://" + text
	}
	u, err := url.Parse(text)
	if err != nil || u.Host == "" || u.Hostname() == "" {
		return "", false
	}
	scheme := strings.ToLower(u.Scheme)
	if scheme != "http" && scheme != "https" {
		return "", false
	}
	return u.String(), true
}

func isLocalAddressHost(host string) bool {
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	host = strings.Trim(host, "[]")
	return browserpolicy.IsLocalTarget(host)
}
