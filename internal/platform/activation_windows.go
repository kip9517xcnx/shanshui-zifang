//go:build windows

package platform

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"golang.org/x/sys/windows"
)

const activationEventPrefix = "Local\\ShanShuiActivate-"

func activationName(dataDir string) string {
	sum := sha256.Sum256([]byte(strings.ToLower(dataDir)))
	return activationEventPrefix + hex.EncodeToString(sum[:8])
}

// CreateActivationEvent creates/opens the auto-reset event used to ask the
// running instance to reveal its main window. The first instance keeps the
// handle and waits on it.
func CreateActivationEvent(dataDir string) (windows.Handle, error) {
	namePtr, err := windows.UTF16PtrFromString(activationName(dataDir))
	if err != nil {
		return 0, fmt.Errorf("activation event name: %w", err)
	}
	handle, err := windows.CreateEvent(nil, 0, 0, namePtr)
	if err != nil {
		return 0, fmt.Errorf("create activation event: %w", err)
	}
	return handle, nil
}

// SignalActivation asks an already-running instance to show its window.
func SignalActivation(dataDir string) bool {
	namePtr, err := windows.UTF16PtrFromString(activationName(dataDir))
	if err != nil {
		return false
	}
	handle, err := windows.OpenEvent(0x0002, false, namePtr) // EVENT_MODIFY_STATE
	if err != nil {
		return false
	}
	defer windows.CloseHandle(handle)
	return windows.SetEvent(handle) == nil
}

// WaitActivation blocks until the event is signaled or the handle is closed.
func WaitActivation(handle windows.Handle) bool {
	event, err := windows.WaitForSingleObject(handle, windows.INFINITE)
	if err != nil {
		return false
	}
	return event == windows.WAIT_OBJECT_0
}

// SignalActivationWithRetry tolerates the first instance still creating its
// event while the user starts a second copy immediately.
func SignalActivationWithRetry(dataDir string) bool {
	for i := 0; i < 20; i++ {
		if SignalActivation(dataDir) {
			return true
		}
		time.Sleep(50 * time.Millisecond)
	}
	return false
}

func CloseActivation(handle windows.Handle) {
	if handle != 0 {
		_ = windows.CloseHandle(handle)
	}
}
