//go:build windows

package browserhost

import (
	"runtime"
	"testing"
)

func TestNormalizeAddressInput(t *testing.T) {
	valid := map[string]string{
		"example.com":               "https://example.com",
		"example.com/path?q=1#frag": "https://example.com/path?q=1#frag",
		"example.com:8080":          "https://example.com:8080",
		"https://example.com/a":     "https://example.com/a",
		"localhost":                 "http://localhost",
		"localhost:18080":           "http://localhost:18080",
		"127.0.0.1:1/x":             "http://127.0.0.1:1/x",
		"169.254.169.254":           "http://169.254.169.254",
		"[::1]:8080":                "http://[::1]:8080",
		"[::1]":                     "http://[::1]",
	}
	for input, want := range valid {
		got, ok := normalizeAddressInput(input)
		if !ok {
			t.Errorf("normalizeAddressInput(%q) rejected, want %q", input, want)
			continue
		}
		if got != want {
			t.Errorf("normalizeAddressInput(%q) = %q, want %q", input, got, want)
		}
	}
	invalid := []string{
		"", "   ", "two words", "javascript:alert(1)", "file:///C:/secret.txt",
		"data:text/html,x", "vbscript:msgbox(1)", "about:blank", "http://", "https://",
	}
	for _, input := range invalid {
		if got, ok := normalizeAddressInput(input); ok {
			t.Errorf("normalizeAddressInput(%q) = %q, want rejection", input, got)
		}
	}
}

// The same native edit control displays the URL and accepts the first mouse gesture.
func TestAddressEditControlLifecycle(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	w, window := chromeTestWindow(t)
	defer window.destroy()
	defer w.releaseBackBuffer()
	w.ensureAddressEdit()
	defer w.destroyAddressEdit()
	w.layout()
	w.updateControls()
	edit := w.addressEdit
	if !windowIsVisible(edit) || w.addressEditing {
		t.Fatal("the idle address edit should be visible without taking focus")
	}
	if got, want := w.addressEditText(), w.activeTab().url; got != want {
		t.Fatalf("idle address text = %q, want %q", got, want)
	}

	const emGetSel = 0x00B0
	mouse := func(message, buttons uintptr, x int32) {
		procSendMessageW.Call(edit, message, buttons, uintptr(x)|uintptr(w.s(10))<<16)
	}
	selection := func() (uint16, uint16) {
		result, _, _ := procSendMessageW.Call(edit, emGetSel, 0, 0)
		return uint16(result), uint16(result >> 16)
	}
	mouse(wmLButtonDown, 1, w.s(30))
	mouse(wmLButtonUp, 0, w.s(30))
	if start, end := selection(); !w.addressEditing || start == 0 || start != end {
		t.Fatalf("first click should place the caret inside the URL, selection = %d:%d", start, end)
	}
	procSetFocus.Call(window.hwnd)
	mouse(wmLButtonDown, 1, w.s(24))
	mouse(wmMouseMove, 1, w.s(60))
	mouse(wmLButtonUp, 0, w.s(60))
	if start, end := selection(); start == 0 || end <= start || int(end) >= len(w.addressEditText()) {
		t.Fatalf("first drag should select part of the URL, selection = %d:%d", start, end)
	}

	w.setAddressEditText("invalid draft")
	w.commitAddressEdit()
	if !w.addressError || !w.addressEditing {
		t.Fatal("invalid input should keep the edit focused and show an error")
	}
	if brush := w.addressEditBrush(0); brush == 0 {
		t.Fatal("address edit theme brush was not created")
	}
	const latestURL = "https://example.com/redirected"
	w.activeTab().url = latestURL
	w.updateControls()
	if got := w.addressEditText(); got != "invalid draft" {
		t.Fatalf("page update replaced the draft with %q", got)
	}
	procSetFocus.Call(window.hwnd)
	if focus, _, _ := procGetFocus.Call(); focus != window.hwnd {
		t.Fatal("address edit stole focus back from the destination")
	}
	if got := w.addressEditText(); got != latestURL || w.addressEditing || w.addressError || !windowIsVisible(edit) {
		t.Fatalf("after blur, address text = %q, want %q in the idle control", got, latestURL)
	}

	w.activateTab(2)
	w.activateTab(1)
	w.beginAddressEdit()
	if got := w.addressEditText(); got != "invalid draft" {
		t.Fatalf("switching tabs discarded unsubmitted text: %q", got)
	}
	w.setAddressEditText("another draft")
	procSendMessageW.Call(edit, wmKeyDown, editVkEscape, 0)
	if got := w.addressEditText(); got != latestURL || w.addressEditing || !windowIsVisible(edit) {
		t.Fatalf("after Escape, address text = %q, want %q in the idle control", got, latestURL)
	}
	w.activateTab(2)
	if got, want := w.addressEditText(), w.activeTab().url; got != want {
		t.Fatalf("switched tab address = %q, want %q", got, want)
	}
	w.activateTab(0)
	if got := w.addressEditText(); got != "" {
		t.Fatalf("home address = %q, want an empty text value", got)
	}
	w.destroyAddressEdit()
	if w.addressEdit != 0 || lookupAddressEdit(edit) != nil {
		t.Fatal("address edit was not destroyed")
	}
}

func TestBlankTabDraftIsNotNavigation(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, win := chromeTestWindow(t)
	defer win.destroy()
	defer w.releaseBackBuffer()
	w.ensureAddressEdit()
	defer w.destroyAddressEdit()
	w.layout()
	w.host.mullvadExecutable = "test" // Enter queues the request; this control test never opens a browser.
	w.createBlankTab()
	original := w.activeTab()
	const text = "https://example.test/draft?q=1#anchor"
	w.setAddressEditText(text)
	w.createBlankTab()
	w.CloseActiveTab()
	if w.activeTab() != original || w.addressEditText() != text || original.url != "" || original.page != nil || len(w.pendingAddresses) != 0 {
		t.Fatal("switching away lost or visited an unsubmitted draft")
	}
	w.beginAddressEdit()
	w.cancelAddressEdit()
	if w.addressEditText() != "" || original.draft != nil {
		t.Fatal("Escape did not discard the draft")
	}
	w.beginAddressEdit()
	w.setAddressEditText(text)
	w.commitAddressEdit()
	if original.draft != nil || len(w.pendingAddresses) != 1 || w.pendingAddresses[0].tab != original || w.pendingAddresses[0].target != text {
		t.Fatal("Enter did not commit exactly once to the originating tab")
	}
}

func TestTabDisplayTitleFallsBackToSiteName(t *testing.T) {
	home := &browserTab{home: true, title: "山水 · 会话恢复"}
	if got := tabDisplayTitle(home); got != "起始页" {
		t.Fatalf("home title = %q", got)
	}
	tab := &browserTab{name: "站点名"}
	if got := tabDisplayTitle(tab); got != "站点名" {
		t.Fatalf("fallback title = %q", got)
	}
	tab.title = " 真正的页面标题 "
	if got := tabDisplayTitle(tab); got != "真正的页面标题" {
		t.Fatalf("document title = %q", got)
	}

	w := &TunnelWindow{name: "浏览器", active: 0}
	w.tabs = []*browserTab{home}
	if got := w.chromeTitle(); got != "起始页" {
		t.Fatalf("chrome home title = %q", got)
	}
	w.sessionPromptVisible = true
	if got := w.chromeTitle(); got != "会话恢复" {
		t.Fatalf("restore prompt window title = %q", got)
	}
	w.sessionPromptVisible = false
	w.tabs = []*browserTab{tab}
	w.restoringSession = true
	if got := w.chromeTitle(); got != "正在恢复标签" {
		t.Fatalf("restoring window title = %q", got)
	}
	w.restoringSession = false
	if got := w.chromeTitle(); got != "真正的页面标题" {
		t.Fatalf("chrome page title = %q", got)
	}
	if got := w.brandLabel(); got != "山水·子房 · 浏览器" {
		t.Fatalf("brand label = %q, want the fixed browser name", got)
	}
}
