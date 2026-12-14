//go:build windows

package browserhost

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
)

func TestFailedRestoreRemainsRetryableAndInSnapshot(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	h, err := startHost(ctx, webViewDataDir(t), browserHostArgs(), false)
	if err != nil {
		t.Fatal(err)
	}
	defer h.Close()
	site := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte("existing")) }))
	defer site.Close()
	var snapshot []browserprotocol.TabSnapshot
	h.onTunnelState = func(state TunnelState) {
		if state.Tabs != nil {
			snapshot = slices.Clone(state.Tabs)
		}
	}
	w, err := h.OpenTunnelTab("restore", "恢复测试", "已打开", site.URL+"/first", "local", PageOptions{LocalOrigins: []string{site.URL}})
	if err != nil {
		t.Fatal(err)
	}
	waitPageText(t, w.activeTab().page, "existing")
	h.mullvadExecutable = "fixture"
	attempts := 0
	oldStart := startMullvad
	defer func() { startMullvad = oldStart }()
	startMullvad = func(context.Context, mullvad.Options) (*mullvad.Session, error) {
		attempts++
		return nil, errors.New("测试窗口握手失败")
	}
	saved := browserprotocol.TabSnapshot{Name: "待恢复", URL: site.URL + "/second?q=1#pos", KeepLogin: true}
	_ = w.restoreSessionTabs([]browserprotocol.RestoreTab{{TabSnapshot: saved}})
	if len(w.tabs) != 3 || w.tabs[2].url != saved.URL {
		t.Fatalf("lost failed tab, count=%d", len(w.tabs))
	}
	p := w.tabs[2].page
	if attempts != 1 || p.failure == nil || !p.failure.canRetry || p.failure.url != saved.URL {
		t.Fatalf("missing retry state: attempts=%d, %+v", attempts, p.failure)
	}
	w.emitTabsSnapshot()
	if len(snapshot) != 2 || snapshot[1] != saved {
		t.Fatalf("lost original tab or identity in snapshot: %+v", snapshot)
	}
	p.retryLastNavigation()
	if attempts != 2 || w.tabs[2].page != p {
		t.Fatal("retry did not reuse the original tab")
	}
	w.closeTab(2)
	if len(snapshot) != 1 || snapshot[0].Name != "已打开" {
		t.Fatalf("manual close retained the failed tab: %+v", snapshot)
	}
}
