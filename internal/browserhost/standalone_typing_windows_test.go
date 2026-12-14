//go:build windows

package browserhost

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"syscall"
	"testing"
	"time"
	"unsafe"
)

// Send a click on a real tab, immediately followed by typing, before allowing
// the Go controller to poll. Each document reports its own input's value.
func TestStandaloneGeckoTabSwitchInput(t *testing.T) {
	dir := os.Getenv("SHANSHUI_STANDALONE_TEST_RUNTIME")
	if dir == "" {
		t.Skip("requires the pinned runtime on a disposable Windows desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	t.Setenv("SHANSHUI_MULLVAD_DIR", dir)
	reports := make(chan string, 12)
	focused := make(chan string, 16)
	pages := map[string]string{"/drafts": "工作草稿", "/notes": "阅读笔记"}
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/focus" {
			focused <- r.URL.Query().Get("page")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path == "/input" {
			reports <- r.URL.Query().Get("page") + "=" + r.URL.Query().Get("value")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		title, ok := pages[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprintf(w, `<!doctype html><html lang="zh-CN"><meta charset="utf-8"><title>%[1]s</title>
<style>:root{color-scheme:light dark}body{max-width:38rem;margin:3rem auto;padding:0 2rem;font:16px system-ui}h1{font-size:1.6rem}label,input{display:block}input{font:inherit;width:100%%;box-sizing:border-box;border:1px solid GrayText;border-radius:6px;margin-top:.5rem;padding:.55rem .75rem}</style>
<h1>%[1]s</h1><label for="note">笔记标题</label><input id="note" aria-label="%[1]s标题" autocomplete="off">
<script>
const note = document.getElementById('note');
window.addEventListener('keydown', event => {
  if (event.isTrusted && event.key === 'F2') {
    note.focus();
    if (document.activeElement === note) fetch('/focus?page=' + location.pathname);
  }
});
note.addEventListener('input',event => {
  if (event.isTrusted) fetch('/input?page=' + location.pathname + '&value=' + encodeURIComponent(note.value));
});
</script>`, title)
	}))
	defer fixture.Close()
	b := standaloneBrowser{id: "typing-test", ctx: t.Context(), visible: true, profiles: make(map[string]*standaloneProfile), out: io.Discard}
	if err := b.engine.enableMullvad("shanshui-browser.exe", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer b.engine.mullvadRejectProxy.Close()
	defer b.releaseProfiles()
	cmd := controlCommand{Identity: b.id, Cmd: "tunnel-open", TunnelName: "工作浏览器", Theme: "light", Status: "connected", AllowExternal: true, LocalOrigins: []string{fixture.URL}}
	if _, err := b.command(cmd); err != nil {
		t.Fatal(err)
	}
	hwnd := b.active.profile.session.WindowHandle()
	setWindowPos(hwnd, 50, 50, 1024, 640)
	key, release := geckoTestKeyboard(t, hwnd, hwnd)
	defer release()
	click := func(p point) {
		t.Helper()
		if ok, _, err := procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&p))); ok == 0 {
			t.Fatal(err)
		}
		coords := uintptr(uint16(p.X)) | uintptr(uint16(p.Y))<<16
		// Mouse and keyboard share the native queue, preserving physical input order.
		for _, event := range []struct{ kind, buttons uintptr }{{wmMouseMove, 0}, {wmLButtonDown, 1}, {wmLButtonUp, 0}} {
			if ok, _, err := procPostMessageW.Call(hwnd, event.kind, event.buttons, coords); ok == 0 {
				t.Fatal("queue Gecko mouse input", err)
			}
		}
	}
	wait := func(label string, done func() bool) {
		t.Helper()
		if err := pumpUntil(func() bool {
			if err := b.poll(); err != nil {
				t.Fatal(err)
			}
			return done()
		}, 10*time.Second); err != nil {
			t.Fatal(label, err)
		}
	}
	open := func(path string) *standaloneTab {
		t.Helper()
		if err := b.openTab(pages[path], fixture.URL+path, PageOptions{KeepLogin: true}, false); err != nil {
			t.Fatal(err)
		}
		tab := b.active
		wait("load "+path, func() bool { return tab.url == fixture.URL+path && tab.title == pages[path] && !tab.loading })
		return tab
	}
	focusField := func(path string) {
		t.Helper()
		// Establish the baseline through the selected content's keyboard handler.
		// The document never calls focus during either switch under test.
		key(0x71) // F2
		wait("focus field in "+path, func() bool {
			select {
			case page := <-focused:
				return page == path
			default:
				return false
			}
		})
	}
	expectInput := func(tab *standaloneTab, path, value string) {
		t.Helper()
		var seen string
		defer func() {
			if t.Failed() {
				t.Logf("last input report %q, active tab %+v", seen, b.active)
				frameScreenshot(t, hwnd, "tab-switch-input-failed")
			}
		}()
		wait("receive input in "+path, func() bool {
			select {
			case report := <-reports:
				seen = report
			default:
			}
			if seen != "" && seen != path+"="+value {
				t.Fatalf("input %q, want %s=%s", seen, path, value)
			}
			return seen != "" && b.active == tab
		})
	}
	a := open("/drafts")
	z := open("/notes")
	if a.profile != z.profile || a.context == z.context {
		t.Fatal("expected two tabs in one Gecko profile")
	}

	// Keep targeting the same HWND; no wait, policy update or controller
	// acknowledgment occurs between the tab click and the first keydown.
	positions := geckoControlCenters(t, hwnd, pages["/drafts"], pages["/notes"], "主页")
	t.Logf("tab centers %v", positions)
	click(positions[0])
	wait("select first loaded tab", func() bool { return b.active == a })
	focusField("/drafts")
	key('D')
	expectInput(a, "/drafts", "d")
	click(positions[1])
	wait("select second loaded tab", func() bool { return b.active == z })
	focusField("/notes")
	key('N')
	expectInput(z, "/notes", "n")
	click(positions[0])
	key('A')
	expectInput(a, "/drafts", "da")
	key(vkTab, vkControl)
	key('B')
	expectInput(z, "/notes", "nb")

	// Pause the controller across this complete round trip. Home must paint
	// its own page and clear the visible address on the first interaction.
	click(positions[2])
	geckoControlCenters(t, hwnd, "预设标签")
	if address := geckoVisibleAddress(t, hwnd); address != "" {
		t.Fatalf("home still shows a website address %q", address)
	}
	if err := pumpUntil(func() bool {
		img := captureWindow(t, &TunnelWindow{window: &nativeWindow{hwnd: hwnd}}, func(dc uintptr) {
			if ok, _, err := user32.NewProc("PrintWindow").Call(hwnd, dc, 3); ok == 0 {
				t.Fatal("capture Home paint", err)
			}
		})
		ink := 0
		for y := 110; y < img.Bounds().Max.Y-30; y++ {
			for x := 20; x < img.Bounds().Max.X-20; x++ {
				pixel := img.NRGBAAt(x, y)
				if pixel.R < 100 && pixel.G < 100 && pixel.B < 100 {
					ink++
				}
			}
		}
		return ink > 60
	}, 5*time.Second); err != nil {
		frameScreenshot(t, hwnd, "home-paint-failed")
		t.Fatal("Home controls exist but its content is covered", err)
	}
	frameScreenshot(t, hwnd, "home-instant")
	click(positions[1])
	// Wait for Gecko to expose the selected page through accessibility. Its
	// remote tab switch is asynchronous, while the Go controller stays paused.
	geckoControlCenters(t, hwnd, "阅读笔记标题")
	key('C')
	expectInput(z, "/notes", "nbc")

	frameScreenshot(t, hwnd, "pages-light")
	if _, err := b.command(controlCommand{Identity: b.id, Cmd: "tunnel-theme", Theme: "dark"}); err != nil {
		t.Fatal(err)
	}
	if err := b.poll(); err != nil {
		t.Fatal(err)
	}
	waitQuiet(200)
	frameScreenshot(t, hwnd, "pages-dark")
}

// Read what the user sees independently of the controller's active tab.
func geckoVisibleAddress(t *testing.T, hwnd uintptr) string {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	const script = `$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes
$root=[Windows.Automation.AutomationElement]::FromHandle([IntPtr]([long]$env:SHANSHUI_TEST_HWND))
$condition=[Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::NameProperty,'地址栏')
$bar=$root.FindFirst([Windows.Automation.TreeScope]::Descendants,$condition)
$bar.GetCurrentPattern([Windows.Automation.ValuePattern]::Pattern).Current.Value`
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(cmd.Environ(), fmt.Sprintf("SHANSHUI_TEST_HWND=%d", hwnd))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("read Gecko address: %v: %s", err, out)
	}
	return strings.TrimSpace(string(out))
}
