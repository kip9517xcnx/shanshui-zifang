package platform

import (
	"fmt"
	"strings"

	"github.com/wailsapp/go-webview2/webviewloader"
)

// MinimumWebView2Version is the oldest evergreen runtime we support. The
// current Windows 10/11 runtime is much newer; this is a conservative floor.
const MinimumWebView2Version = "109.0.1518.78"

type WebView2Runtime struct {
	Installed bool
	Version   string
	Error     error
}

func (r WebView2Runtime) FriendlyError() string {
	if r.Installed {
		return ""
	}
	if r.Error != nil {
		return fmt.Sprintf("未检测到可用的 WebView2 Runtime。\n\n山水·子房需要 Microsoft Edge WebView2 Runtime 才能显示界面。\n请安装 WebView2 Runtime 后重试。\n\n详情：%v", r.Error)
	}
	return "未检测到可用的 WebView2 Runtime。\n\n山水·子房需要 Microsoft Edge WebView2 Runtime 才能显示界面。\n请安装 WebView2 Runtime 后重试。"
}

// DetectWebView2Runtime checks the installed evergreen runtime via the
// WebView2 loader. It never installs or modifies the runtime.
func DetectWebView2Runtime() WebView2Runtime {
	version, err := webviewloader.GetAvailableCoreWebView2BrowserVersionString("")
	if err != nil {
		return WebView2Runtime{Installed: false, Error: err}
	}
	version = strings.TrimSpace(version)
	if version == "" {
		return WebView2Runtime{Installed: false, Error: fmt.Errorf("WebView2 loader returned an empty version")}
	}
	if cmp, err := webviewloader.CompareBrowserVersions(version, MinimumWebView2Version); err == nil && cmp < 0 {
		return WebView2Runtime{
			Installed: false,
			Version:   version,
			Error:     fmt.Errorf("WebView2 Runtime 版本过低：%s（最低要求 %s）", version, MinimumWebView2Version),
		}
	}
	return WebView2Runtime{Installed: true, Version: version}
}
