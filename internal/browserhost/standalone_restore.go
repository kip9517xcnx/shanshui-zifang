//go:build windows

package browserhost

import (
	"context"
	"errors"
	"net/url"
	"os"
	"slices"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserpolicy"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
)

// The full address and grants stay in the controller. Only the trusted Home
// surface receives the display fields, and actions carry an opaque ID.
type restoreFailure struct {
	ID      string `json:"id"`
	Address string `json:"address"`
	Reason  string `json:"reason"`
	saved   browserprotocol.RestoreTab
}

func restoreAddress(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || !isNavigableTabURL(raw) {
		return "地址无效"
	}
	return u.Host + u.EscapedPath()
}

func restoreFailureReason(r browserprotocol.RestoreTab, err error) string {
	if r.PermissionOrigin != "" {
		if origin, parseErr := url.Parse(r.PermissionOrigin); parseErr != nil || origin.Host == "" || !isNavigableTabURL(r.PermissionOrigin) {
			return "原站点配置无效，重试时将重新检查权限"
		}
	}
	switch {
	case !isNavigableTabURL(r.URL) || r.Name == "":
		return "标签名称或网址无效"
	case errors.Is(err, context.DeadlineExceeded):
		return "等待浏览器内核响应超时"
	case errors.Is(err, os.ErrPermission):
		return "无法访问浏览器资料目录"
	case errors.Is(err, os.ErrNotExist):
		return "找不到浏览器组件或资料文件"
	default:
		return "内核未能创建或切换到此标签"
	}
}

// Permission changes can arrive between two restored tabs or after a failed
// attempt. Never let a retry inherit a grant for a different document origin.
func (b *standaloneBrowser) updateRestorePermissions(c controlCommand) {
	update := func(r *browserprotocol.RestoreTab) {
		if r.SiteID != c.SiteID {
			return
		}
		if r.PermissionOrigin == "" || r.PermissionOrigin != c.PermissionOrigin {
			r.PermissionOrigin, r.Permissions, r.AllowWebRTC = "", nil, false
			return
		}
		r.Permissions, r.AllowWebRTC = slices.Clone(c.Permissions), c.AllowWebRTC
	}
	for i := range b.pendingRestore {
		update(&b.pendingRestore[i])
	}
	for i := range b.failedRestore {
		update(&b.failedRestore[i].saved)
	}
}

func (b *standaloneBrowser) resolveRestore(id string, retry bool) {
	for i, failure := range b.failedRestore {
		if failure.ID != id {
			continue
		}
		// Consume the ID before queueing. A late second click cannot repeat
		// the action, even if another failed tab has exactly the same URL.
		b.failedRestore = slices.Delete(b.failedRestore, i, i+1)
		if retry {
			b.pendingRestore = append(b.pendingRestore, b.retrySettings(failure.saved))
			b.notify()
		}
		b.dirty = true
		b.snapshot()
		return
	}
}

func (b *standaloneBrowser) retrySettings(r browserprotocol.RestoreTab) browserprotocol.RestoreTab {
	// The preset may have been removed or switched to a temporary session
	// while Home was open. The normal open path checks live host and route rules.
	for _, link := range b.policy.Home.Bookmarks {
		if link.Site == nil || r.SiteID == "" || link.Site.ID != r.SiteID {
			continue
		}
		r.KeepLogin = r.KeepLogin && link.Site.KeepLogin
		u, err := url.Parse(link.URL)
		if err == nil && u.Host != "" && browserpolicy.Origin(u) == r.PermissionOrigin {
			r.Permissions = slices.DeleteFunc(slices.Clone(r.Permissions), func(p string) bool {
				return !slices.Contains(link.Site.Permissions, p)
			})
			r.AllowWebRTC = r.AllowWebRTC && link.Site.AllowWebRTC
			return r
		}
		break
	}
	r.PermissionOrigin, r.Permissions, r.AllowWebRTC = "", nil, false
	return r
}
