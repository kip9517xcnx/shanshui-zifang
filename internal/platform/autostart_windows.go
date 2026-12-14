//go:build windows

package platform

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const autoStartValueName = "ShanShui"

// SetLaunchAtLogin registers or removes the per-user Run entry. It is opt-in
// only. Removing a stale value is restricted to this installation.
func SetLaunchAtLogin(enabled bool, executable string) error {
	if os.Getenv("SHANSHUI_TEST") == "1" {
		return nil
	}
	key, err := registry.OpenKey(registry.CURRENT_USER, `Software\Microsoft\Windows\CurrentVersion\Run`, registry.SET_VALUE|registry.QUERY_VALUE)
	if err != nil {
		return fmt.Errorf("open Run key: %w", err)
	}
	defer key.Close()
	if !enabled {
		value, _, err := key.GetStringValue(autoStartValueName)
		if err == registry.ErrNotExist {
			return nil
		}
		if err != nil {
			return err
		}
		if !ownsStartupEntry(value, executable) {
			return nil
		}
		if err := key.DeleteValue(autoStartValueName); err != nil && err != registry.ErrNotExist {
			return fmt.Errorf("remove autostart: %w", err)
		}
		return nil
	}
	if strings.TrimSpace(executable) == "" {
		return fmt.Errorf("executable path is empty")
	}
	if err := key.SetStringValue(autoStartValueName, "\""+executable+"\""); err != nil {
		return fmt.Errorf("set autostart: %w", err)
	}
	return nil
}

// Older builds stored Go string quoting, including an escaped UNC prefix.
func ownsStartupEntry(value, executable string) bool {
	return strings.EqualFold(value, strconv.Quote(executable)) ||
		strings.EqualFold(filepath.Clean(strings.Trim(value, `"`)), filepath.Clean(executable))
}
