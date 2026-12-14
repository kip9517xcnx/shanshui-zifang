//go:build windows

package browserhost

import (
	"slices"
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/mullvad"
)

func TestGeckoKeyboardNeighborsFollowGlobalTabOrder(t *testing.T) {
	persistent, temporary := new(mullvad.Session), new(mullvad.Session)
	web := func(id string, s *mullvad.Session) *browserTab {
		return &browserTab{page: &Page{tunnelID: "w", remote: &mullvadPage{session: s, context: id, documentURL: "https://example.test/" + id}}}
	}
	first, middle, last := web("first", persistent), web("middle", persistent), web("last", temporary)
	w := &TunnelWindow{tabs: []*browserTab{{home: true}, first, middle, last}, active: 2, nativeSelectionEpoch: 12}
	check := func(order ...string) {
		t.Helper()
		p := w.activeTab().page
		if got := w.geckoSelection(p); got.Context != p.remote.context || got.Epoch != 12 || !slices.Equal(got.Order, order) {
			t.Fatalf("selection %+v, want current %s, epoch 12 and order %v", got, p.remote.context, order)
		}
	}
	check("first", "middle") // next tab has a different profile
	w.active = 1
	check("first", "middle") // previous tab is the internal home page
	middle.page.internalPage = true
	check("first")
	middle.page.internalPage = false
	middle.page.pendingURL = "https://prompt.test"
	check("first")
	middle.page.pendingURL = ""
	middle.page.presetStarted = time.Now()
	check("first")
	middle.page.presetStarted = time.Time{}
	w.tabs[2], w.tabs[3] = w.tabs[3], w.tabs[2]
	check("first") // reordering does not skip the intervening temporary tab
	w.active = 2
	check("last") // temporary session never receives another profile's IDs
	w.tabs[2], w.tabs[3] = w.tabs[3], w.tabs[2]
	w.restoringSession = true
	check()
}

func TestQueuedNativeTabSwitchCannotOverrideLaterSelection(t *testing.T) {
	s, other := new(mullvad.Session), new(mullvad.Session)
	a := &Page{tunnelID: "w", remote: &mullvadPage{session: s, context: "a"}}
	b := &Page{tunnelID: "w", remote: &mullvadPage{session: s, context: "b"}}
	w := &TunnelWindow{tabs: []*browserTab{{home: true}, {page: a}, {page: b}}, active: 1, nativeSelectionEpoch: 5}
	h := &Host{tunnelWindows: map[string]*TunnelWindow{"w": w}, mullvadPages: map[string]*Page{"a": a, "b": b}}
	e := mullvad.ManagementEvent{From: "a", Context: "b", Epoch: 4, Command: uint8(shortcutNextTab)}
	h.adoptGeckoSelection(s, e) // left and returned to a while input was queued
	e.Epoch = 5
	h.adoptGeckoSelection(other, e) // a background profile cannot select a foreground page
	e.From = "b"
	h.adoptGeckoSelection(s, e) // an outdated sender is no longer selected
	if w.activeTab().page != a {
		t.Fatal("stale input displaced the foreground tab")
	}
}
