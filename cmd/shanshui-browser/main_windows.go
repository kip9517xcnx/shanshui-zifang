//go:build windows

// ShanShui launches this browser with a private control pipe and a single
// browser identity. Gecko owns its top-level window and internal pages.
package main

import (
	"os"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserhost"
)

func main() {
	os.Exit(browserhost.RunStandaloneCommand(os.Args[1:], os.Stdin, os.Stdout, os.Stderr))
}
