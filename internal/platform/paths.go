package platform

import (
	"fmt"
	"os"
	"path/filepath"
)

// Paths is the green/portable layout. Nothing outside DataDir should be
// written by the application; the only exception is WebView2's own runtime
// installation, which we only detect and never modify.
type Paths struct {
	ExecutableDir      string
	DataDir            string
	WebView2Dir        string
	BrowserWebView2Dir string
	LogsDir            string
}

// Resolve derives paths from the running executable.
func Resolve() (Paths, error) {
	exe, err := os.Executable()
	if err != nil {
		return Paths{}, fmt.Errorf("resolve executable: %w", err)
	}
	return ResolveWithExecutable(exe)
}

// ResolveWithExecutable is the testable form. SHANSHUI_DATA_DIR is an explicit
// test/portable override; when unset, data lives under <exe>/data.
func ResolveWithExecutable(exe string) (Paths, error) {
	exeAbs, err := filepath.Abs(exe)
	if err != nil {
		return Paths{}, fmt.Errorf("absolute executable path: %w", err)
	}
	exeDir := filepath.Dir(exeAbs)
	dataDir := os.Getenv("SHANSHUI_DATA_DIR")
	if dataDir == "" {
		dataDir = filepath.Join(exeDir, "data")
	}
	dataAbs, err := filepath.Abs(dataDir)
	if err != nil {
		return Paths{}, fmt.Errorf("absolute data path: %w", err)
	}
	return Paths{
		ExecutableDir:      exeDir,
		DataDir:            dataAbs,
		WebView2Dir:        filepath.Join(dataAbs, "webview2"),
		BrowserWebView2Dir: filepath.Join(dataAbs, "webview2-browser"),
		LogsDir:            filepath.Join(dataAbs, "logs"),
	}, nil
}

// Ensure creates the writable portable layout.
func (p Paths) Ensure() error {
	for _, dir := range []string{p.DataDir, p.WebView2Dir, p.BrowserWebView2Dir, p.LogsDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return fmt.Errorf("create %s: %w", dir, err)
		}
	}
	return nil
}

// WebView2Path resolves an optional override relative to DataDir.
func (p Paths) WebView2Path(override string) string {
	if override == "" {
		return p.WebView2Dir
	}
	if filepath.IsAbs(override) {
		return override
	}
	return filepath.Join(p.DataDir, override)
}
