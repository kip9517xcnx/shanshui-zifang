//go:build windows

package platform

import (
	"strconv"
	"testing"
)

func TestStartupEntryOwnership(t *testing.T) {
	for _, exe := range []string{`D:\山水 软件\shanshui.exe`, `\\server\share\山水\shanshui.exe`} {
		for _, saved := range []string{exe, `"` + exe + `"`, strconv.Quote(exe)} {
			if !ownsStartupEntry(saved, exe) {
				t.Fatal("missed this installation's entry", saved)
			}
		}
		if ownsStartupEntry(`"E:\another\shanshui.exe"`, exe) || ownsStartupEntry(`"`+exe+`" --other`, exe) {
			t.Fatal("matched another installation or custom entry")
		}
	}
}
