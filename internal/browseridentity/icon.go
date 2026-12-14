package browseridentity

import (
	"hash/fnv"
	"image/color"
)

// IconLabel and IconColor are shared by the Windows taskbar and the manager.
// The palette stays tied to the browser ID across renames and route changes.
func IconLabel(name string) string {
	for _, r := range name {
		if r == ' ' || r == '\t' || r == '\n' || r == '\r' {
			continue
		}
		return string(r)
	}
	return "山"
}

func IconColor(browserID string) color.RGBA {
	h := fnv.New32a()
	_, _ = h.Write([]byte(browserID))
	palette := [...]color.RGBA{
		{0, 103, 192, 255},
		{16, 124, 16, 255},
		{196, 43, 28, 255},
		{194, 90, 0, 255},
		{112, 50, 160, 255},
		{0, 120, 120, 255},
		{181, 45, 120, 255},
		{120, 80, 40, 255},
		{60, 70, 180, 255},
		{90, 120, 20, 255},
		{0, 120, 180, 255},
		{150, 50, 70, 255},
	}
	return palette[h.Sum32()%uint32(len(palette))]
}
