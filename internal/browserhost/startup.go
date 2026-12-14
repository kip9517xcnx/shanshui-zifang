//go:build windows

package browserhost

import (
	"fmt"
	"log"
	"strings"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
)

func (w *TunnelWindow) browserOperationsPaused() bool {
	return w.starting || w.sessionPromptVisible || w.restoringSession
}

func (w *TunnelWindow) homeProgress() (title, message string, spinning bool) {
	switch {
	case w.restoringSession:
		return "正在恢复标签", "恢复完成后即可访问预设。", true
	case w.starting:
		if p, ok := strings.CutPrefix(w.status, "tor-connecting:"); ok {
			return "正在连接 Tor", "正在建立线路 · " + p + "%", true
		}
		switch w.status {
		case "waiting":
			return "等待确认主机指纹", "请在山水·子房主窗口确认服务器指纹。", false
		case "failed":
			return "连接失败", "请在山水·子房主窗口查看链路状态。", false
		case "stopped":
			return "连接未就绪", "请在山水·子房主窗口查看链路状态。", false
		case "initial-retry":
			return "正在重试连接", "连接成功后将继续打开浏览器。", true
		case "retrying":
			return "正在重连", "链路恢复后将继续打开浏览器。", true
		default:
			return "正在连接", "链路就绪后将继续打开浏览器。", true
		}
	default:
		return "", "", false
	}
}

func (w *TunnelWindow) homeHTML() string {
	title, message, spinning := w.homeProgress()
	if title == "" {
		return homePageHTML(w.name, tunnelStatusLabel(w.status), w.home, w.homeError, w.dark)
	}
	indicator := ""
	if spinning {
		indicator = `<div class="spinner" aria-hidden="true"></div>`
	}
	return browserDocument(title, "centered", `<main class="progress" role="status">`+indicator+`<h1>`+htmlEscape(title)+`</h1><p>`+htmlEscape(message)+`</p></main>`, w.dark)
}

func (w *TunnelWindow) restoreSessionTabs(tabs []browserprotocol.RestoreTab) (restoreErr error) {
	if w.starting || w.closed {
		return fmt.Errorf("浏览器启动尚未完成")
	}
	w.sessionPromptVisible = false
	w.restoringSession = true
	w.homeError = ""
	w.refreshHome()
	w.layout()
	defer func() {
		w.restoringSession = false
		if w.closed {
			return
		}
		w.refreshHome()
		w.layout()
		if restoreErr == nil {
			w.emitTabsSnapshot()
		}
	}()

	start := len(w.tabs)
	var firstError error
	for _, saved := range tabs {
		opts := w.tabPageOptions(w.tabs[0])
		opts.SiteID, opts.PermissionOrigin = saved.SiteID, saved.PermissionOrigin
		opts.KeepLogin, opts.Permissions, opts.AllowWebRTC = saved.KeepLogin, saved.Permissions, saved.AllowWebRTC
		tab, err := w.createTab(saved.Name, saved.URL, opts)
		if w.closed {
			return fmt.Errorf("浏览器窗口已关闭")
		}
		if tab != nil && tab.closed {
			continue
		}
		if err != nil {
			if firstError == nil {
				firstError = err
			}
			log.Printf("restore browser tab %q: %v", saved.Name, err)
			continue
		}
		if tab.url == "" {
			tab.url = saved.URL
		}
	}
	if firstError != nil {
		w.homeError = "恢复标签失败：" + firstError.Error()
		if len(w.tabs) == start {
			return fmt.Errorf("恢复标签失败：%w", firstError)
		}
	}
	// Selecting a Gecko tab pumps native input and paint messages. Publish the strip afterwards.
	w.activateTab(len(w.tabs) - 1)
	return nil
}
