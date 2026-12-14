//go:build windows

package browserhost

import (
	"strings"
	"time"
	"unsafe"
)

// saveGrantWindow bounds how long a user gesture (right-click on an image or
// link, or the page "Save as" UI) keeps a matching download allowed. The
// Save As dialog itself is modal, so the grant only needs to survive until
// the download starts.
const saveGrantWindow = 2 * time.Minute

// saveGrant records user-initiated save intents for one page. Downloads stay
// blocked by default; only a download whose URI matches what the user just
// right-clicked, or one that follows the page Save As UI, is let through.
// All access happens on the WebView2 UI thread.
type saveGrant struct {
	uris      []string
	urisUntil time.Time
	pageUntil time.Time
}

func (g *saveGrant) grantURIs(now time.Time, uris ...string) {
	g.uris = g.uris[:0]
	for _, uri := range uris {
		if uri = strings.TrimSpace(uri); uri != "" {
			g.uris = append(g.uris, uri)
		}
	}
	if len(g.uris) > 0 {
		g.urisUntil = now.Add(saveGrantWindow)
	} else {
		g.urisUntil = time.Time{}
	}
}

func (g *saveGrant) grantPageSave(now time.Time) {
	g.pageUntil = now.Add(saveGrantWindow)
}

// consume reports whether a download of uri is user-initiated and clears the
// grant that allowed it, so one gesture allows exactly one download.
func (g *saveGrant) consume(uri string, now time.Time) bool {
	if !g.pageUntil.IsZero() && now.Before(g.pageUntil) {
		g.pageUntil = time.Time{}
		return true
	}
	uri = strings.TrimSpace(uri)
	if uri == "" || g.urisUntil.IsZero() || !now.Before(g.urisUntil) {
		return false
	}
	for _, granted := range g.uris {
		if sameDownloadURI(granted, uri) {
			g.uris = g.uris[:0]
			g.urisUntil = time.Time{}
			return true
		}
	}
	return false
}

func sameDownloadURI(a, b string) bool {
	if a == b {
		return true
	}
	strip := func(s string) string {
		if i := strings.IndexByte(s, '#'); i >= 0 {
			return s[:i]
		}
		return s
	}
	return strip(a) == strip(b)
}

// releaseSaveHooks drops the observe-only context-menu / Save As
// registrations. The handlers live as long as the page; the interfaces are
// released here so the underlying WebView2 can be destroyed.
func (page *Page) releaseSaveHooks() {
	if page == nil {
		return
	}
	if page.webview11 != nil {
		page.webview11.Vtbl.Release.Call(uintptr(unsafe.Pointer(page.webview11)))
		page.webview11 = nil
	}
	if page.webview25 != nil {
		page.webview25.Vtbl.Release.Call(uintptr(unsafe.Pointer(page.webview25)))
		page.webview25 = nil
	}
}
