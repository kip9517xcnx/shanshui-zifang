//go:build windows

package browserhost

import (
	"runtime"
	"slices"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/browserprotocol"
	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
)

func TestWindowCloseOnlyTakesExclusiveKernels(t *testing.T) {
	a, shared, b := &mullvad.Session{}, &mullvad.Session{}, &mullvad.Session{}
	h := Host{mullvadSessions: map[string]*mullvad.Session{"a": a, "shared": shared, "b": b}, mullvadPages: map[string]*Page{}}
	attach := func(id, context string, s *mullvad.Session) *Page {
		p := &Page{tunnelID: id, remote: &mullvadPage{session: s, context: context}}
		h.mullvadPages[context] = p
		return p
	}
	first := attach("A", "a1", a)
	second := attach("A", "a2", a)
	ours := attach("A", "s1", shared)
	theirs := attach("B", "s2", shared)
	other := attach("B", "b", b)
	got := h.takeWindowSessions("A")
	if len(got) != 1 || got[0] != a || first.remote != nil || second.remote != nil || len(h.mullvadSessions) != 2 || len(h.mullvadPages) != 3 {
		t.Fatalf("wrong batch: %d sessions, %d pages left", len(got), len(h.mullvadPages))
	}
	if ours.remote.session != shared || theirs.remote.session != shared || other.remote.session != b {
		t.Fatal("closing a window detached unrelated contexts")
	}
}

// Use an off-screen native fixture. The snapshot callback is after the first
// painted frame and before teardown, so we can exercise nested Win32 messages deterministically.
func TestClosingSurfaceAndFinalSnapshot(t *testing.T) {
	for _, test := range []struct {
		name                              string
		dark, visible, homeOnly, starting bool
		wantsCover, wantsSnapshot         bool
	}{
		{"light", false, true, false, false, true, true}, {"dark", true, true, false, false, true, true},
		{"only-home", false, true, true, false, false, true}, {"background", false, false, false, false, false, true},
		{"minimized", false, true, false, false, false, true},
		{"waiting-for-restore", true, true, false, true, true, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			runtime.LockOSThread()
			defer runtime.UnlockOSThread()
			w, n := chromeTestWindow(t)
			defer n.destroy()
			hwnd := n.hwnd
			w.host.visible = test.visible
			w.dark = test.dark
			w.starting = test.starting
			w.sessionRecorded = true // Even if a prior snapshot exists, preserve it during restore.
			if test.name == "minimized" {
				procShowWindow.Call(hwnd, 7)
				if !windowIsMinimized(hwnd) {
					t.Fatal("fixture did not minimize")
				}
			}
			if test.homeOnly {
				w.tabs = w.tabs[:1]
				w.active = 0
			}
			var want []browserprotocol.TabSnapshot
			for _, tab := range w.tabs {
				if !tab.home {
					tab.url += "?read=1#last"
					tab.page = &Page{host: w.host, tunnelID: w.id, siteName: tab.name, URL: tab.url, keepLogin: true}
					want = append(want, browserprotocol.TabSnapshot{Name: tab.name, URL: tab.url, KeepLogin: true})
				}
			}
			// No extra final snapshot while startup/restore still owns the previous session.
			n.onClose = w.shutdown
			var cover uintptr
			snapshots, closed := 0, 0
			w.onEvent = func(e TunnelState) {
				if e.Closed {
					closed++
					if w.window != nil || e.Window == nil {
						t.Error("completion before destruction or missing placement")
					}
					return
				}
				if e.Tabs == nil {
					t.Error("unexpected tab event during close")
					return
				}
				snapshots++
				if !slices.Equal(e.Tabs, want) {
					t.Errorf("final snapshot = %+v, want %+v", e.Tabs, want)
				}
				cover = w.closing.hwnd
				if test.wantsCover != (cover != 0) {
					t.Errorf("closing surface = %x", cover)
					return
				}
				if cover != 0 {
					top, _, _ := user32.NewProc("GetTopWindow").Call(hwnd)
					if top != cover || !windowIsVisible(cover) || readClientRect(cover) != readClientRect(hwnd) || len(w.progressPixels) == 0 {
						t.Error("closing surface was not already painted above the whole client")
					}
					bg := uint32(0xfafafa)
					if test.dark {
						bg = 0
					}
					if len(w.progressPixels) > 0 && w.progressPixels[0] != bg {
						t.Error("closing mark background does not match the window theme")
					}
					if hit, _, _ := procSendMessageW.Call(cover, wmNCHitTest, 0, 0); hit != htClient {
						t.Error("the closing surface lets clicks through")
					}
					// The body and text stay still; only the ridge changes on a motion frame.
					before := slices.Clone(w.progressPixels)
					w.closing.motion = true
					w.closing.started = time.Now().Add(-650 * time.Millisecond)
					procSendMessageW.Call(cover, wmTimer, closeFrameTimer, 0)
					if slices.Equal(before, w.progressPixels) {
						t.Error("missing animated close frame")
					}
					before = slices.Clone(w.progressPixels)
					w.closing.motion = false
					w.closing.started = time.Now().Add(-1000 * time.Millisecond)
					procSendMessageW.Call(cover, wmTimer, closeFrameTimer, 0)
					if !slices.Equal(before, w.progressPixels) {
						t.Error("reduced-motion view should not animate")
					}
				}
				procSendMessageW.Call(hwnd, wmClose, 0, 0)
				if lookupNativeWindow(hwnd) != n {
					t.Error("nested WM_CLOSE destroyed the host mid-cleanup")
				}
			}
			procSendMessageW.Call(hwnd, wmClose, 0, 0)
			if closed != 1 || snapshots > 1 || (snapshots == 1) != test.wantsSnapshot || lookupNativeWindow(hwnd) != nil || lookupOverlay(cover) != nil || len(w.host.tunnelWindows) != 0 {
				t.Fatalf("incorrect teardown: closed=%d snapshots=%d", closed, snapshots)
			}
		})
	}
}

func TestClosingJoinsWarmAndClaimedStartup(t *testing.T) {
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()
	w, n := chromeTestWindow(t)
	defer n.destroy()
	w.host.visible = true
	parent := n.hwnd
	const finished = wmApp + 60
	warm := &mullvadLaunch{done: make(chan struct{})}
	claimed := &mullvadLaunch{done: make(chan struct{})}
	cancelled := 0
	cancel := func() {
		cancelled++
		if cancelled == 2 {
			procPostMessageW.Call(parent, finished, 0, 0)
		}
	}
	warm.cancel, claimed.cancel = cancel, cancel
	w.mullvadStartup = warm
	w.activeTab().page = &Page{host: w.host, tunnelID: w.id, launch: claimed}
	previous := n.onMessage
	n.onMessage = func(m, wp, lp uintptr) bool {
		if m != finished {
			return previous(m, wp, lp)
		}
		if !w.closed || !windowIsVisible(w.closing.hwnd) {
			t.Error("window was uncovered while waiting for startup cancellation")
		}
		close(warm.done)
		close(claimed.done)
		return true
	}
	w.starting = true
	w.onEvent = func(e TunnelState) {
		if !e.Closed {
			t.Error("startup generated a spurious session snapshot")
		}
	}
	n.onClose = w.shutdown
	procSendMessageW.Call(parent, wmClose, 0, 0)
	if cancelled != 2 || w.window != nil || w.mullvadStartup != nil {
		t.Fatal("closing did not cancel and join both startup paths")
	}
}
