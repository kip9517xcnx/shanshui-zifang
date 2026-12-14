//go:build windows

package browserhost

import (
	"log"
	"net/url"
	"strings"

	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
	com "github.com/shanshuiapi/shanshui-zifang/internal/webview2/com"
	"golang.org/x/sys/windows"
)

const (
	wmKeyDown    = 0x0100
	wmSysKeyDown = 0x0104

	vkTab     = 0x09
	vkShift   = 0x10
	vkControl = 0x11
	vkMenu    = 0x12
	vkLeft    = 0x25
	vkRight   = 0x27
	vkF5      = 0x74

	keyAltContext = 1 << 29
	keyWasDown    = 1 << 30
)

type shortcutModifiers uint8

const (
	shortcutCtrl shortcutModifiers = 1 << iota
	shortcutShift
	shortcutAlt
)

type browserShortcut uint8

const (
	shortcutNone browserShortcut = iota
	shortcutAddress
	shortcutNewTab
	shortcutCloseTab
	shortcutNextTab
	shortcutPreviousTab
	shortcutReload
	shortcutBack
	shortcutForward
	shortcutAddSite
)

type shortcutStroke struct {
	key  uintptr
	mods shortcutModifiers
}

var browserShortcuts = map[shortcutStroke]browserShortcut{
	{'L', shortcutCtrl}:                   shortcutAddress,
	{'D', shortcutAlt}:                    shortcutAddress,
	{'D', shortcutCtrl}:                   shortcutAddSite,
	{'T', shortcutCtrl}:                   shortcutNewTab,
	{'W', shortcutCtrl}:                   shortcutCloseTab,
	{vkTab, shortcutCtrl}:                 shortcutNextTab,
	{vkTab, shortcutCtrl | shortcutShift}: shortcutPreviousTab,
	{vkF5, 0}:                             shortcutReload,
	{'R', shortcutCtrl}:                   shortcutReload,
	{vkLeft, shortcutAlt}:                 shortcutBack,
	{vkRight, shortcutAlt}:                shortcutForward,
}

func mullvadShortcutBindings() []mullvad.Shortcut {
	bindings := make([]mullvad.Shortcut, 0, len(browserShortcuts)+1)
	for stroke, command := range browserShortcuts {
		bindings = append(bindings, mullvad.Shortcut{
			Key: uint32(stroke.key), Mods: uint8(stroke.mods), Command: uint8(command),
			SinglePress: command.singlePress(),
		})
	}
	// Gecko's native new-window shortcut opens a host tab as well.
	return append(bindings, mullvad.Shortcut{Key: 'N', Mods: uint8(shortcutCtrl), Command: uint8(shortcutNewTab), SinglePress: true})
}

func (command browserShortcut) singlePress() bool {
	return command == shortcutNewTab || command == shortcutCloseTab || command == shortcutAddSite
}

var procGetKeyState = user32.NewProc("GetKeyState")

func shortcutForKeyEvent(key, flags uintptr) browserShortcut {
	var mods shortcutModifiers
	if state, _, _ := procGetKeyState.Call(vkControl); int16(state) < 0 {
		mods |= shortcutCtrl
	}
	if state, _, _ := procGetKeyState.Call(vkShift); int16(state) < 0 {
		mods |= shortcutShift
	}
	if state, _, _ := procGetKeyState.Call(vkMenu); int16(state) < 0 || flags&keyAltContext != 0 {
		mods |= shortcutAlt
	}
	return browserShortcuts[shortcutStroke{key, mods}]
}

// Handle native shortcuts before TranslateMessage produces WM_CHAR for the edit control.
func dispatchNativeShortcut(m msg) bool {
	if m.Message != wmKeyDown && m.Message != wmSysKeyDown {
		return false
	}
	hwnd := uintptr(m.Hwnd)
	if window := lookupNativeWindow(hwnd); window != nil && window.onKeyDown != nil {
		return window.onKeyDown(m.WParam, m.LParam)
	}
	if w := lookupAddressEdit(hwnd); w != nil {
		return w.handleNativeShortcut(m.WParam, m.LParam)
	}
	return false
}

func (w *TunnelWindow) handleNativeShortcut(key, flags uintptr) bool {
	command := shortcutForKeyEvent(key, flags)
	if command == shortcutNone {
		return false
	}
	w.postShortcut(command, flags)
	return true
}

func (w *TunnelWindow) postShortcut(command browserShortcut, flags uintptr) {
	if flags&keyWasDown != 0 && command.singlePress() {
		return
	}
	if w.window.hwnd != 0 {
		procPostMessageW.Call(w.window.hwnd, wmAppShortcut, uintptr(command), 0)
	}
}

func (w *TunnelWindow) runShortcut(command browserShortcut) {
	if w.closed || w.browserOperationsPaused() {
		return
	}
	switch command {
	case shortcutAddress:
		w.beginAddressEdit()
	case shortcutAddSite:
		w.requestAddSite()
	case shortcutNewTab:
		w.onCommand(toolNewTab)
	case shortcutCloseTab:
		w.CloseActiveTab()
	case shortcutNextTab, shortcutPreviousTab:
		if count := len(w.tabs); count > 1 {
			step := 1
			if command == shortcutPreviousTab {
				step = -1
			}
			w.activateTab((w.active + step + count) % count)
		}
	case shortcutReload:
		w.NavReload()
	case shortcutBack:
		if w.toolEnabled(toolBack) {
			w.onCommand(toolBack)
		}
	case shortcutForward:
		if w.toolEnabled(toolForward) {
			w.onCommand(toolForward)
		}
	}
}

func (w *TunnelWindow) requestAddSite() {
	tab := w.activeTab()
	if tab == nil || tab.home || tab.page == nil || w.host.onAddSite == nil {
		return
	}
	p := tab.page
	if p.closed.Load() || p.internalPage || p.pendingURL != "" || p.failure != nil || p.isOpeningPreset() {
		return
	}
	// A navigation in progress or an edited address can refer to a different
	// page. Use the document committed by the engine, including redirects.
	var address string
	if p.remote != nil {
		address = p.remote.documentURL
	} else if !p.useMullvad && p.webview != nil {
		address, _ = p.webview.GetSource()
	}
	parsed, err := url.Parse(address)
	if err != nil || !isNavigableTabURL(address) || parsed.Hostname() == "" {
		return
	}
	title := strings.TrimSpace(tab.title)
	if title == "" {
		title = parsed.Host
	}
	w.host.onAddSite(w.id, address, title)
}

type tabShortcutHandler struct {
	window *TunnelWindow
	page   *Page
}

func (h *tabShortcutHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}

func (h *tabShortcutHandler) AddRef() uintptr  { return 1 }
func (h *tabShortcutHandler) Release() uintptr { return 1 }

func (h *tabShortcutHandler) AcceleratorKeyPressed(_ *com.ICoreWebView2Controller, args *com.ICoreWebView2AcceleratorKeyPressedEventArgs) uintptr {
	kind, err := args.GetKeyEventKind()
	if err != nil || (kind != com.COREWEBVIEW2_KEY_EVENT_KIND_KEY_DOWN && kind != com.COREWEBVIEW2_KEY_EVENT_KIND_SYSTEM_KEY_DOWN) {
		return 0
	}
	tab := h.window.activeTab()
	if h.window.closed || tab == nil || tab.page != h.page {
		return 0
	}
	key, err := args.GetVirtualKey()
	if err != nil {
		return 0
	}
	flags, err := args.GetKeyEventLParam()
	if err != nil {
		return 0
	}
	command := shortcutForKeyEvent(uintptr(key), uintptr(flags))
	if command != shortcutNone && args.PutHandled(true) == nil {
		// Tab and focus changes run after WebView2's synchronous input callback.
		h.window.postShortcut(command, uintptr(flags))
	}
	return 0
}

func (w *TunnelWindow) bindTabShortcuts(page *Page) {
	handler := com.NewICoreWebView2AcceleratorKeyPressedEventHandler(&tabShortcutHandler{window: w, page: page})
	token, err := page.controller.AddAcceleratorKeyPressed(handler)
	if err != nil {
		log.Printf("browserhost: register tab shortcuts: %v", err)
		return
	}
	page.shortcutHandler = handler
	page.shortcutToken = token
}
