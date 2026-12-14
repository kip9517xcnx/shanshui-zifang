package profile

import (
	"crypto/rand"
	"errors"
	"fmt"
	"net"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserpolicy"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

// BookmarkURLKey is the per-browser duplicate key. An empty result is not a web URL.
func BookmarkURLKey(raw string) string {
	key, _ := bookmarkAddress(raw)
	return key
}

func bookmarkAddress(raw string) (key, hostname string) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
		return "", ""
	}
	host := u.Hostname()
	bracketed := strings.HasPrefix(u.Host, "[")
	if strings.Contains(host, ":") && !bracketed {
		return "", ""
	}
	// A scope identifier can be case-sensitive even though the IPv6 address is not.
	base, zone, scoped := strings.Cut(host, "%")
	host = strings.ToLower(base)
	if scoped {
		host += "%" + zone
	}
	port := u.Port()
	if port != "" {
		p, err := strconv.ParseUint(port, 10, 16)
		if err != nil {
			return "", ""
		}
		port = strconv.FormatUint(p, 10)
	}
	if (u.Scheme == "http" && port == "80") || (u.Scheme == "https" && port == "443") {
		port = ""
	}
	switch {
	case port != "":
		u.Host = net.JoinHostPort(host, port)
	case bracketed:
		u.Host = "[" + host + "]"
	default:
		u.Host = host
	}
	if u.Path == "" {
		u.Path = "/"
	}
	key = u.String()
	if u.Fragment == "" && strings.HasSuffix(raw, "#") {
		key += "#" // net/url otherwise drops an explicitly empty fragment.
	}
	return key, host
}

// ImportBookmarks commits the selected bookmarks in one write and checks conflicts
// against the live target browser, even when it changed since the preview.
// Rows with no ID request creation. A supplied ID authorizes only a rename of
// the same single existing bookmark; HTML never supplies that ID.
func (s *Store) ImportBookmarks(browserID string, rows []Site) (created, updated, skipped int, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	i := slices.IndexFunc(s.state.Browsers, func(b route.Browser) bool { return b.ID == browserID })
	if browserID == "" || i < 0 {
		return 0, 0, 0, errors.New("目标浏览器不存在")
	}
	browser := s.state.Browsers[i]
	localOnly := browser.RouteID == "" || browser.ID == route.LocalBrowserID
	keepLogin := !s.state.Settings.DefaultKeepLoginSet || s.state.Settings.DefaultKeepLogin
	tunnelID := ""
	if browser.LegacyTunnelID != "" {
		tunnelID = browser.ID
	}
	byURL := make(map[string]int)
	for index, site := range s.state.Sites {
		if SiteBrowserID(site) != browserID {
			continue
		}
		key := BookmarkURLKey(site.URL)
		if _, ambiguous := byURL[key]; ambiguous {
			byURL[key] = -1
		} else {
			byURL[key] = index
		}
	}
	seenFile := make(map[string]bool)
	next := s.state
	next.Sites = slices.Clone(s.state.Sites)
	for i, row := range rows {
		name, address := strings.TrimSpace(row.Name), strings.TrimSpace(row.URL)
		key, host := bookmarkAddress(address)
		if key == "" || name == "" {
			return 0, 0, 0, fmt.Errorf("第 %d 个站点的名称或 HTTP(S) 地址无效", i+1)
		}
		if localOnly && !browserpolicy.IsLoopback(host) {
			return 0, 0, 0, fmt.Errorf("第 %d 个站点是外部地址，目标浏览器仅限本机", i+1)
		}
		if seenFile[key] {
			skipped++
			continue
		}
		seenFile[key] = true
		index, exists := byURL[key]
		if row.ID != "" {
			if !exists || index < 0 || next.Sites[index].ID != row.ID || next.Sites[index].Name == name {
				skipped++
				continue
			}
			next.Sites[index].Name = name
			updated++
			continue
		}
		if exists {
			skipped++
			continue
		}
		next.Sites = append(next.Sites, Site{ID: "site-" + rand.Text(), Name: name, URL: address, BrowserID: browserID, TunnelID: tunnelID, LoginMode: "inherit", KeepLogin: keepLogin})
		created++
	}
	if created == 0 && updated == 0 {
		return 0, 0, skipped, nil
	}
	if err := s.commitLocked(next); err != nil {
		return 0, 0, 0, err
	}
	return created, updated, skipped, nil
}
