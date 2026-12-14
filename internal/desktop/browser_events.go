package desktop

import (
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserclient"
	"github.com/wailsapp/wails/v3/pkg/application"
)

var publicChallengeCode = regexp.MustCompile(`^browser: 网页报告 Cloudflare Turnstile 验证失败，错误码 [0-9]{6}$`)

// Browser and content processes share stderr. Forward only known diagnostic
// shapes; a Gecko warning can include a page URL, page text or a profile path.
func browserDiagnostic(line string) string {
	event, ok := parseLogLine(line)
	if !ok {
		return ""
	}
	switch {
	case publicChallengeCode.MatchString(event.Text), event.Text == "browser: 网页报告 Cloudflare Turnstile 验证组件初始化失败":
		return event.Text
	case strings.HasPrefix(event.Text, "mullvad control closed:"):
		return "浏览器内核控制连接已关闭"
	case strings.Contains(event.Text, "Failed to launch") && strings.Contains(event.Text, "subprocess"):
		return "浏览器内核子进程启动失败"
	default:
		return ""
	}
}

func (d *desktopApp) watchBrowserAddSiteRequests(host *browserclient.Host) {
	for draft := range host.AddSiteRequests() {
		address, err := url.Parse(draft.URL)
		if err != nil || (address.Scheme != "http" && address.Scheme != "https") || address.Hostname() == "" {
			continue
		}
		d.browserMu.Lock()
		key, open := d.browserTunnelHost[draft.BrowserID]
		slot := d.browserHosts[key]
		current := open && slot != nil && slot.host == host && slot.browserID == draft.BrowserID
		d.browserMu.Unlock()
		if current {
			application.InvokeAsync(func() {
				d.showMain()
				d.mainWindow.DispatchWailsEvent(&application.CustomEvent{Name: "browser:add-site-request", Data: draft})
			})
		}
	}
}

// emitBrowserEvent publishes a short-lived browser timeline event. The
// browserhost child and the main process both use browser IDs as identities.
func (d *desktopApp) emitBrowserEvent(browserID, level, text string) {
	if d == nil || d.app == nil || browserID == "" || text == "" {
		return
	}
	d.app.Event.Emit("browser:event", map[string]any{
		"id": browserID, "time": time.Now().Format("15:04:05"),
		"level": level, "text": text,
	})
}
