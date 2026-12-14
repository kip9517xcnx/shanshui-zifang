//go:build windows

package browserhost

import (
	"context"
	"net/http"
	"net/http/httptest"
	"runtime"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	com "github.com/shanshuiapi/shanshui-zifang/internal/webview2/com"
)

func TestBrowserShortcuts(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	var secondPageRequests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if r.URL.Path == "/two" {
			secondPageRequests.Add(1)
		}
		_, _ = w.Write([]byte("shortcut test " + r.URL.Path))
	}))
	defer server.Close()
	host, err := startHost(context.Background(), webViewDataDir(t), testBrowserArgs, false)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	w, err := host.OpenTunnelWithOptions("shortcuts", "快捷键测试", "connected", PageOptions{LocalOrigins: []string{server.URL}})
	if err != nil {
		t.Fatal(err)
	}

	getKeyboardState := user32.NewProc("GetKeyboardState")
	setKeyboardState := user32.NewProc("SetKeyboardState")
	var oldKeys [256]byte
	if ok, _, err := getKeyboardState.Call(uintptr(unsafe.Pointer(&oldKeys))); ok == 0 {
		t.Fatal(err)
	}
	defer setKeyboardState.Call(uintptr(unsafe.Pointer(&oldKeys)))
	setModifiers := func(keys ...uintptr) {
		var state [256]byte
		for _, key := range keys {
			state[key] = 0x80
		}
		if ok, _, err := setKeyboardState.Call(uintptr(unsafe.Pointer(&state))); ok == 0 {
			t.Fatal(err)
		}
	}
	postKey := func(hwnd, message, key, flags uintptr) {
		if ok, _, err := procPostMessageW.Call(hwnd, message, key, flags|1); ok == 0 {
			t.Fatal(err)
		}
	}
	wait := func(description string, condition func() bool) {
		if err := pumpUntil(condition, 10*time.Second); err != nil {
			t.Fatalf("%s: %v", description, err)
		}
	}

	setModifiers()
	postKey(w.window.hwnd, wmSysKeyDown, 'D', keyAltContext)
	wait("Alt+D focuses the address bar", func() bool { return w.addressEditing })
	draft := server.URL + "/edited"
	w.setAddressEditText(draft)
	procSendMessageW.Call(w.addressEdit, editEmSetSel, 4, 4)
	setModifiers(vkControl)
	if w.handleNativeShortcut('C', 0) || w.handleNativeShortcut('V', 0) {
		t.Fatal("browser shortcuts intercepted native copy or paste")
	}
	postKey(w.addressEdit, wmKeyDown, 'L', 0)
	wait("Ctrl+L selects the entire draft", func() bool {
		const emGetSel = 0x00B0
		selection, _, _ := procSendMessageW.Call(w.addressEdit, emGetSel, 0, 0)
		return selection == uintptr(len(draft))<<16
	})
	if got := w.addressEditText(); got != draft {
		t.Fatalf("Ctrl+L replaced the draft: %q", got)
	}
	procSendMessageW.Call(w.addressEdit, wmKeyDown, editVkEscape, 0)
	if w.addressEditing {
		t.Fatal("Escape did not cancel address editing")
	}

	invoke := newTestAccelerator()
	setModifiers(vkControl)
	if invoke(w.activeTab().page, 'C', 0) || invoke(w.activeTab().page, 'V', 0) {
		t.Fatal("browser shortcuts intercepted page copy or paste")
	}
	if !invoke(w.activeTab().page, 'T', 0) || len(w.tabs) != 1 {
		t.Fatal("the WebView2 callback must handle Ctrl+T and defer tab creation")
	}
	wait("Ctrl+T creates one blank tab", func() bool { return len(w.tabs) == 2 && w.addressEditing })
	setModifiers(vkControl)
	postKey(w.addressEdit, wmKeyDown, 'T', keyWasDown)
	postKey(w.addressEdit, wmKeyDown, vkTab, 0)
	wait("Ctrl+Tab from address editor wraps to the start page", func() bool { return w.active == 0 && !w.addressEditing })
	if len(w.tabs) != 2 {
		t.Fatal("holding Ctrl+T created extra tabs")
	}
	setModifiers(vkControl, vkShift)
	if !invoke(w.activeTab().page, vkTab, 0) {
		t.Fatal("WebView2 did not handle Ctrl+Shift+Tab")
	}
	wait("Ctrl+Shift+Tab wraps to the last tab", func() bool { return w.active == 1 })

	w.navigateFromAddress(server.URL + "/one")
	p := w.activeTab().page
	if p == nil {
		t.Fatal("blank tab did not open the typed address")
	}
	waitPageText(t, p, "shortcut test /one")
	if err := p.Navigate(server.URL + "/two"); err != nil {
		t.Fatal(err)
	}
	waitPageText(t, p, "shortcut test /two")
	var saved []string
	host.onAddSite = func(browserID, address, title string) {
		if browserID != w.id || title == "" {
			t.Errorf("unexpected site draft: browser=%q title=%q", browserID, title)
		}
		saved = append(saved, address)
	}
	setModifiers(vkControl)
	postKey(w.window.hwnd, wmKeyDown, 'L', 0)
	wait("editing the active page address", func() bool { return w.addressEditing })
	w.setAddressEditText(draft)
	postKey(w.addressEdit, wmKeyDown, 'D', 0)
	postKey(w.addressEdit, wmKeyDown, 'D', keyWasDown)
	wait("Ctrl+D from the address bar requests the active document", func() bool { return len(saved) > 0 })
	procSendMessageW.Call(w.addressEdit, wmKeyDown, editVkEscape, 0)
	if !invoke(p, 'D', 0) {
		t.Fatal("WebView2 did not handle Ctrl+D")
	}
	for pumpOnce() {
	}
	if len(saved) != 2 || saved[0] != server.URL+"/two" || saved[1] != saved[0] {
		t.Fatalf("unexpected Ctrl+D requests: %q", saved)
	}
	wait("back history is available", func() bool { return w.activeTab().state.CanGoBack })
	setModifiers()
	if !invoke(p, vkLeft, keyAltContext) {
		t.Fatal("WebView2 did not handle Alt+Left")
	}
	waitPageText(t, p, "shortcut test /one")
	wait("forward history is available", func() bool { return w.activeTab().state.CanGoForward })
	postKey(w.window.hwnd, wmSysKeyDown, vkRight, keyAltContext)
	waitPageText(t, p, "shortcut test /two")
	before := secondPageRequests.Load()
	w.activeTab().state.Loading = true
	if !invoke(p, vkF5, 0) {
		t.Fatal("WebView2 did not handle F5")
	}
	wait("F5 reloads even during loading", func() bool { return secondPageRequests.Load() > before })
	before = secondPageRequests.Load()
	setModifiers(vkControl)
	postKey(w.window.hwnd, wmKeyDown, 'R', 0)
	wait("Ctrl+R reloads", func() bool { return secondPageRequests.Load() > before })

	setModifiers(vkControl)
	if !invoke(p, 'W', keyWasDown) {
		t.Fatal("WebView2 did not consume a repeated Ctrl+W")
	}
	for pumpOnce() {
	}
	if len(w.tabs) != 2 || !invoke(p, 'W', 0) {
		t.Fatal("Ctrl+W repeated or the initial key was not handled")
	}
	wait("Ctrl+W closes the tab and returns to the start page", func() bool { return len(w.tabs) == 1 && w.active == 0 })
	if p.shortcutHandler != nil {
		t.Fatal("the closed page is still registered for shortcuts")
	}
	// The browser stays open when Ctrl+W is pressed on the start page.
	setModifiers(vkControl)
	home := w.activeTab()
	if !invoke(home.page, 'W', 0) {
		t.Fatal("WebView2 did not handle Ctrl+W on the start page")
	}
	for pumpOnce() {
	}
	if len(w.tabs) != 1 || w.activeTab() != home || w.closed {
		t.Fatal("Ctrl+W closed the start page or browser window")
	}
}

func TestAddSiteShortcutUsesCommittedMullvadDocument(t *testing.T) {
	const committed = "https://example.test/final?q=1#section"
	var count int
	host := &Host{onAddSite: func(id, address, title string) {
		count++
		if id != "browser-id" || address != committed || title != "Page title" {
			t.Errorf("unexpected draft: %q %q %q", id, address, title)
		}
	}}
	page := &Page{useMullvad: true, remote: &mullvadPage{
		documentURL: committed, state: PageState{URL: "https://example.test/pending"},
	}}
	tab := &browserTab{page: page, title: "Page title"}
	w := &TunnelWindow{id: "browser-id", host: host, tabs: []*browserTab{tab}, addressEditing: true}
	w.runShortcut(shortcutAddSite)
	tab.home = true
	w.runShortcut(shortcutAddSite)
	tab.home = false
	page.internalPage = true
	w.runShortcut(shortcutAddSite)
	page.internalPage = false
	w.sessionPromptVisible = true
	w.runShortcut(shortcutAddSite)
	w.sessionPromptVisible = false
	page.remote.documentURL = "about:blank"
	w.runShortcut(shortcutAddSite)
	if count != 1 {
		t.Fatalf("got %d requests, want one real document", count)
	}
	for _, b := range mullvadShortcutBindings() {
		if b.Key == 'D' && b.Mods == uint8(shortcutCtrl) && b.Command == uint8(shortcutAddSite) && b.SinglePress {
			return
		}
	}
	t.Fatal("missing single-press Ctrl+D binding for Mullvad")
}

// Simulate the event arguments at the registered COM callback. The window,
// WebView2 controller and queued command are real, with no desktop keystrokes.
func newTestAccelerator() func(*Page, uintptr, uintptr) bool {
	var key, flags uint32
	var handled bool
	args := &com.ICoreWebView2AcceleratorKeyPressedEventArgs{
		Vtbl: &com.ICoreWebView2AcceleratorKeyPressedEventArgsVtbl{
			GetKeyEventKind: com.NewComProc(func(_, out uintptr) uintptr {
				kind := uint32(com.COREWEBVIEW2_KEY_EVENT_KIND_KEY_DOWN)
				if flags&keyAltContext != 0 {
					kind = com.COREWEBVIEW2_KEY_EVENT_KIND_SYSTEM_KEY_DOWN
				}
				*(*uint32)(unsafe.Pointer(out)) = kind
				return 0
			}),
			GetVirtualKey: com.NewComProc(func(_, out uintptr) uintptr {
				*(*uint32)(unsafe.Pointer(out)) = key
				return 0
			}),
			GetKeyEventLParam: com.NewComProc(func(_, out uintptr) uintptr {
				*(*uint32)(unsafe.Pointer(out)) = flags
				return 0
			}),
			PutHandled: com.NewComProc(func(_, value uintptr) uintptr {
				handled = value != 0
				return 0
			}),
		},
	}
	return func(page *Page, vkey, lparam uintptr) bool {
		if page.shortcutHandler == nil {
			return false
		}
		key, flags, handled = uint32(vkey), uint32(lparam), false
		page.shortcutHandler.Vtbl.Invoke.Call(uintptr(unsafe.Pointer(page.shortcutHandler)), uintptr(unsafe.Pointer(page.controller)), uintptr(unsafe.Pointer(args)))
		return handled
	}
}
