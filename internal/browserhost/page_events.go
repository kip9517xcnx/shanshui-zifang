//go:build windows

package browserhost

import (
	com "github.com/shanshuiapi/shanshui-zifang/internal/webview2/com"
	"golang.org/x/sys/windows"
)

type sourceChangedHandler struct {
	page *Page
}

func (h *sourceChangedHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}

func (h *sourceChangedHandler) AddRef() uintptr {
	return 1
}

func (h *sourceChangedHandler) Release() uintptr {
	return 1
}

// SourceChanged covers redirects and SPA history updates, so the address bar
// follows the live document URL even without a full navigation.
func (h *sourceChangedHandler) SourceChanged(_ *com.ICoreWebView2, _ *com.ICoreWebView2SourceChangedEventArgs) uintptr {
	if h != nil && h.page != nil {
		h.page.notifyState()
	}
	return 0
}

type documentTitleHandler struct {
	page *Page
}

func (h *documentTitleHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}

func (h *documentTitleHandler) AddRef() uintptr {
	return 1
}

func (h *documentTitleHandler) Release() uintptr {
	return 1
}

func (h *documentTitleHandler) DocumentTitleChanged(_ *com.ICoreWebView2, _ *com.IUnknown) uintptr {
	if h != nil && h.page != nil {
		h.page.notifyTitle()
	}
	return 0
}

// notifyTitle reads the current document title and forwards it to the window
// that owns the tab.
func (p *Page) notifyTitle() {
	if p == nil || p.webview == nil || p.onTitle == nil {
		return
	}
	if p.remote != nil && !p.internalPage {
		// This title belongs to the hidden internal renderer, not to Gecko.
		return
	}
	title, err := p.webview.GetDocumentTitle()
	if err != nil {
		return
	}
	p.onTitle(title)
}

func isConnectionFailure(status com.COREWEBVIEW2_WEB_ERROR_STATUS) bool {
	switch status {
	case com.COREWEBVIEW2_WEB_ERROR_STATUS_SERVER_UNREACHABLE,
		com.COREWEBVIEW2_WEB_ERROR_STATUS_TIMEOUT,
		com.COREWEBVIEW2_WEB_ERROR_STATUS_CONNECTION_ABORTED,
		com.COREWEBVIEW2_WEB_ERROR_STATUS_CONNECTION_RESET,
		com.COREWEBVIEW2_WEB_ERROR_STATUS_DISCONNECTED,
		com.COREWEBVIEW2_WEB_ERROR_STATUS_CANNOT_CONNECT,
		com.COREWEBVIEW2_WEB_ERROR_STATUS_HOST_NAME_NOT_RESOLVED,
		com.COREWEBVIEW2_WEB_ERROR_STATUS_REDIRECT_FAILED:
		return true
	default:
		return false
	}
}

type navigationCompletedHandler struct {
	page *Page
}

func (h *navigationCompletedHandler) QueryInterface(uintptr, uintptr) uintptr {
	return uintptr(windows.E_NOINTERFACE)
}

func (h *navigationCompletedHandler) AddRef() uintptr {
	return 1
}

func (h *navigationCompletedHandler) Release() uintptr {
	return 1
}

func (h *navigationCompletedHandler) NavigationCompleted(_ *com.ICoreWebView2, args *com.ICoreWebView2NavigationCompletedEventArgs) uintptr {
	if h != nil && h.page != nil {
		// The internal renderer can finish a cancelled prompt after Mullvad resumes.
		if h.page.remote != nil && !h.page.internalPage {
			return 0
		}
		h.page.loading.Store(false)
		if args != nil {
			if success, err := args.GetIsSuccess(); err == nil && !success && !h.page.internalPage {
				if status, statusErr := args.GetWebErrorStatus(); statusErr == nil && isConnectionFailure(status) {
					// While the link is down the corner notice owns the UX; do not
					// replace the page with a full error document.
					show := true
					if h.page.host != nil {
						if window := h.page.host.tunnelWindows[h.page.tunnelID]; window != nil {
							if window.status != "connected" && window.status != "local" {
								show = false
							}
						}
					}
					if show {
						h.page.showLoadFailure(h.page.lastNavigationURL, h.page.lastGet, h.page.networkFailure(false), nil)
					}
				}
			}
		}
		h.page.notifyState()
		h.page.notifyTitle()
	}
	return 0
}
