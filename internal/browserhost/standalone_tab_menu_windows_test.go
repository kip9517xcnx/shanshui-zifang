//go:build windows

package browserhost

import (
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"testing"
	"time"
	"unsafe"
)

func TestStandaloneGeckoTabMenu(t *testing.T) {
	dir := os.Getenv("SHANSHUI_STANDALONE_TEST_RUNTIME")
	if dir == "" {
		t.Skip("requires the pinned runtime on a disposable Windows desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	t.Setenv("SHANSHUI_MULLVAD_DIR", dir)
	const icon = "data:image/png;base64,iVBORw0KGgoAAAANSUhEUgAAAAEAAAABCAQAAAC1HAwCAAAAC0lEQVR42mP8/x8AAwMCAO+aY4sAAAAASUVORK5CYII="
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/first", "/second", "/third", "/private":
		default:
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><title>%s</title><link rel="icon" href="%s"><h1>%s</h1><input aria-label="笔记">`, r.URL.Path, icon, r.URL.Path)
	}))
	defer fixture.Close()
	b := standaloneBrowser{id: "tab-menu-test", ctx: t.Context(), visible: true, profiles: make(map[string]*standaloneProfile), out: io.Discard}
	if err := b.engine.enableMullvad("shanshui-browser.exe", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer b.engine.mullvadRejectProxy.Close()
	defer b.releaseProfiles()
	if _, err := b.command(controlCommand{Identity: b.id, Cmd: "tunnel-open", TunnelName: "标签操作验收", Theme: "light", Status: "connected", AllowExternal: true, LocalOrigins: []string{fixture.URL}}); err != nil {
		t.Fatal(err)
	}
	hwnd := b.active.profile.session.WindowHandle()
	setWindowPos(hwnd, 50, 50, 1100, 650)
	wait := func(label string, done func() bool) {
		t.Helper()
		if err := pumpUntil(func() bool {
			if err := b.poll(); err != nil {
				t.Fatal(err)
			}
			return done()
		}, 12*time.Second); err != nil {
			t.Fatal(label, err)
		}
	}
	open := func(path string) *standaloneTab {
		t.Helper()
		if err := b.openTab(path, fixture.URL+path, PageOptions{KeepLogin: true}, false); err != nil {
			t.Fatal(err)
		}
		tab := b.active
		wait("load "+path, func() bool { return tab.url == fixture.URL+path && tab.title == path && !tab.loading })
		return tab
	}
	first, second := open("/first"), open("/second")
	mouse := func(p point, kind, buttons uintptr) {
		t.Helper()
		if ok, _, err := procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&p))); ok == 0 {
			t.Fatal(err)
		}
		coords := uintptr(uint16(p.X)) | uintptr(uint16(p.Y))<<16
		send := user32.NewProc("SendMessageTimeoutW")
		if ok, _, err := send.Call(hwnd, kind, buttons, coords, 2, 1000, 0); ok == 0 {
			t.Fatal("deliver tab mouse event", err)
		}
	}
	dragTabAcross := func(source, across *standaloneTab, wantIndex int) {
		t.Helper()
		positions := geckoControlCenters(t, hwnd, source.title, across.title)
		start, end := positions[0], positions[1]
		// UIA returns the select button center, slightly left of the whole tab's
		// center because the close control occupies its trailing edge.
		direction := int32(1)
		if end.X < start.X {
			direction = -1
		}
		end.X += direction * 24
		mouse(start, wmMouseMove, 0)
		mouse(start, wmLButtonDown, 1)
		if source.profile != b.active.profile {
			// Give the controller the press while the button is held. Selecting
			// the other profile now would hide this HWND and cancel its drag.
			waitQuiet(100)
			if err := b.poll(); err != nil || b.active.profile.session.WindowHandle() != hwnd {
				t.Fatal("cross-profile press switched windows before drop", err)
			}
		}
		for i := int32(1); i <= 4; i++ {
			mouse(point{X: start.X + (end.X-start.X)*i/4, Y: start.Y}, wmMouseMove, 1)
		}
		mouse(end, wmLButtonUp, 0)
		wait("drop selects and moves "+source.title, func() bool { return b.tabs[wantIndex] == source && b.active == source })
	}
	dragTabAcross(second, first, 1)
	dragTabAcross(second, first, 2)
	contextMenu := func(label string) {
		t.Helper()
		p := geckoControlCenters(t, hwnd, label)[0]
		for _, msg := range []struct{ kind, buttons uintptr }{{wmMouseMove, 0}, {0x0204, 2}, {wmRButtonUp, 0}} {
			mouse(p, msg.kind, msg.buttons)
		}
		waitQuiet(100)
	}
	contextMenu("/first")
	if err := b.poll(); err != nil {
		t.Fatal(err)
	}
	if b.active != second {
		t.Fatal("opening a background tab menu changed selection")
	}
	frameScreenshot(t, hwnd, "tab-context-menu")
	clickGeckoControl(t, hwnd, geckoControlCenters(t, hwnd, "复制标签页")[0])
	wait("duplicate background tab", func() bool {
		return len(b.tabs) == 4 && b.active != first && b.active != second && b.active.url == first.url && !b.active.loading
	})
	duplicate := b.active
	if b.tabs[1] != first || b.tabs[2] != duplicate || b.tabs[3] != second {
		t.Fatal("duplicate was not placed immediately after its source")
	}
	dpi, _, _ := procGetDpiForWindow.Call(hwnd)
	setWindowPos(hwnd, 50, 50, int32(520*dpi/96), int32(500*dpi/96))
	waitQuiet(200)
	arrows := geckoControlCenters(t, hwnd, "向左滚动标签", "向右滚动标签")
	clickGeckoControl(t, hwnd, arrows[0])
	clickGeckoControl(t, hwnd, arrows[1])
	waitQuiet(100)
	frameScreenshot(t, hwnd, "tabs-overflow")
	if err := b.poll(); err != nil || b.active != duplicate {
		t.Fatal("scrolling the tab strip changed the active page", err)
	}
	clickGeckoControl(t, hwnd, geckoControlCenters(t, hwnd, "搜索标签页")[0])
	waitQuiet(220)
	frameScreenshot(t, hwnd, "tab-search")
	geckoControlCenters(t, hwnd, "搜索标题或域名")
	keyboard, releaseKeyboard := geckoTestKeyboard(t, hwnd, hwnd)
	defer releaseKeyboard()
	for _, ch := range "second" {
		procSendMessageW.Call(hwnd, 0x0102, uintptr(ch), 1)
	}
	waitQuiet(160)
	frameScreenshot(t, hwnd, "tab-search-match")
	keyboard(editVkReturn)
	wait("search selects the matching tab", func() bool { return b.active == second })
	keyboard('A', vkControl, vkShift)
	waitQuiet(220)
	geckoControlCenters(t, hwnd, "搜索标题或域名")
	keyboard(0x26) // ArrowUp
	keyboard(editVkReturn)
	wait("keyboard selects previous tab", func() bool { return b.active == duplicate })
	releaseKeyboard()
	setWindowPos(hwnd, 50, 50, 1100, 650)
	waitQuiet(120)
	// Closing other tabs from a background tab makes that menu target active.
	contextMenu("/second")
	clickGeckoControl(t, hwnd, geckoControlCenters(t, hwnd, "关闭其他标签")[0])
	wait("close other tabs", func() bool { return len(b.tabs) == 2 && b.active == second })
	if !b.tabs[0].home || b.tabs[1] != second {
		t.Fatal("bulk close must preserve the fixed home tab and the menu target")
	}
	third := open("/third")
	contextMenu("/second")
	clickGeckoControl(t, hwnd, geckoControlCenters(t, hwnd, "关闭右侧标签")[0])
	wait("close tabs to the right", func() bool { return len(b.tabs) == 2 && b.active == second && b.tabByID(third.id) == nil })
	frameScreenshot(t, hwnd, "tabs-after-bulk-close")

	if err := b.openTab("/private", fixture.URL+"/private", PageOptions{KeepLogin: false}, false); err != nil {
		t.Fatal(err)
	}
	private := b.active
	wait("load private tab", func() bool { return private.title == "/private" && !private.loading })
	if private.profile == second.profile {
		t.Fatal("expected a separate Gecko profile")
	}
	if err := b.selectTab(second); err != nil {
		t.Fatal(err)
	}
	wait("display persistent window", func() bool { return b.active == second && !b.dirty })
	dragTabAcross(private, second, 1)
	privateHwnd := private.profile.session.WindowHandle()
	clickGeckoControl(t, privateHwnd, geckoControlCenters(t, privateHwnd, "主页")[0])
	wait("click the home button across profiles", func() bool { return b.active.home && b.active.profile == second.profile })
	clickGeckoControl(t, hwnd, geckoControlCenters(t, hwnd, "/private")[0])
	wait("ordinary click selects the remote profile tab", func() bool { return b.active == private })
}
