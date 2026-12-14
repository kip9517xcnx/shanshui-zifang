//go:build windows

package browserhost

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
)

func waitSessionChoice(t *testing.T, choices <-chan SessionChoice) SessionChoice {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		select {
		case choice := <-choices:
			return choice
		default:
		}
		if !pumpOnce() {
			time.Sleep(5 * time.Millisecond)
		}
	}
	t.Fatal("timed out waiting for session choice")
	return SessionChoice{}
}

func TestTunnelTabsSnapshotAndSessionPrompt(t *testing.T) {
	if !isWebViewTestChild() {
		runIsolatedWebViewTest(t)
		return
	}
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte("ok"))
	}))
	defer server.Close()
	proxy := startRoutingProxy(t, server.Listener.Addr().String())
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	host, err := startHost(ctx, webViewDataDir(t), proxyHostArgs(proxy), false)
	if err != nil {
		t.Fatalf("start host: %v", err)
	}
	defer host.Close()
	states := make(chan TunnelState, 16)
	host.onTunnelState = func(state TunnelState) {
		select {
		case states <- state:
		default:
		}
	}
	window, err := host.OpenTunnelTab("t1", "隧道", "标签", "http://site.test/", "connected", PageOptions{
		AllowHosts: []string{"site.test"}, KeepLogin: true, AllowExternal: true,
	})
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Second)
	var snapshot []browserprotocol.TabSnapshot
	for time.Now().Before(deadline) && snapshot == nil {
		select {
		case state := <-states:
			if state.Tabs != nil {
				snapshot = state.Tabs
			}
		default:
			if !pumpOnce() {
				time.Sleep(5 * time.Millisecond)
			}
		}
	}
	if len(snapshot) != 1 || snapshot[0].Name != "标签" || snapshot[0].URL != "http://site.test/" || !snapshot[0].KeepLogin {
		t.Fatalf("tabs snapshot = %#v", snapshot)
	}

	choices := make(chan SessionChoice, 4)
	host.onSessionChoice = func(choice SessionChoice) { choices <- choice }
	home := window.tabs[0].page
	window.showSessionPrompt(2)
	waitPageText(t, home, "是否重新打开 2 个标签")
	fireScript(t, home, "document.getElementById('session-remember').checked=true;document.getElementById('session-restore').click()")
	choice := waitSessionChoice(t, choices)
	if choice.TunnelID != "t1" || !choice.Restore || !choice.Remember {
		t.Fatalf("restore choice = %+v", choice)
	}
	window.finishSessionPrompt()
	waitPageText(t, home, "预设标签")

	window.showSessionPrompt(1)
	waitPageText(t, home, "是否重新打开 1 个标签")
	fireScript(t, home, "document.getElementById('session-discard').click()")
	choice = waitSessionChoice(t, choices)
	if choice.Restore || choice.Remember {
		t.Fatalf("discard choice = %+v", choice)
	}
	window.finishSessionPrompt()
	waitPageText(t, home, "预设标签")
}

func TestCloseTabPublishesRemovalBeforeRendererTeardown(t *testing.T) {
	for _, restoring := range []bool{false, true} {
		page := &Page{keepLogin: true}
		const lastURL = "https://example.com/last"
		w := &TunnelWindow{
			host: &Host{}, id: "b1", active: 1, restoringSession: restoring,
			tabs: []*browserTab{{home: true}, {name: "山水", page: page, url: lastURL, entryURL: lastURL}},
		}
		var closed, snapshot bool
		w.onEvent = func(state TunnelState) {
			if state.TabClosed {
				closed = true
				if len(w.tabs) != 1 || page.closed.Load() {
					t.Fatal("the tab should be removed before the renderer is released")
				}
				if restoring && (state.ClosedRestoreTab == nil || state.ClosedRestoreTab.URL != lastURL || !state.ClosedRestoreTab.KeepLogin) {
					t.Fatalf("missing saved tab identity: %+v", state.ClosedRestoreTab)
				}
			}
			if state.Tabs != nil {
				snapshot = true
				if len(state.Tabs) != 0 || page.closed.Load() {
					t.Fatal("the updated empty snapshot should be sent before teardown")
				}
			}
		}
		w.closeTab(1)
		if !closed || snapshot == restoring || !page.closed.Load() {
			t.Fatalf("close event and snapshot disagree for restoring=%t", restoring)
		}
	}
}

func TestBulkTabClosePublishesOnlyFinalState(t *testing.T) {
	for _, tc := range []struct {
		name              string
		other             bool
		target, remaining int
	}{
		{"other", true, 8, 2}, {"right", false, 8, 9}, {"right of home", false, 0, 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			w, window := chromeTestWindow(t)
			defer window.destroy()
			w.tabs = w.tabs[:1]
			for i := 1; i <= 24; i++ {
				name := fmt.Sprintf("site-%02d", i)
				p := &Page{host: w.host, siteID: name}
				w.tabs = append(w.tabs, &browserTab{id: name, name: name, page: p, url: "https://example.test/" + name})
				w.host.pages = append(w.host.pages, p)
			}
			w.active = len(w.tabs) - 1
			target := w.tabs[tc.target]
			snapshots, closed, activeUpdates := 0, 0, 0
			w.onEvent = func(event TunnelState) {
				switch {
				case event.TabClosed:
					closed++
				case event.Tabs != nil:
					snapshots++
					if len(event.Tabs) != tc.remaining-1 || len(w.host.pages) != 24 {
						t.Errorf("published %d surviving sites with %d renderers still attached", len(event.Tabs), len(w.host.pages))
					}
				case event.TabID != "":
					activeUpdates++
					if event.TabID != target.id {
						t.Errorf("activated intermediate tab %s", event.TabID)
					}
				}
			}
			if tc.other {
				w.closeOtherTabs(tc.target)
			} else {
				w.closeTabsToRight(tc.target)
			}
			if snapshots != 1 || activeUpdates != 1 || closed != 25-tc.remaining || len(w.host.pages) != tc.remaining-1 || w.activeTab() != target {
				t.Fatalf("snapshots=%d closed=%d active updates=%d remaining renderers=%d", snapshots, closed, activeUpdates, len(w.host.pages))
			}
		})
	}
}
