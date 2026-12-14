//go:build windows

package browserhost

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// The fixture reports from the page itself. The production browser exposes only
// tab operations, so the test uses the same navigation path as the desktop UI.
func TestInteractiveMullvadBrowsing(t *testing.T) {
	if os.Getenv("SHANSHUI_MULLVAD_DIR") == "" {
		t.Skip("Mullvad component not configured")
	}
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	user32.NewProc("SetThreadDpiAwarenessContext").Call(^uintptr(3))
	reports := make(chan string, 8)
	checked := make(chan string, 4)
	pageKeys := make(chan string, 8)
	framed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/clicked" || r.URL.Path == "/ready" {
			body, _ := io.ReadAll(io.LimitReader(r.Body, 100))
			checked <- r.URL.Path + ":" + string(body)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><style>html,body,label{margin:0;width:100%;height:100%;display:block}</style><label><input type="checkbox">Continue</label><script>
          const box=document.querySelector('input');box.addEventListener('change',e=>{parent.postMessage('local-selection','*');fetch('/clicked',{method:'POST',body:String(box.checked)+' '+e.isTrusted})});
          let rtc='allowed';try{new RTCPeerConnection().close()}catch(e){rtc=e.name};fetch('/ready',{method:'POST',body:String(navigator.webdriver)+' '+rtc});
        </script>`)
	}))
	defer framed.Close()
	fixture := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/page-key" {
			pageKeys <- r.URL.Query().Get("source")
			w.WriteHeader(http.StatusNoContent)
			return
		}
		if r.URL.Path == "/report" {
			data, _ := io.ReadAll(io.LimitReader(r.Body, 256))
			reports <- string(data)
			w.WriteHeader(http.StatusNoContent)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, `<!doctype html><title>Interactive page</title><script>if(location.pathname==='/first')document.cookie='session=kept; Max-Age=600; Path=/';fetch('/report',{method:'POST',body:location.pathname+' '+navigator.webdriver+' '+document.cookie});addEventListener('keydown',e=>{if(e.isTrusted && e.key.toLowerCase()==='k') fetch('/page-key?source='+encodeURIComponent(location.pathname))});</script>`)
		if r.URL.Path == "/first" {
			fmt.Fprintf(w, `<script>addEventListener('message',e=>{if(e.data==='local-selection' && e.source===frames[0]){history.pushState({},'','/selected?value=1#field');document.title='Selected'}});</script><iframe title="Local form" style="position:fixed;inset:0;width:100%%;height:100%%;border:0" src="%s"></iframe>`, framed.URL)
		}
	}))
	defer fixture.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Second)
	defer cancel()
	data := webViewDataDir(t)
	host, err := startHost(ctx, data, browserHostArgs(), true)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	if err = host.enableMullvad("shanshui.exe", data); err != nil {
		t.Fatal(err)
	}
	opts := PageOptions{KeepLogin: true, LocalOrigins: []string{fixture.URL, framed.URL}}
	w, err := host.OpenTunnelWithOptions("human", "Interactive", "connecting", opts)
	if err != nil {
		t.Fatal(err)
	}
	w.prepareMullvadStartup("preset", true)
	session, err := w.mullvadStartup.wait(w)
	if err != nil {
		t.Fatal(err)
	}
	if !session.Interactive() {
		t.Fatal("ordinary startup selected a test browser")
	}
	host.UpdateTunnelStatus(w.id, "connected")
	open := func(site, path string, beforeLoad func()) *Page {
		t.Helper()
		var err error
		w, err = host.OpenTunnelTab(w.id, w.name, site, fixture.URL+path, "connected", opts)
		if err != nil {
			t.Fatal(err)
		}
		if beforeLoad != nil {
			beforeLoad()
		}
		host.processPendingPresets()
		p := w.activeTab().page
		var report string
		err = pumpUntil(func() bool {
			host.processMullvadEvents()
			select {
			case report = <-reports:
			default:
			}
			return report != "" && w.chromeTitle() == "Interactive page" && !p.isOpeningPreset()
		}, 14*time.Second)
		if err != nil || report != path+" false session=kept" {
			t.Fatalf("path=%s report=%q title=%q remote=%t failure=%+v wait=%v", path, report, w.chromeTitle(), p.remote != nil, p.failure, err)
		}
		return p
	}
	a := open("preset", "/first", nil)
	waitFrame := func(want string) {
		t.Helper()
		var got string
		err := pumpUntil(func() bool {
			host.processMullvadEvents()
			select {
			case got = <-checked:
			default:
			}
			return got != ""
		}, 6*time.Second)
		if err != nil || got != want {
			t.Fatalf("frame reply=%q want=%q wait=%v", got, want, err)
		}
	}
	waitFrame("/ready:false NotAllowedError")
	// Ordinary local HTML input in a different-origin child frame. Post only to
	// this test browser's own window on the isolated desktop.
	class, _ := windows.UTF16PtrFromString("MozillaWindowClass")
	hwnd, _, _ := user32.NewProc("FindWindowExW").Call(w.window.hwnd, 0, uintptr(unsafe.Pointer(class)), 0)
	if hwnd == 0 {
		t.Fatal("embedded window missing")
	}
	click := func(x, y int32) {
		point := uintptr(w.s(x)) | uintptr(w.s(y))<<16
		procPostMessageW.Call(hwnd, wmMouseMove, 0, point)
		procPostMessageW.Call(hwnd, wmLButtonDown, 1, point)
		procPostMessageW.Call(hwnd, wmLButtonUp, 0, point)
	}
	click(20, 60) // Page content below Gecko's 40 CSS-pixel navigation bar.
	waitFrame("/clicked:true true")
	waitURL := func(suffix string) {
		t.Helper()
		if err := pumpUntil(func() bool { host.processMullvadEvents(); return strings.HasSuffix(a.Source(), suffix) }, 5*time.Second); err != nil {
			t.Fatalf("expected address %s, got %s", suffix, a.Source())
		}
	}
	const updated = "/selected?value=1#field"
	waitURL(updated)
	var backEvents []TunnelState
	w.onEvent = func(state TunnelState) {
		if state.URL == fixture.URL+"/first" {
			backEvents = append(backEvents, state)
		}
	}
	click(20, 20)
	waitURL("/first")
	click(54, 20)
	waitURL(updated)
	if len(backEvents) != 1 || !backEvents[0].CanGoForward {
		t.Fatalf("same-document Back published %d states, want one with updated history controls: %+v", len(backEvents), backEvents)
	}
	b := open("second", "/second", nil)
	if a.remote.session != b.remote.session {
		t.Fatal("second tab started a new browser")
	}
	keyboard, releaseKeyboard := geckoTestKeyboard(t, w.window.hwnd, hwnd)
	defer releaseKeyboard()
	typeText := func(text string) {
		for _, ch := range text {
			procPostMessageW.Call(hwnd, 0x0102, uintptr(ch), 1)
		}
	}
	waitKey := func(want string) {
		t.Helper()
		// Keys were delivered before this host poll. Resume the normal event
		// loop so the outgoing HTTP report can pass its request policy check.
		var source string
		if err := pumpUntil(func() bool {
			host.processMullvadEvents()
			select {
			case source = <-pageKeys:
			default:
			}
			return source != ""
		}, 5*time.Second); err != nil || source != want {
			t.Fatalf("trusted key reached page %q, want %q, wait %v", source, want, err)
		}
	}
	waitTab := func(want *Page) {
		t.Helper()
		if err := pumpUntil(func() bool { host.processMullvadEvents(); return w.activeTab().page == want }, 5*time.Second); err != nil {
			t.Fatalf("tab shortcut did not select %s: %v", want.Source(), err)
		}
	}
	epoch := w.nativeSelectionEpoch
	keyboard(vkTab, vkControl, vkShift)
	waitTab(a)
	keyboard(vkTab, vkControl)
	waitTab(b)
	if w.nativeSelectionEpoch != epoch {
		t.Fatal("same-profile switch required an extra host selection")
	}
	// Repeated input stays inside the renderer even before the host observes it.
	keyboard(vkTab, vkControl, vkShift)
	keyboard(vkTab, vkControl)
	keyboard('K')
	waitKey("/second")
	host.processMullvadEvents()
	if w.activeTab().page != b || w.nativeSelectionEpoch != epoch {
		t.Fatal("rapid Gecko selections diverged from the tab strip")
	}
	keyboard('L', vkControl)
	keyboard(editVkEscape)
	keyboard('K')
	waitKey("/second")
	keyboard('L', vkControl)
	typeText(fixture.URL + "/typed")
	keyboard(editVkReturn)
	var report string
	if err := pumpUntil(func() bool {
		host.processMullvadEvents()
		select {
		case report = <-reports:
		default:
		}
		return report == "/typed false session=kept" && b.Source() == fixture.URL+"/typed"
	}, 7*time.Second); err != nil {
		t.Fatalf("Ctrl+L, typing and Enter left the active page at %s", b.Source())
	}
	// Start editing while a new tab still shows the host's loading surface.
	// The non-BMP character makes UTF-16 selection offsets observable at commit.
	prefix := fixture.URL + "/draft?icon=🪶&value="
	c := open("handoff", "/handoff", func() {
		w.beginAddressEdit()
		if !w.addressEditing || !windowIsVisible(w.addressEdit) {
			t.Fatal("opening tab did not expose the temporary address field")
		}
		w.setAddressEditText(prefix + "old")
		units, err := windows.UTF16FromString(prefix)
		if err != nil {
			t.Fatal(err)
		}
		start := uintptr(len(units) - 1)
		procSendMessageW.Call(w.addressEdit, editEmSetSel, start, start+3)
	})
	if windowIsVisible(w.addressEdit) {
		t.Fatal("temporary host address field still visible above Gecko")
	}
	typeText("new")
	keyboard(editVkReturn)
	report = ""
	if err := pumpUntil(func() bool {
		host.processMullvadEvents()
		select {
		case report = <-reports:
		default:
		}
		return report == "/draft false session=kept" && strings.HasSuffix(c.Source(), "&value=new")
	}, 7*time.Second); err != nil {
		t.Fatalf("loading draft or UTF-16 selection was lost: %s (%s)", c.Source(), report)
	}
	w.CloseActiveTab()
	waitTab(b)
	releaseKeyboard()
	w.CloseActiveTab()
	if w.activeTab().page != a || !strings.HasSuffix(a.Source(), updated) {
		t.Fatal("closing the selected tab lost the original page")
	}
	host.CloseTunnel(w.id)
	open("preset", "/restored", nil) // a new browser process must retain the native profile cookie
}

// Send native keys only to this test's Gecko window. The modifier state is
// private to its input queue; other desktop applications receive no input.
func geckoTestKeyboard(t *testing.T, parent, hwnd uintptr) (func(uintptr, ...uintptr), func()) {
	t.Helper()
	own := uintptr(windows.GetCurrentThreadId())
	target, _, _ := user32.NewProc("GetWindowThreadProcessId").Call(hwnd, 0)
	attach := user32.NewProc("AttachThreadInput")
	if ok, _, err := attach.Call(own, target, 1); ok == 0 {
		t.Fatalf("attach fixture input: %v", err)
	}
	get, set := user32.NewProc("GetKeyboardState"), user32.NewProc("SetKeyboardState")
	var original [256]byte
	get.Call(uintptr(unsafe.Pointer(&original[0])))
	user32.NewProc("SetActiveWindow").Call(parent)
	procSetFocus.Call(hwnd)
	attached := true
	release := func() {
		if attached {
			set.Call(uintptr(unsafe.Pointer(&original[0])))
			attach.Call(own, target, 0)
			attached = false
		}
	}
	return func(key uintptr, modifiers ...uintptr) {
		t.Helper()
		var state [256]byte
		for _, mod := range modifiers {
			state[mod] = 0x80
			if mod == vkControl {
				state[0xA2] = 0x80
			}
			if mod == vkShift {
				state[0xA0] = 0x80
			}
		}
		set.Call(uintptr(unsafe.Pointer(&state[0])))
		scan, _, _ := user32.NewProc("MapVirtualKeyW").Call(key, 0)
		flags := 1 | scan<<16
		procPostMessageW.Call(hwnd, wmKeyDown, key, flags)
		procPostMessageW.Call(hwnd, 0x0101, key, flags|0xC0000000)
		// Let Gecko dequeue this key while the matching modifier state is active.
		waitQuiet(55)
	}, release
}
