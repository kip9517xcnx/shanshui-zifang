package desktop

import (
	"bytes"
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"strconv"

	"github.com/shanshuiapi/shanshui-zifang/internal/atomicfile"
	"github.com/shanshuiapi/shanshui-zifang/internal/bookmarkhtml"
	"github.com/shanshuiapi/shanshui-zifang/internal/browserpolicy"
	"github.com/shanshuiapi/shanshui-zifang/internal/profile"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	"github.com/wailsapp/wails/v3/pkg/application"
)

type bookmarkPreview struct {
	Key        string `json:"key"`
	Name       string `json:"name"`
	URL        string `json:"url"`
	Reason     string `json:"reason,omitempty"`
	Duplicate  bool   `json:"duplicate,omitempty"`
	CanUpdate  bool   `json:"canUpdate,omitempty"`
	existingID string
}

func bookmarkPreviews(browser route.Browser, sites []profile.Site, input []bookmarkhtml.Bookmark, importing bool) []bookmarkPreview {
	items := make([]bookmarkPreview, 0)
	existing := make(map[string][]string)
	for _, site := range sites {
		if profile.SiteBrowserID(site) != browser.ID {
			continue
		}
		if !importing {
			items = append(items, bookmarkPreview{Key: site.ID, Name: site.Name, URL: site.URL})
			continue
		}
		key := profile.BookmarkURLKey(site.URL)
		existing[key] = append(existing[key], site.ID)
	}
	seen := make(map[string]bool)
	for i, b := range input {
		item := bookmarkPreview{Key: strconv.Itoa(i), Name: b.Name, URL: b.URL}
		key := profile.BookmarkURLKey(b.URL)
		u, err := url.Parse(b.URL)
		switch {
		case err != nil || key == "":
			item.Reason = "无效的网址"
		case (browser.RouteID == "" || browser.ID == route.LocalBrowserID) && !browserpolicy.IsLoopback(u.Hostname()):
			item.Reason = "仅本机浏览器不能添加外部站点"
		case seen[key]:
			item.Reason = "文件内网址重复"
		case len(existing[key]) > 0:
			item.Duplicate = true
			if len(existing[key]) == 1 {
				item.CanUpdate, item.existingID = true, existing[key][0]
			} else {
				item.Reason = "目标浏览器已有多条相同网址"
			}
		}
		seen[key] = true
		items = append(items, item)
	}
	return items
}

type bookmarkSelection struct {
	Keys       []string `json:"keys"`
	UpdateKeys []string `json:"updateKeys"`
	Reselect   bool     `json:"reselect"`
}

func (sel bookmarkSelection) rows(preview []bookmarkPreview) ([]profile.Site, error) {
	chosen := make(map[string]bool, len(sel.Keys)+len(sel.UpdateKeys))
	for _, key := range sel.Keys {
		chosen[key] = false
	}
	for _, key := range sel.UpdateKeys {
		chosen[key] = true
	}
	if sel.Reselect || len(chosen) == 0 || len(chosen) != len(sel.Keys)+len(sel.UpdateKeys) {
		return nil, errors.New("请选择有效的站点")
	}
	rows := make([]profile.Site, 0, len(chosen))
	for _, item := range preview {
		update, ok := chosen[item.Key]
		if !ok {
			continue
		}
		if item.Reason != "" || item.Duplicate != update || (update && !item.CanUpdate) {
			return nil, errors.New("所选站点不能执行该操作")
		}
		rows = append(rows, profile.Site{ID: item.existingID, Name: item.Name, URL: item.URL})
	}
	if len(rows) != len(chosen) {
		return nil, errors.New("所选站点不在当前预览中")
	}
	return rows, nil
}

type bookmarkFrames interface {
	SendJSON(any) error
	ReceiveJSON(any) error
}

func readBookmarkFile(path string) ([]bookmarkhtml.Bookmark, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, errors.New("无法打开所选书签文件")
	}
	defer f.Close()
	return bookmarkhtml.Read(f)
}

// A cancelled or unreadable replacement keeps both ends on the last usable preview.
func selectBookmarksForImport(conn bookmarkFrames, check func() error, choose func() (string, error), preview func([]bookmarkhtml.Bookmark) []bookmarkPreview) ([]profile.Site, error) {
	var items []bookmarkPreview
	var revision int
	for {
		path, err := choose()
		if checkErr := check(); checkErr != nil {
			return nil, checkErr
		}
		var reply map[string]any
		switch {
		case filePickerCancelled(path, err):
			if items == nil {
				return nil, conn.SendJSON(map[string]any{"cancelled": true})
			}
			reply = map[string]any{"retained": true}
		case err != nil:
			reply = map[string]any{"fileError": "无法选择书签文件，请重试"}
		default:
			input, err := readBookmarkFile(path)
			if err != nil {
				reply = map[string]any{"fileError": err.Error()}
				break
			}
			if err := check(); err != nil {
				return nil, err
			}
			items = preview(input)
			// The same row number in another file must require a new selection.
			revision++
			prefix := strconv.Itoa(revision) + "/"
			for i := range items {
				items[i].Key = prefix + items[i].Key
			}
			reply = map[string]any{"items": items, "filename": filepath.Base(path)}
		}
		if err := conn.SendJSON(reply); err != nil {
			return nil, err
		}
		var sel bookmarkSelection
		if err := conn.ReceiveJSON(&sel); err != nil {
			return nil, err
		}
		if err := check(); err != nil {
			return nil, err
		}
		if sel.Reselect && len(sel.Keys) == 0 && len(sel.UpdateKeys) == 0 {
			continue
		}
		return sel.rows(items)
	}
}

func (d *desktopApp) handleBrowserBookmarks(conn *application.StreamConn) {
	defer conn.Close()
	if err := d.transferBookmarks(conn); err != nil && conn.Context().Err() == nil {
		_ = conn.SendJSON(map[string]string{"error": err.Error()})
	}
}

func (d *desktopApp) transferBookmarks(conn *application.StreamConn) error {
	w := conn.Window()
	store := d.unlockedManagementStore(w)
	if store == nil {
		return errors.New("请在已解锁的主窗口管理站点")
	}
	var request struct{ BrowserID, Action string }
	if err := conn.ReceiveJSON(&request); err != nil {
		return err
	}
	browser, ok := d.findBrowser(request.BrowserID)
	if !ok {
		return errors.New("来源或目标浏览器已不存在")
	}
	check := func() error {
		if err := conn.Context().Err(); err != nil {
			return err
		}
		if store != d.unlockedManagementStore(w) {
			return errors.New("管理会话已结束，请重新打开")
		}
		browser, ok = d.findBrowser(request.BrowserID)
		if !ok {
			return errors.New("来源或目标浏览器已不存在")
		}
		return nil
	}
	if request.Action == "import" {
		rows, err := selectBookmarksForImport(conn, check, func() (string, error) {
			return d.app.Dialog.OpenFile().AttachToWindow(w).SetTitle("导入 HTML 书签").AddFilter("HTML 书签", "*.html;*.htm").PromptForSingleSelection()
		}, func(input []bookmarkhtml.Bookmark) []bookmarkPreview {
			return bookmarkPreviews(browser, store.Sites(), input, true)
		})
		if err != nil || rows == nil {
			return err
		}
		added, updated, skipped, err := store.ImportBookmarks(browser.ID, rows)
		if err != nil {
			return err
		}
		if added+updated > 0 {
			d.refreshTunnelProxyAllow(browser.ID)
			d.updateTunnelTabPolicy(browser.ID)
			d.emitSiteList()
			d.emitRuntimeLists()
			go d.refreshTray()
		}
		return conn.SendJSON(map[string]any{"done": true, "count": added, "updated": updated, "skipped": skipped})
	}
	if request.Action != "export" {
		return errors.New("未知的书签操作")
	}
	preview := bookmarkPreviews(browser, store.Sites(), nil, false)
	if err := conn.SendJSON(map[string]any{"items": preview}); err != nil {
		return err
	}
	for {
		var sel bookmarkSelection
		if err := conn.ReceiveJSON(&sel); err != nil {
			return err
		}
		if err := check(); err != nil {
			return err
		}
		rows, err := sel.rows(preview)
		if err != nil {
			return err
		}
		path, err := d.app.Dialog.SaveFile().AttachToWindow(w).SetFilename("bookmarks.html").AddFilter("HTML 书签", "*.html").PromptForSingleSelection()
		if filePickerCancelled(path, err) {
			if err := conn.SendJSON(map[string]bool{"cancelled": true}); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		if err := check(); err != nil {
			return err
		}
		bookmarks := make([]bookmarkhtml.Bookmark, 0, len(rows))
		for _, row := range rows {
			bookmarks = append(bookmarks, bookmarkhtml.Bookmark{Name: row.Name, URL: row.URL})
		}
		var out bytes.Buffer
		if err := bookmarkhtml.Write(&out, bookmarks); err != nil {
			return err
		}
		if err := atomicfile.Write(path, out.Bytes()); err != nil {
			return err
		}
		return conn.SendJSON(map[string]any{"done": true, "count": len(rows)})
	}
}

func filePickerCancelled(path string, err error) bool {
	return (err == nil && path == "") || (err != nil && err.Error() == "cancelled by user")
}
