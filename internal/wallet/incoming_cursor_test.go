package wallet

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"testing"

	"github.com/ethereum/go-ethereum/common/hexutil"
)

type incomingCursorFixture struct {
	head, archiveHead      uint64
	prunedBefore           uint64
	requests, archiveHeads int
	ranges                 [][2]uint64
	archiveRanges          [][2]uint64
	archiveDeposit         uint64
	deposits               []uint64
	mismatched             bool
	cancelPage             context.CancelFunc
}

func (f *incomingCursorFixture) node(t *testing.T, n Network) node {
	t.Helper()
	return node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		f.requests++
		if f.archiveHead > 0 && r.Method == http.MethodGet && r.URL.String() == n.indexer+"/finalized-head" {
			f.archiveHeads++
			return apiReply(map[string]uint64{"number": f.archiveHead}, 200), nil
		}
		if n.ID == "bsc" && r.URL.String() == n.indexer+"/stream" {
			var q struct{ FromBlock, ToBlock uint64 }
			if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
				return nil, err
			}
			f.archiveRanges = append(f.archiveRanges, [2]uint64{q.FromBlock, q.ToBlock})
			page := map[string]any{"header": map[string]uint64{"number": q.ToBlock, "timestamp": 90}}
			if q.ToBlock == f.archiveDeposit {
				log := incomingTestLog(bscUSDT)
				log["logIndex"] = 3
				page["logs"] = []any{log}
			}
			return apiReply(page, 200), nil
		}
		if r.Method != http.MethodPost || r.URL.String() != n.rpc {
			t.Fatalf("unexpected deposit request %s %s", r.Method, r.URL)
		}
		var q struct {
			Method string
			Params []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			return nil, err
		}
		var result any
		switch q.Method {
		case "eth_getBlockByNumber":
			var tag string
			if err := json.Unmarshal(q.Params[0], &tag); err != nil {
				return nil, err
			}
			height := f.head
			if tag == "finalized" && height == 0 {
				return apiReply(nil, http.StatusServiceUnavailable), nil
			}
			if tag != "finalized" {
				var err error
				height, err = hexutil.DecodeUint64(tag)
				if err != nil {
					return nil, err
				}
			}
			hash := fmt.Sprintf("0x%064x", height)
			if f.mismatched && tag != "finalized" {
				hash = fmt.Sprintf("0x%064x", height+999)
			}
			result = map[string]string{"number": hexutil.EncodeUint64(height), "hash": hash, "timestamp": hexutil.EncodeUint64(height + 1)}
		case "eth_getLogs":
			var filter struct{ FromBlock, ToBlock hexutil.Uint64 }
			if err := json.Unmarshal(q.Params[0], &filter); err != nil {
				return nil, err
			}
			from, to := uint64(filter.FromBlock), uint64(filter.ToBlock)
			f.ranges = append(f.ranges, [2]uint64{from, to})
			if from < f.prunedBefore {
				return apiReply(nil, http.StatusServiceUnavailable), nil
			}
			if f.cancelPage != nil {
				f.cancelPage()
				return nil, context.Canceled
			}
			logs := []map[string]any{}
			for _, height := range f.deposits {
				if height < from || height > to {
					continue
				}
				log := incomingTestLog(n.Assets[1])
				log["blockNumber"] = hexutil.EncodeUint64(height)
				log["transactionHash"] = fmt.Sprintf("0x%064x", height)
				logs = append(logs, log)
			}
			result = logs
		default:
			t.Fatal("unexpected RPC", q.Method)
		}
		return apiReply(map[string]any{"result": result}, 200), nil
	})}}
}

func reopenIncomingSnapshot(t *testing.T, snap Snapshot) Snapshot {
	t.Helper()
	stored, err := json.Marshal(snap)
	if err != nil {
		t.Fatal(err)
	}
	var reopened Snapshot
	if err := json.Unmarshal(stored, &reopened); err != nil {
		t.Fatal(err)
	}
	return reopened
}

func TestBSCDepositMigrationRetainsLiveAndVerifiedRangesOnce(t *testing.T) {
	complete := Snapshot{IncomingAnchor: 100, IncomingThrough: 125, IncomingStart: 1, IncomingIndexRead: true,
		IncomingBlock: &BlockCheckpoint{Height: 125}, ArchiveFirst: &ArchiveBoundary{Height: 22},
		Through: 127, HistoryStart: 1, HistoryComplete: true, History: []Activity{{Hash: "existing"}}}
	partial := complete
	partial.IncomingStart, partial.IncomingArchiveThrough, partial.IncomingIndexCursor = 87, 50, "stale"
	initial := accountState{ID: "fixture", Count: 2, Cache: map[string]Snapshot{"bsc": complete, "1/bsc": partial, "polygon": complete}}
	reopen := func(data accountState) accountState {
		t.Helper()
		raw, err := json.Marshal(data)
		if err != nil {
			t.Fatal(err)
		}
		data, err = decodeAccountState(raw, data.ID)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	migrated := reopen(initial)
	for _, key := range []string{"bsc", "1/bsc"} {
		x := migrated.Cache[key]
		if x.IncomingAnchor != 125 || x.IncomingStart != 126 || x.ArchiveFirst != nil || x.IncomingIndexCursor != "" || x.IncomingIndexRead ||
			x.IncomingThrough != 125 || *x.IncomingBlock != *complete.IncomingBlock || !x.HistoryComplete || x.Through != 127 || !slices.Equal(x.History, complete.History) {
			t.Fatal("wrong upgraded coverage", key, x)
		}
	}
	if migrated.Cache["1/bsc"].IncomingArchiveThrough != 50 || migrated.Cache["polygon"].IncomingStart != 1 || migrated.Cache["polygon"].ArchiveFirst == nil {
		t.Fatal("lost verified prefix or reset neighboring network")
	}
	migrated.Cache["bsc"] = complete
	migrated.Cache["1/bsc"] = partial
	again := reopen(migrated)
	if again.Cache["bsc"].IncomingStart != 1 || again.Cache["1/bsc"].IncomingStart != 87 {
		t.Fatal("repeated migration on restart")
	}
}

func TestStablecoinCursorsAdvanceIndependentlyAcrossRestartAndReset(t *testing.T) {
	const firstHead = 10_005
	f := incomingCursorFixture{head: firstHead, deposits: []uint64{5, firstHead - 1, firstHead + 1}}
	c := f.node(t, networks[6])
	ctx := withCursorVerification(t.Context())
	var snap Snapshot
	var seen int64
	fresh, more, err := c.monitorIncoming(ctx, incomingTestOwner, &snap, &seen)
	if err != nil || more || len(fresh) != 0 || seen != firstHead || snap.IncomingStart != 6 || snap.IncomingThrough != firstHead || snap.IncomingBlock == nil || snap.IncomingBlock.Height != firstHead || !slices.Equal(f.ranges, [][2]uint64{{6, firstHead}}) {
		t.Fatalf("incorrect initial monitor interval %+v, ranges %v, fresh %v, err %v", snap, f.ranges, fresh, err)
	}
	if err := c.backfillIncoming(ctx, incomingTestOwner, &snap); err != nil || snap.IncomingStart != 1 || len(snap.History) != 2 || snap.IncomingThrough != firstHead || snap.IncomingBlock.Height != firstHead {
		t.Fatalf("historical page moved the live cursor or missed old deposit: %+v %v", snap, err)
	}
	reopened := reopenIncomingSnapshot(t, snap)
	before := f.requests
	if err := c.backfillIncoming(ctx, incomingTestOwner, &reopened); err != nil || f.requests != before {
		t.Fatal("completed historical range caused network traffic", err)
	}
	f.head++
	f.mismatched = true
	if _, _, err := c.monitorIncoming(ctx, incomingTestOwner, &reopened); err == nil || reopened.IncomingThrough != firstHead || len(reopened.History) != 2 {
		t.Fatal("resumed on conflicting finalized block", err, reopened)
	}
	f.mismatched = false
	fresh, more, err = c.monitorIncoming(ctx, incomingTestOwner, &reopened)
	if err != nil || more || len(fresh) != 1 || fresh[0].Height != firstHead+1 || len(reopened.History) != 3 || reopened.IncomingStart != 1 || !slices.Equal(f.ranges, [][2]uint64{{6, firstHead}, {1, 5}, {f.head, f.head}}) {
		t.Fatal("monitor did not resume at last block + 1", f.ranges, fresh, err)
	}
	checkpoint := reopened.IncomingBlock
	reopened.resetIncoming()
	if reopened.IncomingStart != int64(f.head)+1 || reopened.IncomingThrough != int64(f.head) || reopened.IncomingBlock != checkpoint || len(reopened.History) != 3 || !c.incomingPending(reopened) {
		t.Fatal("manual reset lost rows or moved the live checkpoint", reopened)
	}
}

func TestDepositArchiveStartsDuringLiveOutageAndMeetsCatchup(t *testing.T) {
	for _, n := range []Network{networks[6], networks[7]} {
		t.Run(n.ID, func(t *testing.T) {
			const anchor = 3
			f := incomingCursorFixture{archiveHead: anchor, deposits: []uint64{2, 4, 20_001}}
			c := f.node(t, n)
			ctx := withCursorVerification(t.Context())
			var snap Snapshot
			if _, _, err := c.monitorIncoming(ctx, incomingTestOwner, &snap); err == nil || snap.IncomingThrough != 0 {
				t.Fatal("live outage advanced checkpoint", snap, err)
			}
			interrupted, cancel := context.WithCancel(ctx)
			f.cancelPage = cancel
			err := c.backfillIncoming(interrupted, incomingTestOwner, &snap)
			cancel()
			f.cancelPage = nil
			if err == nil || snap.IncomingAnchor != anchor || snap.IncomingStart != anchor+1 || snap.IncomingThrough != 0 || len(snap.History) != 0 {
				t.Fatal("failed first archive range lost anchor or claimed coverage", snap, err)
			}
			if err := c.backfillIncoming(ctx, incomingTestOwner, &snap); err != nil || snap.IncomingStart != 1 || snap.IncomingThrough != 0 || snap.IncomingBlock != nil || len(snap.History) != 1 || f.archiveHeads != 1 {
				t.Fatal("archive could not finish independently", snap, err)
			}
			reopened := reopenIncomingSnapshot(t, snap)
			calls := f.requests
			if err := c.backfillIncoming(ctx, incomingTestOwner, &reopened); err != nil || f.requests != calls {
				t.Fatal("completed archive attempted to access the network after restart", err)
			}
			reset := reopened
			n.resetArchive(&reset)
			if reset.IncomingStart != anchor+1 || reset.IncomingAnchor != anchor || reset.IncomingThrough != 0 || len(reset.History) != 1 {
				t.Fatal("manual reset before live recovery lost anchor or rows", reset)
			}
			f.head = anchor - 1
			if _, _, err := c.monitorIncoming(ctx, incomingTestOwner, &reopened); err == nil || reopened.IncomingThrough != 0 {
				t.Fatal("lagging provider established a baseline below the archived tip", reopened, err)
			}
			f.head, f.archiveHead = 23_010, 23_010
			for _, end := range []int64{10_003, 20_003, int64(f.head)} {
				_, more, err := c.monitorIncoming(ctx, incomingTestOwner, &reopened)
				if err != nil || more != (end < int64(f.head)) || reopened.IncomingAnchor != anchor || reopened.IncomingThrough != end || reopened.IncomingStart != 1 || reopened.IncomingBlock == nil || reopened.IncomingBlock.Height != end {
					t.Fatal("live catch-up diverged from completed archive", reopened, err)
				}
			}
			want := [][2]uint64{{1, anchor}, {1, anchor}, {4, 10_003}, {10_004, 20_003}, {20_004, f.head}}
			if n.ID == "bsc" && !slices.Equal(f.archiveRanges, want[4:]) {
				t.Fatal("missing archive check for an empty catch-up page", f.archiveRanges)
			}
			if !slices.Equal(f.ranges, want) || len(reopened.History) != 3 {
				t.Fatal("a persisted range or transfer was skipped or replayed", f.ranges, reopened.History)
			}
		})
	}
}

func TestBSCResumedMonitorVerifiesEmptyFinalPage(t *testing.T) {
	const start, head = 21_001, 21_100
	for _, through := range []int64{0, start - 1} {
		t.Run(fmt.Sprint(through), func(t *testing.T) {
			f := incomingCursorFixture{head: head, archiveHead: start - 1, archiveDeposit: head}
			c := f.node(t, networks[6])
			ctx := withCursorVerification(t.Context())
			snap := Snapshot{IncomingStart: 1, IncomingAnchor: start - 1, IncomingThrough: through}
			if _, _, err := c.monitorIncoming(ctx, incomingTestOwner, &snap); err == nil || snap.IncomingThrough != through || snap.IncomingBlock != nil {
				t.Fatal("lagging archive advanced an empty RPC page", snap, err)
			}
			f.archiveHead = head - 1
			if _, _, err := c.monitorIncoming(ctx, incomingTestOwner, &snap); err != nil || snap.IncomingThrough != head-1 || snap.IncomingBlock == nil || snap.IncomingBlock.Height != head-1 {
				t.Fatal("monitor failed to commit the verified prefix", snap, err)
			}
			snap = reopenIncomingSnapshot(t, snap)
			f.archiveHead = head
			if _, _, err := c.monitorIncoming(ctx, incomingTestOwner, &snap); err != nil || snap.IncomingThrough != head || snap.IncomingStart != 1 || len(snap.History) != 1 || snap.History[0].Height != head {
				t.Fatal("missing deposit at the last finalized block", snap, err)
			}
			before := f.requests
			if err := c.backfillIncoming(ctx, incomingTestOwner, &snap); err != nil || f.requests != before || !slices.Equal(f.archiveRanges, [][2]uint64{{start, head - 1}, {head, head}}) {
				t.Fatal("completed history was read again or a block was skipped", f.archiveRanges, err)
			}
		})
	}
}

func TestDepositFirstLiveAndArchiveCommits(t *testing.T) {
	initial := Snapshot{}
	live := Snapshot{IncomingThrough: 50_000, IncomingAnchor: 50_000, IncomingStart: 40_001}
	for _, tc := range []struct {
		archiveHead int64
		join        bool
	}{{3, false}, {40_000, true}, {49_999, true}, {50_001, false}} {
		archive := Snapshot{IncomingAnchor: tc.archiveHead, IncomingStart: 1}
		var current Snapshot
		current.installIncomingReverse(archive)
		if got := current.acceptsIncomingForward(initial, live); got != tc.join {
			t.Fatal("incorrect decision for concurrent live baseline", tc, got)
		}
		current.installIncomingForward(initial, live)
		if (current.IncomingThrough == live.IncomingThrough) != tc.join || current.IncomingStart != 1 || current.IncomingAnchor != tc.archiveHead {
			t.Fatal("live install lost concurrent progress", tc, current)
		}
		current = initial
		current.installIncomingForward(initial, live)
		if incomingArchiveEqual(current, initial) || current.IncomingStart != live.IncomingStart || current.IncomingAnchor != live.IncomingAnchor {
			t.Fatal("stale archive could overwrite a live-first baseline", current)
		}
	}
}
