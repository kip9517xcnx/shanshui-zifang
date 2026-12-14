package mullvad

import (
	"context"
	"encoding/json"
	"time"

	"github.com/coder/websocket"
)

type Document struct {
	URL          string `json:"url"`
	Title        string `json:"title"`
	CanGoBack    bool   `json:"canGoBack"`
	CanGoForward bool   `json:"canGoForward"`
}

func (s *Session) Document(ctx context.Context, id string) (Document, error) {
	var document Document
	if s.Interactive() {
		err := s.Call(ctx, "tab.document", map[string]string{"context": id}, &document)
		return document, err
	}
	err := s.Chrome(ctx, `
const {NavigableManager}=ChromeUtils.importESModule("chrome://remote/content/shared/NavigableManager.sys.mjs");
const browser=NavigableManager.getBrowsingContextById(arguments[0]).top.embedderElement;
return {url:browser.currentURI.spec,title:browser.contentTitle,canGoBack:browser.canGoBack,canGoForward:browser.canGoForward};
`, []any{id}, &document)
	return document, err
}

func (s *Session) Favicon(ctx context.Context, id string) (string, error) {
	var image string
	if s.Interactive() {
		err := s.Call(ctx, "tab.favicon", map[string]string{"context": id}, &image)
		return image, err
	}
	err := s.Chrome(ctx, `
const {NavigableManager}=ChromeUtils.importESModule("chrome://remote/content/shared/NavigableManager.sys.mjs");
const browser=NavigableManager.getBrowsingContextById(arguments[0]).top.embedderElement;
const source=browser.mIconURL || '';
if (!source.startsWith('data:')) return '';
return new Promise(resolve=>{
  const image=new window.Image();
  const timer=setTimeout(()=>resolve(''),300);
  image.onload=()=>{
    clearTimeout(timer);
    const canvas=window.document.createElementNS('http://www.w3.org/1999/xhtml','canvas');
    canvas.width=canvas.height=32;
    canvas.getContext('2d').drawImage(image,0,0,32,32);
    resolve(canvas.toDataURL('image/png'));
  };
  image.onerror=()=>{clearTimeout(timer);resolve('');};
  image.src=source;
});
`, []any{id}, &image)
	return image, err
}

// Order is the contiguous run of ready web tabs in one Gecko window.
// Internal pages and different profiles form boundaries in the global strip.
type TabSelection struct {
	FocusContent bool     `json:"focusContent,omitempty"`
	Context      string   `json:"context"`
	Order        []string `json:"order,omitempty"`
	Epoch        uint64   `json:"epoch"`
}

// Updating adjacent contexts is a one-way hint. The UI thread does not wait
// for the renderer to reply, and the epoch prevents a stale hint taking effect.
func (s *Session) UpdateTabOrder(ctx context.Context, tabs TabSelection) error {
	payload, err := json.Marshal(struct {
		Method string       `json:"method"`
		Params TabSelection `json:"params"`
	}{"tab.order", tabs})
	if err != nil {
		return err
	}
	return s.conn.Write(ctx, websocket.MessageText, payload)
}

func (s *Session) SelectContext(ctx context.Context, tabs TabSelection) error {
	if s.Interactive() {
		return s.Call(ctx, "tab.select", tabs, nil)
	}
	return s.Chrome(ctx, `
const {NavigableManager}=ChromeUtils.importESModule('chrome://remote/content/shared/NavigableManager.sys.mjs');
const browser=NavigableManager.getBrowsingContextById(arguments[0]).top.embedderElement;
const tab=window.gBrowser.getTabForBrowser(browser);
window.gBrowser.selectedTab=tab;
return true;
`, []any{tabs.Context}, nil)
}

func (s *Session) Navigate(ctx context.Context, id, target string, reload bool) error {
	if s.Interactive() {
		return s.Call(ctx, "tab.navigate", map[string]any{"context": id, "url": target, "reload": reload}, nil)
	}
	return s.Chrome(ctx, `
const {NavigableManager}=ChromeUtils.importESModule('chrome://remote/content/shared/NavigableManager.sys.mjs');
const browser=NavigableManager.getBrowsingContextById(arguments[0]).top.embedderElement;
// Gecko treats loadURI of the current URL with an anchor as a same-document
// jump, even on its network-error document. Reload the matching entry instead.
if (arguments[2] && browser.currentURI.spec === arguments[1]) browser.reload();
else browser.loadURI(Services.io.newURI(arguments[1]), {triggeringPrincipal:Services.scriptSecurityManager.getSystemPrincipal()});
return true;
`, []any{id, target, reload}, nil)
}

func (s *Session) Stop(ctx context.Context, id string) error {
	if s.Interactive() {
		return s.Call(ctx, "tab.stop", map[string]string{"context": id}, nil)
	}
	return s.Chrome(ctx, `
const {NavigableManager}=ChromeUtils.importESModule('chrome://remote/content/shared/NavigableManager.sys.mjs');
NavigableManager.getBrowsingContextById(arguments[0]).top.embedderElement.stop();
return true;
`, []any{id}, nil)
}

type NavigationAppearance struct {
	Dark   bool   `json:"dark"`
	Status string `json:"status"`
	Color  string `json:"color"`
}

// Called on the host UI thread. Only a change of theme or route status needs
// to cross into the Gecko window; typing and page navigation are local there.
func (s *Session) SetNavigationAppearance(appearance NavigationAppearance) {
	if !s.Interactive() || s.navigationAppearance == appearance {
		return
	}
	s.navigationAppearance = appearance
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	if err := s.Call(ctx, "chrome.appearance", appearance, nil); err != nil && s.navigationAppearance == appearance {
		s.navigationAppearance = NavigationAppearance{}
	}
}
