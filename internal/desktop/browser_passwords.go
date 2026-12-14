package desktop

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browseridentity"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserpasswords"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvadruntime"
	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/wailsapp/wails/v3/pkg/application"
)

// BrowserPasswordView is metadata for one password in the selected browser profile. The password itself is only sent by an explicit reveal.
type BrowserPasswordView struct {
	ID       string `json:"id"`
	Origin   string `json:"origin"`
	Host     string `json:"host"`
	Username string `json:"username"`
	LastUsed string `json:"lastUsed,omitempty"`
	SiteName string `json:"siteName,omitempty"`
}

type passwordAction struct {
	ID   string `json:"id"`
	Copy string `json:"copy,omitempty"`
}

// A copy returns only its outcome. Plaintext is sent to the dialog only for Show.
func passwordActionReply(action passwordAction, entries []BrowserPasswordView, reveal func(string) (string, error), writeClipboard func(string) bool) map[string]string {
	reply := map[string]string{"id": action.ID}
	var value string
	if action.Copy != "" {
		reply["copy"] = action.Copy
	}
	switch action.Copy {
	case "username":
		for _, entry := range entries {
			if entry.ID == action.ID {
				value = entry.Username
				break
			}
		}
		if value == "" {
			reply["error"] = "这条记录没有可复制的账号"
			return reply
		}
	case "", "password":
		password, err := reveal(action.ID)
		if err != nil {
			reply["error"] = err.Error()
			return reply
		}
		if action.Copy == "" {
			reply["password"] = password
			return reply
		}
		value = password
	default:
		reply["error"] = "未知的复制项"
		return reply
	}
	if !writeClipboard(value) {
		reply["error"] = "无法写入剪贴板，请重试"
		return reply
	}
	return map[string]string{"id": action.ID, "copied": action.Copy}
}

// Each dialog opens one private stream. Only its first frame selects a browser.
func (d *desktopApp) handleBrowserPasswords(stream *application.StreamConn) {
	defer stream.Close()
	if d.mainWindow == nil || stream.Window() != d.mainWindow {
		return
	}
	var open struct {
		BrowserID string `json:"browserId"`
	}
	if stream.ReceiveJSON(&open) != nil {
		return
	}
	exe, err := os.Executable()
	if err != nil {
		_ = stream.SendJSON(map[string]string{"error": err.Error()})
		return
	}
	runtimeDir := mullvadruntime.Directory(filepath.Dir(exe))
	var entries []BrowserPasswordView
	var action passwordAction
	for {
		profileDir, store, err := d.passwordProfile(stream.Window(), open.BrowserID)
		if err != nil {
			_ = stream.SendJSON(map[string]string{"error": err.Error()})
			return
		}
		var reply any
		if action.ID == "" {
			entries, err = browserPasswordViews(open.BrowserID, profileDir, runtimeDir, store.Sites())
			if err != nil {
				_ = stream.SendJSON(map[string]string{"error": err.Error()})
				return
			}
			reply = map[string]any{"entries": entries}
		} else {
			reply = passwordActionReply(action, entries, func(id string) (string, error) {
				return browserpasswords.RevealMullvad(profileDir, runtimeDir, id)
			}, d.app.Clipboard.SetText)
		}
		if stream.SendJSON(reply) != nil {
			return
		}
		action = passwordAction{}
		if stream.ReceiveJSON(&action) != nil || action.ID == "" {
			return
		}
	}
}

func (d *desktopApp) passwordProfile(window application.Window, browserID string) (string, *profile.Store, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.mainWindow == nil || window != d.mainWindow || d.portableLocked || d.store == nil {
		return "", nil, errors.New("请在已解锁的管理窗口查看密码")
	}
	browser, ok := d.browserByID(browserID)
	if !ok {
		return "", nil, errors.New("浏览器不存在")
	}
	key := browseridentity.For(browser.ID, browser.RouteID).HostKey
	return filepath.Join(d.browserHostDataDir(key), "mullvad", "persistent"), d.store, nil
}

func browserPasswordViews(browserID, profileDir, runtimeDir string, sites []profile.Site) ([]BrowserPasswordView, error) {
	entries, err := browserpasswords.ListMullvad(profileDir, runtimeDir)
	if err != nil {
		return nil, err
	}
	out := make([]BrowserPasswordView, 0, len(entries))
	for _, entry := range entries {
		out = append(out, BrowserPasswordView{
			ID:       entry.ID,
			Origin:   entry.Origin,
			Host:     entry.Host,
			Username: entry.Username,
			LastUsed: formatPasswordTime(entry.LastUsed),
			SiteName: siteNameForOrigin(sites, browserID, entry.Origin),
		})
	}
	return out, nil
}

func formatPasswordTime(value time.Time) string {
	if value.IsZero() {
		return ""
	}
	return value.In(time.Local).Format("2006-01-02 15:04")
}

// siteNameForOrigin maps a saved login's origin back to the tunnel's site
// label where possible. SSO origins that do not match a site stay unnamed and
// the UI shows the origin host instead.
func siteNameForOrigin(sites []profile.Site, browserID, origin string) string {
	target, err := url.Parse(origin)
	if err != nil || target.Hostname() == "" {
		return ""
	}
	bestName := ""
	bestScore := 0
	for _, site := range sites {
		if profile.SiteBrowserID(site) != browserID {
			continue
		}
		siteURL, err := url.Parse(site.URL)
		if err != nil || !strings.EqualFold(siteURL.Hostname(), target.Hostname()) {
			continue
		}
		score := 1
		if siteURL.Path != "" && siteURL.Path != "/" {
			if !strings.HasPrefix(target.Path, siteURL.Path) {
				continue
			}
			score = 2
		}
		if score > bestScore {
			bestScore = score
			bestName = site.Name
		}
	}
	return bestName
}
