//go:build windows

package browserhost

import (
	"fmt"
	"time"

	com "github.com/shanshuiapi/shanshui-zifang/internal/webview2/com"
	"golang.org/x/sys/windows"
)

type executeScriptResult struct {
	ch     chan struct{}
	result string
}

func (h *executeScriptResult) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}
func (h *executeScriptResult) AddRef() uintptr  { return 1 }
func (h *executeScriptResult) Release() uintptr { return 1 }
func (h *executeScriptResult) ExecuteScriptCompleted(_ uintptr, result string) uintptr {
	h.result = result
	close(h.ch)
	return 0
}

func (p *Page) executeScript(script string) (string, error) {
	if p == nil || p.closed.Load() {
		return "", fmt.Errorf("page is closed")
	}
	if p.remote != nil && !p.internalPage {
		return p.executeMullvadScript(script)
	}
	if p.webview == nil {
		return "", fmt.Errorf("page has no active document")
	}
	handler := &executeScriptResult{ch: make(chan struct{})}
	comHandler := com.NewICoreWebView2ExecuteScriptCompletedHandler(handler)
	if err := p.webview.ExecuteScript(script, comHandler); err != nil {
		return "", err
	}
	timeout := time.NewTimer(5 * time.Second)
	defer timeout.Stop()
	for {
		select {
		case <-handler.ch:
			return handler.result, nil
		case <-timeout.C:
			return "", fmt.Errorf("ExecuteScript timed out")
		default:
			if !pumpOnce() {
				time.Sleep(2 * time.Millisecond)
			}
		}
	}
}
