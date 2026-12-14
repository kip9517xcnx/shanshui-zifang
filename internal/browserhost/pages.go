//go:build windows

package browserhost

import (
	_ "embed"
	"encoding/base64"
	"fmt"
	"net/url"
	"strings"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
)

//go:embed pages.css
var documentCSS string

// The header uses a cropped version of the management window's crystal artwork.
//
//go:embed home-mist.webp
var homeMist []byte

var homeArtwork = "data:image/webp;base64," + base64.StdEncoding.EncodeToString(homeMist)

func documentTheme(dark bool) string {
	if dark {
		return "dark"
	}
	return "light"
}

func (p *Page) darkChrome() bool {
	w := p.host.tunnelWindows[p.tunnelID]
	return w != nil && w.dark
}

func browserDocument(title, class, body string, dark bool) string {
	return `<!doctype html><html lang="zh-CN" data-shanshui-page data-theme="` + documentTheme(dark) + `"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>` + htmlEscape(title) + `</title><style>` + documentCSS + `</style></head><body class="` + class + `">` + body + `</body></html>`
}

func homePageHTML(name, status string, home browserprotocol.HomeData, notice string, dark bool) string {
	errorNotice := ""
	if notice != "" {
		errorNotice = `<p class="home-error" role="alert">` + htmlEscape(notice) + `</p>`
	}
	return browserDocument("起始页", "", `<main class="home"><header class="mast" style="--art:url(`+homeArtwork+`)"><h1>`+htmlEscape(name)+`</h1><p>`+htmlEscape(status)+`</p></header>`+errorNotice+`
<div class="home-grid"><section class="panel"><h2 class="section-title">预设标签</h2>`+homeLinkList(home.Bookmarks)+`</section>
<aside class="panel"><section><h2 class="section-title">本地转发</h2>`+homeLinkList(home.Forwards)+`</section>
<section class="domains"><h2 class="section-title">浏览器白名单`+whitelistState(home.WhitelistOff)+`</h2>`+whitelistLinkList(home.Whitelist)+`</section></aside></div></main>`, dark)
}

// Install only in the dedicated start-page WebView. The host checks the origin,
// active tab and configured entry again before opening it.
const homeLinkScript = `
;document.addEventListener('click', event => {
  if (window !== window.top || location.href !== 'about:blank') return;
  const link = event.target.closest?.('a.home-link');
  if (!link) return;
  event.preventDefault();
  window.chrome.webview.postMessage({type:'home-open', marker:link.href});
});`

func sessionPromptHTML(name string, count int, dark bool) string {
	return browserDocument("山水·子房 · 会话恢复", "centered", `<main class="dialog"><h1>是否重新打开 `+fmt.Sprint(count)+` 个标签？</h1><p>浏览器「`+htmlEscape(name)+`」上次关闭时仍保留这些标签。</p>
<label class="remember"><input id="session-remember" type="checkbox">记住本次选择，下次不再询问</label>
<div class="actions"><button type="button" class="action primary" id="session-restore" onclick="window.chrome.webview.postMessage({type:'session-restore',restore:true,remember:document.getElementById('session-remember').checked})">恢复标签</button>
<button type="button" class="action" id="session-discard" onclick="window.chrome.webview.postMessage({type:'session-restore',restore:false,remember:document.getElementById('session-remember').checked})">不恢复</button></div></main>`, dark)
}

func destinationHTML(target string) string {
	return `<div class="destination">目标地址<code>` + htmlEscape(target) + `</code></div>`
}

func connectionLostHTML(target, title, reason string, canRetry, dark bool) string {
	action := ""
	if canRetry {
		action = `<div class="actions"><a class="action primary" href="` + loadRetryPrefix + `">重试</a></div>`
	}
	return browserDocument("山水·子房 · "+title, "centered", `<main class="dialog"><h1>`+htmlEscape(title)+`</h1><p>`+htmlEscape(reason)+`</p>`+destinationHTML(target)+action+`</main>`, dark)
}

func blockPageHTML(target, reason string, dark bool) string {
	return browserDocument("山水·子房 · 已阻断外部跳转", "centered", `<main class="dialog"><h1>已阻断外部跳转</h1><p>`+htmlEscape(reason)+`</p>`+destinationHTML(target)+`</main>`, dark)
}

func domainPromptHTML(target, host string, dark bool) string {
	return browserDocument("山水·子房 · 是否允许访问外部域名", "centered", `<main class="dialog"><h1>是否允许访问 `+htmlEscape(host)+`？</h1>
<p>这个域名不在当前浏览器的白名单内。</p>`+destinationHTML(target)+`
<div class="actions"><a class="action primary" href="shanshui://domain-decision/allow-once">仅本次允许</a>
<a class="action" href="shanshui://domain-decision/allow-always">加入浏览器白名单</a>
<a class="action danger" href="shanshui://domain-decision/deny">拒绝</a></div>
<p class="hint">仅本次允许只打开这一页。其他域名的资源仍按白名单加载。</p></main>`, dark)
}

func homeLinkList(links []browserprotocol.HomeLink) string {
	if len(links) == 0 {
		return `<p class="muted">暂无</p>`
	}
	var b strings.Builder
	b.WriteString(`<ul class="link-list">`)
	for _, link := range links {
		encoded := base64.RawURLEncoding.EncodeToString([]byte(link.URL))
		if link.Site != nil {
			encoded += "&amp;site=" + url.QueryEscape(link.Site.ID)
		}
		b.WriteString(`<li><a class="home-link" href="` + homeOpenMarker + `?data=` + encoded + `" title="` + htmlEscape(link.URL) + `"><span class="name">` + htmlEscape(link.Name) + `</span><span class="url">` + htmlEscape(link.URL) + `</span></a></li>`)
	}
	b.WriteString("</ul>")
	return b.String()
}

// whitelistState labels the start page whitelist card while domain checks are off.
func whitelistState(off bool) string {
	if off {
		return ` <span class="muted">（已关闭，不拦截）</span>`
	}
	return ""
}

func whitelistLinkList(hosts []string) string {
	if len(hosts) == 0 {
		return `<p class="muted">暂无</p>`
	}
	links := make([]browserprotocol.HomeLink, 0, len(hosts))
	for _, host := range hosts {
		links = append(links, browserprotocol.HomeLink{Name: host, URL: "https://" + host + "/"})
	}
	return homeLinkList(links)
}
