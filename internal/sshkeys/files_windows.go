//go:build windows

package sshkeys

import (
	"os"
	"syscall"

	"golang.org/x/sys/windows"
)

// Walking the profile must not hydrate a cloud placeholder or enter a junction.
func availableLocally(info os.FileInfo) bool {
	attributes := info.Sys().(*syscall.Win32FileAttributeData).FileAttributes
	return attributes&(windows.FILE_ATTRIBUTE_OFFLINE|windows.FILE_ATTRIBUTE_REPARSE_POINT|windows.FILE_ATTRIBUTE_RECALL_ON_OPEN|windows.FILE_ATTRIBUTE_RECALL_ON_DATA_ACCESS) == 0
}
