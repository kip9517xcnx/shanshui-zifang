//go:build windows

package browserhost

import (
	"context"
	"encoding/json"
	"fmt"
	"image/png"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
)

// All input goes to the temporary profile on the acceptance desktop. The UIA
// bounds come from the controls Firefox exposed, including at non-default DPI.
func TestStandaloneGeckoTitlebar(t *testing.T) {
	dir := os.Getenv("SHANSHUI_STANDALONE_TEST_RUNTIME")
	if dir == "" {
		t.Skip("requires the pinned runtime on a disposable Windows desktop")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	t.Setenv("SHANSHUI_MULLVAD_DIR", dir)
	b := standaloneBrowser{id: "frame-test", ctx: t.Context(), visible: true, profiles: make(map[string]*standaloneProfile), out: io.Discard}
	if err := b.engine.enableMullvad("shanshui-browser.exe", t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer b.engine.mullvadRejectProxy.Close()
	defer b.releaseProfiles()
	if _, err := b.command(controlCommand{Identity: b.id, Cmd: "tunnel-open", TunnelName: "工作浏览器", Status: "connected"}); err != nil {
		t.Fatal(err)
	}
	hwnd := b.active.profile.session.WindowHandle()
	frame := func() rect {
		var bounds rect
		if ok, _, err := procGetWindowRect.Call(hwnd, uintptr(unsafe.Pointer(&bounds))); ok == 0 {
			t.Fatal(err)
		}
		return bounds
	}
	coords := func(p point) uintptr { return uintptr(uint16(p.X)) | uintptr(uint16(p.Y))<<16 }
	hit := func(p point) uintptr {
		var result uintptr
		if ok, _, err := user32.NewProc("SendMessageTimeoutW").Call(hwnd, wmNCHitTest, 0, coords(p), 2, 1000, uintptr(unsafe.Pointer(&result))); ok == 0 {
			t.Fatalf("hit test: %v", err)
		}
		return result
	}
	click := func(p point) {
		clickGeckoControl(t, hwnd, p)
	}
	wait := func(label string, done func() bool) {
		t.Helper()
		if err := pumpUntil(func() bool {
			if err := b.poll(); err != nil {
				t.Fatal(err)
			}
			return done()
		}, 5*time.Second); err != nil {
			t.Fatal(label, err)
		}
	}
	dpi, _, _ := procGetDpiForWindow.Call(hwnd)
	px := func(n int32) int32 { return n * int32(dpi) / 96 }
	setWindowPos(hwnd, 50, 50, px(900), px(550))
	waitQuiet(400)
	frameScreenshot(t, hwnd, "normal")
	controls := geckoControlCenters(t, hwnd, "主页", "新标签页")
	home, newTab := controls[0], controls[1]
	bounds := frame()
	if home.Y < bounds.Top || home.Y-bounds.Top > px(42) || hit(home) != htClient || hit(newTab) != htClient {
		t.Fatalf("home and new tab must be clickable in the titlebar: bounds=%v home=%v hit=%d new=%v hit=%d", bounds, home, hit(home), newTab, hit(newTab))
	}
	if gap := newTab.X - home.X; gap <= 0 || gap > px(55) {
		t.Fatalf("empty tab strip reserves more than one compact home button: home=%v newTab=%v", home, newTab)
	}
	var drag point
	for x := newTab.X + px(20); x < bounds.Right-px(3*46); x += px(8) {
		pos := point{x, home.Y}
		if hit(pos) == htCaption {
			drag = pos
			break
		}
	}
	if drag == (point{}) {
		t.Fatal("no Windows caption hit between new tab and the window controls")
	}
	if windows.RtlGetVersion().BuildNumber >= 22000 {
		// Windows 11 identifies the maximize button by its native hit code
		// when deciding whether to offer Snap Layouts on hover.
		found := false
		for x := bounds.Right - px(3*46); x < bounds.Right; x += px(4) {
			if hit(point{x, newTab.Y}) == htMaxButton {
				found = true
				break
			}
		}
		if !found {
			t.Fatal("no native maximize-button hit in Windows 11 caption controls")
		}
	}
	midX := (bounds.Left + bounds.Right) / 2
	if got := hit(point{midX, bounds.Top + 1}); got != htTop {
		t.Fatalf("top resize hit=%d", got)
	}
	procPostMessageW.Call(hwnd, 0x00A3, htCaption, coords(drag)) // WM_NCLBUTTONDBLCLK
	wait("maximize on caption double-click", func() bool { return windowIsZoomed(hwnd) })
	frameScreenshot(t, hwnd, "maximized")
	procPostMessageW.Call(hwnd, 0x0112, 0xf120, 0) // WM_SYSCOMMAND, SC_RESTORE
	wait("restore native window", func() bool { return !windowIsZoomed(hwnd) && frame() == bounds })

	setWindowPos(hwnd, 50, 50, px(620), px(450))
	waitQuiet(300)
	newTab = geckoControlCenters(t, hwnd, "新标签页")[0]
	if hit(newTab) != htClient {
		t.Fatalf("new-tab control is not clickable at narrow width: %v", newTab)
	}
	frameScreenshot(t, hwnd, "narrow-titlebar")
	click(newTab)
	wait("new-tab button creates a tab", func() bool { return len(b.tabs) == 2 && !b.active.home })
	home = geckoControlCenters(t, hwnd, "主页")[0]
	click(home)
	wait("clicking the home button returns to the home page", func() bool { return b.active.home })
	t.Logf("DPI %d, restored bounds %v, home %v, draggable caption %v, narrow new tab %v", dpi, bounds, home, drag, newTab)
	// Gecko places its three equally sized caption controls at the trailing
	// edge of the client area. Use window coordinates so the test works with
	// upstream tooltips in any UI language, including the image-only buttons.
	captionButtons := func() [3]point {
		var r rect
		if ok, _, err := procGetClientRect.Call(hwnd, uintptr(unsafe.Pointer(&r))); ok == 0 {
			t.Fatal(err)
		}
		var origin point
		procClientToScreen.Call(hwnd, uintptr(unsafe.Pointer(&origin)))
		right := origin.X + r.Right
		return [3]point{{right - px(115), origin.Y + px(20)}, {right - px(69), origin.Y + px(20)}, {right - px(23), origin.Y + px(20)}}
	}
	narrowBounds := frame()
	click(captionButtons()[0])
	wait("click the minimize button", func() bool { minimized, _, _ := procIsIconic.Call(hwnd); return minimized != 0 })
	procPostMessageW.Call(hwnd, 0x0112, 0xf120, 0)
	wait("restore the minimized window", func() bool {
		minimized, _, _ := procIsIconic.Call(hwnd)
		return minimized == 0 && frame() == narrowBounds
	})
	click(captionButtons()[1])
	wait("click the maximize button", func() bool { return windowIsZoomed(hwnd) })
	click(captionButtons()[1])
	wait("click the restore button", func() bool { return !windowIsZoomed(hwnd) })
	click(captionButtons()[2])
	if err := pumpUntil(func() bool { _ = b.poll(); return b.active == nil || !b.active.profile.session.Alive() }, 12*time.Second); err != nil {
		t.Fatal("click the close button", err)
	}
}

func clickGeckoControl(t *testing.T, hwnd uintptr, p point) {
	t.Helper()
	if ok, _, err := procScreenToClient.Call(hwnd, uintptr(unsafe.Pointer(&p))); ok == 0 {
		t.Fatal(err)
	}
	coords := uintptr(uint16(p.X)) | uintptr(uint16(p.Y))<<16
	send := user32.NewProc("SendMessageTimeoutW")
	for _, msg := range []struct{ kind, buttons uintptr }{{wmMouseMove, 0}, {wmLButtonDown, 1}, {wmLButtonUp, 0}} {
		if ok, _, err := send.Call(hwnd, msg.kind, msg.buttons, coords, 2, 1000, 0); ok == 0 {
			t.Fatal("deliver mouse input to the Gecko window", err)
		}
	}
}

// Query only this fixture HWND. Run UI Automation out of process so a stalled
// accessibility provider cannot hang the Go test.
func geckoControlCenters(t *testing.T, hwnd uintptr, labels ...string) []point {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	const script = `$ErrorActionPreference='Stop'
Add-Type -AssemblyName UIAutomationClient,UIAutomationTypes,WindowsBase
$root=[Windows.Automation.AutomationElement]::FromHandle([IntPtr]([long]$env:SHANSHUI_TEST_HWND))
$points=@(foreach($name in ($env:SHANSHUI_TEST_CONTROLS | ConvertFrom-Json)) {
  $condition=[Windows.Automation.PropertyCondition]::new([Windows.Automation.AutomationElement]::NameProperty,$name)
  $control=$root.FindFirst([Windows.Automation.TreeScope]::Descendants,$condition)
  if (!$control) { throw 'Missing browser control' }
  $box=$control.Current.BoundingRectangle
  if ($box.IsEmpty -or $box.Width -lt 1 -or $box.Height -lt 1) { throw 'Browser control has empty bounds' }
  @{ X=[int]($box.X+$box.Width/2); Y=[int]($box.Y+$box.Height/2) }
})
ConvertTo-Json -InputObject $points -Compress`
	names, err := json.Marshal(labels)
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(ctx, "powershell.exe", "-NoProfile", "-NoLogo", "-NonInteractive", "-Command", script)
	cmd.SysProcAttr = &syscall.SysProcAttr{HideWindow: true}
	cmd.Env = append(cmd.Environ(), fmt.Sprintf("SHANSHUI_TEST_HWND=%d", hwnd), "SHANSHUI_TEST_CONTROLS="+string(names))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("reading %v: %v: %s", labels, err, out)
	}
	var result []point
	if err := json.Unmarshal(out, &result); err != nil || len(result) != len(labels) {
		t.Fatalf("browser control geometry: %v, %q", err, out)
	}
	return result
}

func frameScreenshot(t *testing.T, hwnd uintptr, name string) {
	t.Helper()
	dir := os.Getenv("SHANSHUI_UI_SCREENSHOT_DIR")
	if dir == "" {
		return
	}
	img := captureWindow(t, &TunnelWindow{window: &nativeWindow{hwnd: hwnd}}, func(dc uintptr) {
		if ok, _, err := user32.NewProc("PrintWindow").Call(hwnd, dc, 3); ok == 0 {
			t.Fatalf("capture %s: %v", name, err)
		}
	})
	f, err := os.Create(filepath.Join(dir, name+".png"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
