//go:build windows

package browserhost

import (
	"math"
	"time"
	"unsafe"
)

const progressCycle = 1650 * time.Millisecond

var clientAnimation = user32.NewProc("SystemParametersInfoW")

func clientMotionEnabled() bool {
	var motion int32
	clientAnimation.Call(0x1042, 0, uintptr(unsafe.Pointer(&motion)), 0) // SPI_GETCLIENTAREAANIMATION
	return motion != 0
}

func (w *TunnelWindow) tickProgressMark(hwnd uintptr, area rect, started time.Time) {
	// Only redraw the 86x37 mark, not the whole window.
	hdc, _, _ := procGetDC.Call(hwnd)
	if hdc != 0 {
		w.paintProgressMark(hdc, area, started, true)
		procReleaseDC.Call(hwnd, hdc)
	}
}

func (w *TunnelWindow) paintBrowserProgress(hdc uintptr, r rect, started time.Time, motion bool, label string) {
	bg := uint32(0xfafafa)
	if w.dark {
		bg = 0
	}
	fillRect(hdc, r, bg)
	if label == "" {
		return
	}
	w.paintProgressMark(hdc, r, started, motion)
	r.Top = (r.Top+r.Bottom)/2 + w.s(13)
	r.Bottom = r.Top + w.s(22)
	r.Left += w.s(12)
	r.Right -= w.s(12)
	drawTextLine(hdc, r, label, w.fontHeight(10), 400, chromeFace, w.chromeTheme().secondary, dtCenter|dtEndEllipsis)
}

// Opaque, antialiased ridgelines are drawn natively; no web document is needed.
func (w *TunnelWindow) paintProgressMark(hdc uintptr, r rect, started time.Time, motion bool) {
	width, height := w.s(86), w.s(37)
	x, y := (r.Left+r.Right-width)/2, (r.Top+r.Bottom)/2-w.s(34)
	bg, far, near, glint := uint32(0xfafafa), uint32(0xd2d2d2), uint32(0x929292), uint32(0x484848)
	if w.dark {
		bg, far, near, glint = 0, 0x363636, 0x787878, 0xdfdfdf
	}
	light := 0.55
	if motion {
		light = 1.55*float64(time.Since(started)%progressCycle)/float64(progressCycle) - 0.22
	}
	if int32(len(w.progressPixels)) != width*height {
		w.progressPixels = make([]uint32, width*height)
	}
	pixels := w.progressPixels
	for i := range pixels {
		pixels[i] = bg
	}
	ridge := func(points [][2]float64, stroke uint32, lit bool) {
		for i := 1; i < len(points); i++ {
			a, b := points[i-1], points[i]
			for col := int(math.Ceil(a[0]*float64(width) - .5)); col < int(math.Ceil(b[0]*float64(width)-.5)); col++ {
				u := (float64(col) + .5) / float64(width)
				cy := (a[1]+(b[1]-a[1])*(u-a[0])/(b[0]-a[0]))*float64(height) - .5
				color := stroke
				if lit {
					color = mixRGB(color, glint, max(0, 1-math.Abs(u-light)/.19))
				}
				half := 1.1 * float64(height) / 37
				for row := max(0, int(math.Floor(cy-half))); row <= min(int(height)-1, int(math.Ceil(cy+half))); row++ {
					k := row*int(width) + col
					pixels[k] = mixRGB(pixels[k], color, min(1, max(0, half+.5-math.Abs(float64(row)-cy))))
				}
			}
		}
	}
	ridge([][2]float64{{.18, .84}, {.34, .53}, {.43, .63}, {.59, .30}, {.77, .66}, {.85, .52}, {.98, .84}}, far, false)
	ridge([][2]float64{{0, .85}, {.22, .37}, {.36, .61}, {.57, .10}, {.76, .47}, {.85, .33}, {1, .65}}, near, true)
	drawRGBPixels(hdc, x, y, width, height, pixels)
}
