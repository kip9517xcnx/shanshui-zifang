//go:build !windows

package sshkeys

import "os"

func availableLocally(info os.FileInfo) bool { return info.Mode()&os.ModeSymlink == 0 }
