package wallet

import (
	"context"
	"encoding/json"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestBSCReviewOnlySchedulesUnverifiedAccountRanges(t *testing.T) {
	key := bscUSDT.key()
	base := Snapshot{IncomingAnchor: 100, IncomingThrough: 200, IncomingStart: 1, IncomingBlock: &BlockCheckpoint{Height: 200},
		Through: 212, HistoryStart: 1, HistoryComplete: true, ArchiveFirst: &ArchiveBoundary{Height: 32}}
	covered := base
	covered.HistoryStarts = map[string]int64{key: 101}
	legacy := base
	legacy.Quiet = map[string]int64{key: 200}
	archive := covered
	archive.HistoryAnchor, archive.Through = 212, 0
	onlyBaseline := base
	onlyBaseline.IncomingThrough = 100
	partial := base
	partial.IncomingStart, partial.IncomingArchiveThrough, partial.IncomingIndexCursor = 74, 30, "saved"
	partial.HistoryPrefixes = map[string]int64{key: 120}
	partial.HistoryStarts = map[string]int64{key: 150}
	partial.Through = 180
	other := base
	other.HistoryStarts = map[string]int64{"native": 1}
	other.Quiet = legacy.Quiet
	d := accountState{BSCDepositVersion: 1, Cache: map[string]Snapshot{"bsc": base, "1/bsc": covered, "2/bsc": partial,
		"3/bsc": legacy, "4/bsc": other, "5/bsc": archive, "6/bsc": onlyBaseline, "polygon": base}}
	d.migrateBSCDeposits()
	for _, k := range []string{"1/bsc", "3/bsc", "5/bsc", "6/bsc", "polygon"} {
		if got := d.Cache[k]; got.BSCReviewFrom != 0 || got.BSCReviewEnd != 0 || got.ArchiveFirst == nil {
			t.Fatalf("unexpected reset for %s: %+v", k, got)
		}
	}
	for _, k := range []string{"bsc", "4/bsc"} {
		got := d.Cache[k]
		if got.BSCReviewFrom != 101 || got.BSCReviewEnd != 200 || got.ArchiveFirst != nil || !networks[6].incomingPending(got) {
			t.Fatalf("missing deposit review for %s: %+v", k, got)
		}
	}
	partial.ArchiveFirst, partial.BSCReviewFrom, partial.BSCReviewEnd = nil, 121, 200
	if d.BSCDepositVersion != 2 || !reflect.DeepEqual(d.Cache["2/bsc"], partial) {
		t.Fatal("upgrade lost independent progress", d.Cache["2/bsc"])
	}
	f := incomingCursorFixture{archiveHead: 300}
	c := f.node(t, networks[6])
	if err := c.reviewBSCDeposits(t.Context(), incomingTestOwner, bscUSDT, &partial); err != nil || partial.BSCReviewFrom != 181 {
		t.Fatal("failed to skip the verified middle interval", partial, err)
	}
	if err := c.reviewBSCDeposits(t.Context(), incomingTestOwner, bscUSDT, &partial); err != nil || partial.BSCReviewFrom != 0 || !slices.Equal(f.archiveRanges, [][2]uint64{{121, 149}, {181, 200}}) {
		t.Fatal("wrong review ranges", f.archiveRanges, err)
	}
	reset := d.Cache["2/bsc"]
	c.resetArchive(&reset)
	if reset.BSCReviewFrom != 0 || reset.BSCReviewEnd != 0 || reset.IncomingStart != 201 || reset.IncomingThrough != 200 {
		t.Fatal("manual reset did not subsume the outstanding review", reset)
	}
}

func TestBSCReviewLagAllowsLiveAndReverseScansToAdvance(t *testing.T) {
	f := incomingCursorFixture{head: 250, archiveHead: 100, deposits: []uint64{12, 233}}
	c := f.node(t, networks[6])
	snap := Snapshot{IncomingStart: 98, IncomingAnchor: 100, IncomingThrough: 200, BSCReviewFrom: 101, BSCReviewEnd: 200}
	fresh, _, err := c.syncIncoming(t.Context(), incomingTestOwner, &snap)
	if err == nil || snap.IncomingStart != 1 || snap.IncomingThrough != 250 || snap.BSCReviewFrom != 101 || snap.BSCReviewEnd != 200 ||
		len(snap.History) != 2 || len(fresh) != 1 || fresh[0].Height != 233 {
		t.Fatal("review failure lost live or reverse progress", snap, fresh, err)
	}
	// The ordinary account scan can finish this range while the review waits.
	snap.HistoryStarts = map[string]int64{bscUSDT.key(): 101}
	snap.Through = 240
	before := f.requests
	if err := c.backfillIncoming(t.Context(), incomingTestOwner, &snap); err != nil || f.requests != before || c.incomingPending(snap) {
		t.Fatal("review re-read a range committed by the ordinary account scan", snap, err)
	}
}

func TestBSCReviewPersistsWatermarkAndStopsAtUpgradeHeight(t *testing.T) {
	s := NewSession(t.TempDir(), nil)
	defer s.Close()
	v := run(t, s, Command{Action: "import", Name: "Review", Words: publicWords, Password: testPassword}).(View)
	n := networks[6]
	s.catalog = []Network{n}
	s.useNetwork(n.ID)
	s.routeContext, s.cancelRoute = context.WithCancel(t.Context())
	if s.vault.data.BSCDepositVersion != 2 {
		t.Fatal("new wallet was created with an old deposit version")
	}
	local := Activity{Asset: "native", Hash: "local", Height: 120, At: 120000}
	if err := s.vault.change(func(d *accountState) {
		d.BSCDepositVersion = 1
		d.Cache[n.ID] = Snapshot{IncomingStart: 1, IncomingAnchor: 100, IncomingThrough: 200, Through: 120,
			HistoryStarts: map[string]int64{"native": 1, bscUSDT.key(): 1}, HistoryStart: 1, HistoryComplete: true,
			History: []Activity{local}, ArchiveFirst: &ArchiveBoundary{Height: 120}}
	}); err != nil {
		t.Fatal(err)
	}
	reopen := func() Snapshot {
		t.Helper()
		if err := s.vault.Unlock(v.Open.ID, testPassword); err != nil {
			t.Fatal(err)
		}
		return s.vault.data.Cache[n.ID]
	}
	if snap := reopen(); snap.BSCReviewFrom != 121 || n.archiveComplete(snap) || snap.ArchiveFirst != nil {
		t.Fatal("old wallet skipped its incomplete live tail", snap)
	}
	tip := 160
	var pages [][2]int
	s.client = &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case n.rpc:
			return apiReply(map[string]string{"result": "0x38"}, 200), nil
		case n.indexer + "/finalized-head":
			return apiReply(map[string]int{"number": tip}, 200), nil
		case n.indexer + "/stream":
			var q struct {
				FromBlock, ToBlock int
				Transactions       json.RawMessage
				Logs               []map[string][]string
			}
			if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
				return nil, err
			}
			to := "0x" + strings.Repeat("0", 24) + strings.ToLower(v.Addresses.EVM[2:])
			want := []map[string][]string{{"address": {bscUSDT.key()}, "topic0": {"0x" + transferTopic}, "topic2": {to}}}
			if q.Transactions != nil || !reflect.DeepEqual(q.Logs, want) {
				t.Fatal("wrong account or asset", q)
			}
			pages = append(pages, [2]int{q.FromBlock, q.ToBlock})
			if len(pages) == 1 {
				return apiReply(map[string]any{"header": map[string]int{"number": 147}}, 200), nil
			}
			log := incomingTestLog(bscUSDT)
			log["topics"].([]string)[2], log["logIndex"] = to, 3
			return apiReply(map[string]any{"header": map[string]int{"number": 200, "timestamp": 200}, "logs": []any{log}}, 200), nil
		}
		t.Fatalf("unexpected endpoint %s", r.URL)
		return nil, nil
	})}
	w := &monitor{s: s, slots: make(chan struct{}, 2), archiveSlots: make(chan struct{}, 1)}
	step := func() error { return w.archiveOne(t.Context(), s.work(node{n, s.client}, 0, v.Addresses.EVM)) }
	if err := step(); err != nil {
		t.Fatal(err)
	}
	snap := reopen()
	if snap.BSCReviewFrom != 148 || snap.ArchiveCheckedAt == 0 || snap.HistoryRevision != 0 || snap.IncomingStart != 1 {
		t.Fatal("partial page lost its verified watermark or changed the ledger", snap)
	}
	tip = 147
	if err := step(); err == nil || !incomingArchiveEqual(snap, s.vault.data.Cache[n.ID]) {
		t.Fatal("lagging index advanced the review", err)
	}
	snap.IncomingThrough = 250
	if err := s.vault.change(func(d *accountState) { d.Cache[n.ID] = snap }); err != nil {
		t.Fatal(err)
	}
	tip = 300
	if err := step(); err != nil {
		t.Fatal(err)
	}
	snap = reopen()
	if !n.archiveComplete(snap) || snap.ArchiveFirst == nil || snap.BSCReviewEnd != 0 || snap.IncomingThrough != 250 ||
		len(snap.History) != 2 || snap.History[0].Height != 200 || !slices.Contains(snap.History, local) {
		t.Fatal("review lost the final transfer, a local row, or live progress", snap)
	}
	if err := (node{n, s.client}).backfillIncoming(t.Context(), v.Addresses.EVM, &snap); err != nil || !slices.Equal(pages, [][2]int{{121, 160}, {148, 200}}) {
		t.Fatal("unexpected replay after restart", pages, err)
	}
}
