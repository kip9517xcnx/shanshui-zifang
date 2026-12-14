//go:build windows

package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"

	"golang.org/x/sys/windows"
)

// AcquireSingleInstance takes a named mutex derived from the data directory.
// The mutex is released automatically by Windows when the process exits.
func AcquireSingleInstance(dataDir string) (release func(), alreadyRunning bool, err error) {
	sum := sha256.Sum256([]byte(strings.ToLower(dataDir)))
	name := "Local\\ShanShui-" + hex.EncodeToString(sum[:8])
	namePtr, err := windows.UTF16PtrFromString(name)
	if err != nil {
		return nil, false, fmt.Errorf("mutex name: %w", err)
	}
	handle, err := windows.CreateMutex(nil, false, namePtr)
	if err == windows.ERROR_ALREADY_EXISTS {
		if handle != 0 {
			windows.CloseHandle(handle)
		}
		return nil, true, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("CreateMutex: %w", err)
	}
	return func() { _ = windows.CloseHandle(handle) }, false, nil
}
