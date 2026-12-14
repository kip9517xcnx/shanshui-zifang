//go:build !windows

package torruntime

import "os/exec"

func hideWindow(*exec.Cmd) {}
