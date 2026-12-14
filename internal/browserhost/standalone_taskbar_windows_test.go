//go:build windows

package browserhost

import (
	"bytes"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"testing"
	"unsafe"
)

func TestStandaloneGeckoTaskbarIcons(t *testing.T) {
	dir := os.Getenv("SHANSHUI_STANDALONE_TEST_RUNTIME")
	if dir == "" {
		t.Skip("requires the pinned runtime on a disposable Windows desktop")
	}
	runtime.LockOSThread()
	t.Cleanup(runtime.UnlockOSThread)
	t.Setenv("SHANSHUI_MULLVAD_DIR", dir)
	fixture := httptest.NewServer(http.NotFoundHandler())
	defer fixture.Close()
	command := func(b *standaloneBrowser, cmd controlCommand) {
		t.Helper()
		cmd.Identity = b.id
		if _, err := b.command(cmd); err != nil {
			t.Fatalf("%s %s: %v", b.id, cmd.Cmd, err)
		}
	}
	open := func(id, name string) *standaloneBrowser {
		t.Helper()
		b := &standaloneBrowser{id: id, ctx: t.Context(), visible: true, profiles: make(map[string]*standaloneProfile), out: io.Discard}
		if err := b.engine.enableMullvad("shanshui-browser.exe", t.TempDir()); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(b.engine.mullvadRejectProxy.Close)
		t.Cleanup(b.releaseProfiles)
		command(b, controlCommand{Cmd: "tunnel-open", TunnelName: name, Status: "local"})
		return b
	}
	a := open("tunnel-a", "飞机")
	home := a.active
	checkWindowIcons(t, home.profile.session.WindowHandle(), a.id, "飞机")
	command(a, controlCommand{Cmd: "tunnel-open-tab", TunnelName: "飞机", Status: "local", Site: "临时", URL: fixture.URL, LocalOrigins: []string{fixture.URL}})
	if a.active.profile == home.profile {
		t.Fatal("temporary site reused the home profile")
	}
	checkWindowIcons(t, a.active.profile.session.WindowHandle(), a.id, "飞机")
	command(a, controlCommand{Cmd: "tab-close", Site: "临时"})
	if a.active != home {
		t.Fatal("closing the temporary site did not return to home")
	}
	b := open("tunnel-b", "山水")
	checkWindowIcons(t, b.active.profile.session.WindowHandle(), b.id, "山水")
	checkWindowIcons(t, home.profile.session.WindowHandle(), a.id, "飞机")
	command(a, controlCommand{Cmd: "tunnel-close"})
	command(a, controlCommand{Cmd: "tunnel-open", TunnelName: "飞机", Status: "local"})
	checkWindowIcons(t, a.active.profile.session.WindowHandle(), a.id, "飞机")
}

// Ask the real Gecko HWND for both icons. Comparing the color bitmaps also
// detects a default kernel icon or a different instance's badge.
func checkWindowIcons(t *testing.T, hwnd uintptr, id, name string) {
	t.Helper()
	const wmGetIcon = 0x007f
	for kind, size := range []int32{iconSizeSmall, iconSizeBig} {
		var actual uintptr
		if ok, _, err := user32.NewProc("SendMessageTimeoutW").Call(hwnd, wmGetIcon, uintptr(kind), 0, 2, 2000, uintptr(unsafe.Pointer(&actual))); ok == 0 || actual == 0 {
			t.Fatalf("%s: WM_GETICON(%d) returned %#x: %v", name, kind, actual, err)
		}
		want := createTaskbarIcon(size, taskbarColor(id), taskbarLabel(name))
		defer destroyTaskbarIcon(want)
		if !bytes.Equal(taskbarIconPixels(t, actual, size), taskbarIconPixels(t, want, size)) {
			t.Fatalf("%s: window icon %d differs from the instance badge", name, size)
		}
	}
}

func taskbarIconPixels(t *testing.T, icon uintptr, size int32) []byte {
	t.Helper()
	var info iconInfo
	if ok, _, err := user32.NewProc("GetIconInfo").Call(icon, uintptr(unsafe.Pointer(&info))); ok == 0 {
		t.Fatal("GetIconInfo", err)
	}
	defer procDeleteObject.Call(info.HbmColor)
	defer procDeleteObject.Call(info.HbmMask)
	// Ask for one extra byte so a larger bitmap cannot silently be truncated.
	pixels := make([]byte, 4*size*size+1)
	n, _, err := gdi32.NewProc("GetBitmapBits").Call(info.HbmColor, uintptr(len(pixels)), uintptr(unsafe.Pointer(&pixels[0])))
	if n != uintptr(len(pixels)-1) {
		t.Fatalf("expected %d-pixel 32-bit icon, read %d bytes: %v", size, n, err)
	}
	return pixels[:n]
}
