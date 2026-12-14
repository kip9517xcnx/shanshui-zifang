//go:build windows

package browserhost

import "strings"

type failureKind int

const (
	siteUnavailable failureKind = iota
	routeUnavailable
	engineUnavailable
)

type pageLoadFailure struct {
	url                   string
	kind                  failureKind
	canRetry, manualRetry bool
	openingPreset         bool
}

func (f *pageLoadFailure) retryPending(status string) bool {
	return f != nil && f.canRetry && (f.manualRetry || (f.kind == routeUnavailable && status == "connected"))
}

func (p *Page) routeDown() bool {
	if p.host == nil {
		return false
	}
	w := p.host.tunnelWindows[p.tunnelID]
	return w != nil && w.status != "" && w.status != "local" && w.status != "connected"
}

func (p *Page) networkFailure(interrupted bool) failureKind {
	if interrupted || p.routeDown() {
		return routeUnavailable
	}
	return siteUnavailable
}

func (p *Page) showLoadFailure(target string, get bool, kind failureKind, cause error) {
	if p.closed.Load() || p.siteName == "__home__" {
		return
	}
	title, reason := "网站未能打开", "目标网站没有响应或连接失败。"
	if kind == routeUnavailable {
		title, reason = "连接中断", "链路恢复后会自动重试。"
	}
	if kind == engineUnavailable {
		title, reason = "浏览器内核未就绪", "与浏览器内核的连接已中断。"
		if cause != nil {
			reason = cause.Error()
		}
	}
	if !get {
		title, reason = "请求结果未确认", "这次请求不会重新发送。请返回原页面确认结果，再决定是否提交。"
	}
	p.failure = &pageLoadFailure{url: target, kind: kind, canRetry: get, openingPreset: p.isOpeningPreset()}
	p.loading.Store(false)
	p.internalPage = true
	_ = p.NavigateToString(connectionLostHTML(target, title, reason, get, p.darkChrome()))
	p.notifyState()
}

func (p *Page) retryLastNavigation() {
	f := p.failure
	if f == nil || !f.canRetry || p.closed.Load() {
		return
	}
	p.failure = nil // Consume this retry before a nested window message can repeat it.
	if f.openingPreset {
		p.beginPresetOpening()
	}
	var err error
	if p.remote != nil {
		err = p.navigateMullvad(f.url, true)
	} else {
		err = p.Navigate(f.url)
	}
	if err != nil && !p.closed.Load() {
		p.showLoadFailure(f.url, true, engineUnavailable, err)
	}
}

func (h *Host) processPendingRetries() {
	for _, w := range h.tunnelWindows {
		for _, tab := range w.tabs {
			if p := tab.page; p != nil && p.failure.retryPending(w.status) {
				p.retryLastNavigation()
			}
		}
	}
}

// Keep the fragment from the document URL when matching a network request.
// Queries, ports and paths must match; two distinct requests are not interchangeable.
func sameRequestURL(a, b string) bool {
	left, _, _ := strings.Cut(a, "#")
	right, _, _ := strings.Cut(b, "#")
	return left != "" && left == right
}

// Requests are intercepted before they reach the proxy. Keep their real method
// and navigation ID separate from the last successfully displayed document.
type mullvadNavigation struct {
	id, url, method  string
	routeInterrupted bool
}

func (n *mullvadNavigation) track(id, target, method string, down bool) {
	if id != n.id {
		*n = mullvadNavigation{id: id}
	}
	if !sameRequestURL(n.url, target) || strings.Contains(target, "#") {
		n.url = target
	}
	if method != "" && (n.method == "" || n.method == "GET") {
		n.method = method
	}
	n.routeInterrupted = n.routeInterrupted || down
}
