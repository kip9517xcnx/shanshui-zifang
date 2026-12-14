//go:build windows

package browserhost

import (
	"strings"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
)

func TestHomePageHTMLRendersTunnelEntries(t *testing.T) {
	html := homePageHTML("隧道 A", "已连接", browserprotocol.HomeData{
		Bookmarks: []browserprotocol.HomeLink{{Name: "内部系统", URL: "http://127.0.0.1:19080/"}},
		Forwards:  []browserprotocol.HomeLink{{Name: "127.0.0.1:19081", URL: "http://127.0.0.1:19081"}},
		Whitelist: []string{"internal.example.com"},
	}, "", false)
	for _, marker := range []string{
		"隧道 A", "已连接", "内部系统", "http://127.0.0.1:19080/",
		"127.0.0.1:19081", "internal.example.com", "https://internal.example.com/",
		`class="home-link"`, "__shanshui_open",
	} {
		if !strings.Contains(html, marker) {
			t.Fatalf("home page missing %q", marker)
		}
	}
	if strings.Contains(html, "<script") {
		t.Fatal("home page must not contain scripts")
	}
}

func TestHomePageRestoreProgressAndPresetError(t *testing.T) {
	w := &TunnelWindow{
		name: "浏览器", status: "connected", restoringSession: true,
		home: browserprotocol.HomeData{Bookmarks: []browserprotocol.HomeLink{
			{Name: "山水", URL: "https://example.com/"},
		}},
	}
	if html := w.homeHTML(); !strings.Contains(html, `正在恢复标签`) || strings.Contains(html, `class="home-link"`) {
		t.Fatal("the restoring page should show progress instead of active presets")
	}
	w.restoringSession = false
	w.homeError = "恢复标签失败：<资料占用>"
	html := w.homeHTML()
	if !strings.Contains(html, `role="alert">恢复标签失败：&lt;资料占用&gt;`) {
		t.Fatal("the start page should show the escaped restoration error")
	}
	if !strings.Contains(html, `<span class="name">山水</span><span class="url">https://example.com/</span></a>`) {
		t.Fatal("the preset address and name should be part of the same link")
	}
}
