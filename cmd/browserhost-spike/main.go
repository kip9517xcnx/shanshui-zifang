//go:build windows

package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"path/filepath"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserhost"
	"github.com/shanshuiapi/shanshui-zifang/internal/platform"
)

func main() {
	userData := flag.String("user-data", "", "WebView2 user data folder (temporary test directory)")
	resultPath := flag.String("result", "", "path to write the self-test JSON result")
	control := flag.Bool("control", false, "run the long-lived line-delimited JSON control loop on stdin/stdout")
	visible := flag.Bool("visible", false, "show browserhost windows on the desktop (control mode)")
	flag.Parse()

	if *userData == "" {
		*userData = os.Getenv("SHANSHUI_TEST_DIR")
	}
	if *userData == "" {
		paths, err := platform.Resolve()
		if err != nil {
			fmt.Fprintln(os.Stderr, "resolve data root:", err)
			os.Exit(2)
		}
		if err := paths.Ensure(); err != nil {
			fmt.Fprintln(os.Stderr, "create data root:", err)
			os.Exit(2)
		}
		*userData = paths.BrowserWebView2Dir
	}
	if err := os.MkdirAll(*userData, 0o755); err != nil {
		fmt.Fprintln(os.Stderr, "create test dir:", err)
		os.Exit(2)
	}

	if *control {
		if err := browserhost.RunControl(context.Background(), *userData, os.Stdin, os.Stdout, browserhost.WithVisible(*visible)); err != nil {
			os.Exit(1)
		}
		return
	}

	if *resultPath == "" {
		*resultPath = filepath.Join(*userData, "browserhost-selftest-result.json")
	}
	result := browserhost.RunSelfTest(context.Background(), *userData)
	if err := browserhost.WriteResult(*resultPath, result); err != nil {
		fmt.Fprintln(os.Stderr, "write result:", err)
		os.Exit(2)
	}
	if !result.OK {
		os.Exit(1)
	}
}
