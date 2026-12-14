//go:build windows

package browserhost

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"
)

// Exercise the native chrome through actual Windows keyboard messages and the
// production controller. Only the loopback fixture can receive web requests.
func TestStandaloneGeckoKeyboard(t *testing.T) {
	dir := os.Getenv("SHANSHUI_STANDALONE_TEST_RUNTIME")
	if dir == "" {
		t.Skip("requires the pinned Mullvad runtime and a disposable desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	t.Setenv("SHANSHUI_MULLVAD_DIR", dir)
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		io.WriteString(w, "<!doctype html><title>山水本机测试</title>")
	}))
	defer fixture.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	var events bytes.Buffer
	b := standaloneBrowser{id: "keyboard-test", ctx: ctx, visible: true, profiles: make(map[string]*standaloneProfile), out: &events}
	if err := b.engine.enableMullvad("shanshui-browser.exe", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer b.engine.mullvadRejectProxy.Close()
	defer b.releaseProfiles()
	if _, err := b.command(controlCommand{Identity: b.id, Cmd: "tunnel-open", TunnelName: "键盘测试", Status: "connected", AllowExternal: true, LocalOrigins: []string{fixture.URL}}); err != nil {
		t.Fatal(err)
	}
	home := b.active
	hwnd := home.profile.session.WindowHandle()
	sendKey, release := geckoTestKeyboard(t, hwnd, hwnd)
	defer release()
	keyboard := func(key uintptr, modifiers ...uintptr) {
		sendKey(key, modifiers...)
		// Keep this fixture's modifier state active until Gecko can dequeue
		// the key, including while its first frame is being composed.
		waitQuiet(120)
	}
	wait := func(action string, ok func() bool) {
		t.Helper()
		if err := pumpUntil(func() bool { b.poll(); return ok() }, 10*time.Second); err != nil {
			t.Fatalf("%s: %v (active=%s url=%q panel=%q)", action, err, b.active.id, b.active.url, b.active.panel.Kind)
		}
	}
	keyboard('T', vkControl)
	wait("new managed tab", func() bool { return len(b.tabs) == 2 && b.active != home })
	keyboard('W', vkControl)
	wait("close tab and return to home", func() bool { return len(b.tabs) == 1 && b.active == home })
	keyboard('N', vkControl)
	wait("new tab in the same instance", func() bool { return len(b.tabs) == 2 && b.active.profile == home.profile })
	keyboard(vkTab, vkControl)
	wait("one webpage remains selected during tab rotation", func() bool { return b.active != home })
	keyboard(0x24, vkMenu) // Alt+Home
	wait("return to the home button's page", func() bool { return b.active == home })
	enterURL := func(address string) {
		keyboard('L', vkControl)
		// GetKeyboardState applies to the attached input queue. Release Ctrl
		// before entering text, just as a user releases the shortcut chord.
		var released [256]byte
		user32.NewProc("SetKeyboardState").Call(uintptr(unsafe.Pointer(&released[0])))
		for _, ch := range address {
			procSendMessageW.Call(hwnd, 0x0102, uintptr(ch), 1)
		}
		keyboard(editVkReturn)
	}
	enterURL(fixture.URL + "/typed")
	wait("type URL on home, authorize and load in Gecko", func() bool {
		return b.active != nil && b.active.url == fixture.URL+"/typed" && b.active.title == "山水本机测试" && !b.active.loading
	})
	readEvent := func(name string) controlEvent {
		t.Helper()
		dec := json.NewDecoder(&events)
		for dec.More() {
			var ev controlEvent
			if err := dec.Decode(&ev); err != nil {
				t.Fatal(err)
			}
			if ev.Event == name {
				return ev
			}
		}
		t.Fatalf("missing %s event", name)
		return controlEvent{}
	}
	if _, err := b.command(controlCommand{Identity: b.id, Cmd: "session-prompt", Count: 2}); err != nil {
		t.Fatal(err)
	}
	b.poll()
	keyboard(vkTab) // Remember this choice.
	keyboard(0x20)
	keyboard(vkTab) // Restore tabs.
	keyboard(editVkReturn)
	wait("choose a restore option", func() bool { return b.restoreCount == 0 })
	if ev := readEvent("session-choice"); !ev.Restore || !ev.Remember {
		t.Fatalf("unexpected session choice: %+v", ev)
	}
	const unknown = "https://never-visited.invalid/path"
	enterURL(unknown)
	wait("show unknown domain prompt", func() bool { return b.active.panel.Kind == "domain" })
	for range 3 {
		keyboard(vkTab)
	} // Allow once, always allow, deny.
	keyboard(editVkReturn)
	wait("choose a domain policy", func() bool { return b.active.panel.choiceSent })
	if ev := readEvent("domain-choice"); ev.Decision != "deny" || ev.URL != unknown || ev.TabID != b.active.id {
		t.Fatalf("unexpected domain choice: %+v", ev)
	}
	keyboard('W', vkControl)
	wait("close loaded tab", func() bool { return len(b.tabs) == 2 })

	// Native numeric shortcuts must select the same logical tabs as the strip.
	// Leave the Go event pump paused between selection and the next user input.
	open := func(path string) *standaloneTab {
		t.Helper()
		url := fixture.URL + path
		if err := b.openTab(path, url, PageOptions{KeepLogin: true, PolicyURL: fixture.URL}, false); err != nil {
			t.Fatal(err)
		}
		tab := b.active
		wait("load "+path, func() bool { return tab.url == url && !tab.loading })
		return tab
	}
	first, second := open("/first"), open("/second")
	enterURL(unknown)
	wait("domain prompt in last tab", func() bool { return second.panel.Kind == "domain" })
	keyboard('2', vkControl)
	enterURL(fixture.URL + "/after-switch")
	wait("submit on the newly selected page while the previous tab has a prompt", func() bool {
		return b.active == first && first.url == fixture.URL+"/after-switch" && !first.loading
	})
	keyboard('9', vkControl)
	wait("return to last tab and its pending authorization", func() bool { return b.active == second && second.panel.Kind == "domain" })
	keyboard('2', vkControl)
	keyboard('W', vkControl)
	wait("close the tab that was just selected", func() bool { return b.tabByID(first.id) == nil && b.active == second })
}
