//go:build windows

package browserhost

import (
	"image"
	"image/color"
	"image/png"
	"os"
	"runtime"
	"testing"
	"unsafe"
)

func TestTaskbarIconPreview(t *testing.T) {
	if os.Getenv("SHANSHUI_TASKBAR_PREVIEW") == "" {
		t.Skip("set SHANSHUI_TASKBAR_PREVIEW=1")
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	for _, item := range []struct{ file, id, name string }{
		{"taskbar-a.png", "tunnel-a", "飞机"},
		{"taskbar-b.png", "tunnel-b", "山水"},
		{"taskbar-c.png", "tunnel-c", "A6"},
	} {
		renderTaskbarIconPreview(t, item.id, item.name, "../../build/"+item.file)
	}
}

func renderTaskbarIconPreview(t *testing.T, id, name, path string) {
	t.Helper()
	icon := createTaskbarIcon(32, taskbarColor(id), taskbarLabel(name))
	if icon == 0 {
		t.Fatal("create icon failed")
	}
	defer destroyTaskbarIcon(icon)
	screen, _, _ := procGetDC.Call(0)
	if screen == 0 {
		t.Fatal("screen dc")
	}
	defer procReleaseDC.Call(0, screen)
	mem, _, _ := procCreateCompatibleDC.Call(screen)
	if mem == 0 {
		t.Fatal("mem dc")
	}
	defer procDeleteDC.Call(mem)
	info := bitmapInfo{Header: bitmapInfoHeader{
		Size: uint32(unsafe.Sizeof(bitmapInfoHeader{})), Width: 32, Height: -32,
		Planes: 1, BitCount: 32, Compression: 0,
	}}
	var bits unsafe.Pointer
	bitmap, _, _ := procCreateDIBSection.Call(screen, uintptr(unsafe.Pointer(&info)), 0, uintptr(unsafe.Pointer(&bits)), 0, 0)
	if bitmap == 0 || bits == nil {
		t.Fatal("dib")
	}
	defer procDeleteObject.Call(bitmap)
	old, _, _ := procSelectObject.Call(mem, bitmap)
	defer procSelectObject.Call(mem, old)
	fillRect(mem, rect{0, 0, 32, 32}, colorRef(245, 245, 245))
	procDrawIconEx.Call(mem, 0, 0, icon, 32, 32, 0, 0, 3)
	img := image.NewNRGBA(image.Rect(0, 0, 32, 32))
	src := unsafe.Slice((*byte)(bits), 32*32*4)
	for i := 0; i < len(src); i += 4 {
		img.SetNRGBA((i/4)%32, (i/4)/32, color.NRGBA{R: src[i+2], G: src[i+1], B: src[i], A: 255})
	}
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, img); err != nil {
		t.Fatal(err)
	}
}
