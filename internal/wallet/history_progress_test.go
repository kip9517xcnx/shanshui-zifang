package wallet

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"testing"
	"time"
)

func TestLogRangeLimitsPreserveIntervalEdge(t *testing.T) {
	const owner = "0x9858EfFD232B4033E47d90003D41EC34EcaEda94"
	for _, provider := range []string{"default", tatumProvider} {
		for _, dir := range []string{"reverse", "forward"} {
			for _, mode := range []string{"range", "rate", "single-overflow"} {
				t.Run(provider+"/"+dir+"/"+mode, func(t *testing.T) {
					n := networks[0]
					n.api.provider = provider
					n.indexer = ""
					calls := 0
					c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
						var req struct {
							Method string
							Params []json.RawMessage
						}
						if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
							return nil, err
						}
						if req.Method == "eth_getBlockByNumber" {
							return apiReply(map[string]any{"result": map[string]string{"number": "0x4e20"}}, 200), nil
						}
						if req.Method != "eth_getLogs" {
							t.Fatal(req.Method)
						}
						calls++
						var f struct{ FromBlock, ToBlock string }
						_ = json.Unmarshal(req.Params[0], &f)
						var lo, hi int64
						fmt.Sscanf(f.FromBlock, "0x%x", &lo)
						fmt.Sscanf(f.ToBlock, "0x%x", &hi)
						width := hi - lo + 1
						if dir == "forward" && lo != 12001 || dir == "reverse" && hi != 12000 {
							t.Fatalf("wrong fixed edge %d..%d", lo, hi)
						}
						if provider == tatumProvider && width > 100 {
							t.Fatal("exceeded Tatum's cap", width)
						}
						message := "query returned more than 10000 results"
						if provider == tatumProvider {
							message = "block range exceeds maximum"
						}
						if mode == "rate" {
							message = "request rate limit exceeded"
						}
						if mode != "range" || width > 1 {
							return apiReply(map[string]any{"error": map[string]any{"code": -32005, "message": message}}, 200), nil
						}
						return apiReply(map[string]any{"result": []any{}}, 200), nil
					})}}
					snap := Snapshot{Through: 12000, HistoryStart: 12001, Quiet: map[string]int64{n.Assets[1].key(): 12000}}
					before, _ := json.Marshal(snap)
					var err error
					if dir == "reverse" {
						_, err = c.backfillHistory(t.Context(), owner, &snap)
					} else {
						_, _, err = c.scanHistory(t.Context(), owner, &snap)
					}
					if mode == "range" {
						if err != nil || dir == "reverse" && (snap.Through != 12000 || snap.HistoryStart != 12000 || snap.HistorySpan != 1) || dir == "forward" && snap.Through != 12001 {
							t.Fatalf("failed to commit single verified block: %v %+v", err, snap)
						}
					} else {
						after, _ := json.Marshal(snap)
						if err == nil || string(after) != string(before) || mode == "rate" && calls != 1 {
							t.Fatalf("bad retry side effects: %v calls=%d after=%s", err, calls, after)
						}
					}
				})
			}
		}
	}
}

func TestGeneralTatumLimitsForwardAndReverseRanges(t *testing.T) {
	n := networks[0]
	n.api.provider = tatumProvider
	if initial, step := (node{Network: n}).historyLimits(); initial != 100 || step != 100 {
		t.Fatal(initial, step)
	}
	logs := 0
	c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			return apiReply(map[string]any{"items": []any{}}, 200), nil
		}
		var q struct {
			Method string
			Params []struct{ FromBlock, ToBlock string }
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			return nil, err
		}
		if q.Method != "eth_getLogs" || len(q.Params) != 1 || q.Params[0].FromBlock != "0x385" || q.Params[0].ToBlock != "0x3e8" {
			t.Fatalf("bad reverse range: %+v", q)
		}
		logs++
		return apiReply(map[string]any{"result": []any{}}, 200), nil
	})}}
	snap := Snapshot{Through: 2000, HistoryStart: 1001, Quiet: map[string]int64{"native": 2000, n.Assets[1].key(): 2000}}
	if _, err := c.backfillHistory(t.Context(), "0x9858EfFD232B4033E47d90003D41EC34EcaEda94", &snap); err != nil || logs != 2 || snap.HistoryStart != 901 {
		t.Fatal(err, logs, snap)
	}
}

func TestFirstMonitorResumesAfterArchivedHead(t *testing.T) {
	const anchor = 600
	n := networks[0]
	n.indexer = ""
	fixture := incomingCursorFixture{head: anchor, deposits: []uint64{590, 601, 603}}
	c := fixture.node(t, n)
	ctx := withCursorVerification(t.Context())
	var archived Snapshot
	if _, err := c.backfillHistory(ctx, incomingTestOwner, &archived); err != nil || !c.archiveComplete(archived) || archived.Through != 0 || archived.HistoryAnchor != anchor || len(archived.History) != 1 {
		t.Fatal("archive failed to initialize independently", archived, err)
	}
	for _, head := range []uint64{anchor, anchor + 2} {
		t.Run(fmt.Sprint(head), func(t *testing.T) {
			snap := reopenIncomingSnapshot(t, archived)
			fixture.head, fixture.prunedBefore, fixture.ranges = head, anchor+1, nil
			fresh, more, err := c.scanHistory(ctx, incomingTestOwner, &snap)
			if err != nil || more || len(fresh) != 0 || snap.Through != int64(head) || snap.MonitorBlock == nil || snap.MonitorBlock.Height != int64(head) || !c.archiveComplete(snap) {
				t.Fatal("monitor could not join the saved archive", fixture.ranges, snap.Through, err)
			}
			if head == anchor {
				if len(fixture.ranges) != 0 || len(snap.History) != 1 {
					t.Fatal("unchanged tip re-read history", fixture.ranges)
				}
				return
			}
			if len(fixture.ranges) != 2 || fixture.ranges[0] != [2]uint64{anchor + 1, head} || fixture.ranges[1] != fixture.ranges[0] || len(snap.History) != 2 || snap.History[0].Height != 601 {
				t.Fatal("wrong first range or missing offline payment", fixture.ranges, snap.History)
			}
			fixture.head++
			fresh, more, err = c.scanHistory(ctx, incomingTestOwner, &snap)
			if err != nil || more || len(fresh) != 1 || fresh[0].Height != 603 || len(snap.History) != 3 {
				t.Fatal("new payment after catch-up should notify once", fresh, err)
			}
		})
	}
}

func TestArchiveScopeRestartAndNewToken(t *testing.T) {
	const owner = "0x9858EfFD232B4033E47d90003D41EC34EcaEda94"
	n := networks[0]
	old := Snapshot{Through: 2500, HistoryStart: 1, HistoryComplete: true, Quiet: map[string]int64{"native": 2500, n.Assets[1].key(): 2500}}
	calls := 0
	c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		calls++
		return nil, fmt.Errorf("unexpected archive request")
	})}}
	if c.historyPending(old) {
		t.Fatal("completed migrated scope scheduled old network reads")
	}
	if _, err := c.backfillHistory(t.Context(), owner, &old); err != nil || calls != 0 {
		t.Fatal("completed archive read chain", err, calls)
	}
	mismatch := old
	mismatch.HistoryStart = 300
	if !c.historyPending(mismatch) {
		t.Fatal("trusted legacy completion with unverified floor")
	}
	old.prepareHistory(n, old.Through+1, old.Through)
	added := Asset{Symbol: "NEW", Contract: "0x1111111111111111111111111111111111111111", Decimals: 6}
	n.Assets = append([]Asset{n.native(), n.Assets[1]}, added)
	c.Network = n
	c.http = &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var req struct {
			Method string
			Params []struct{ Address []string }
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, err
		}
		if req.Method != "eth_getLogs" || len(req.Params) != 1 || len(req.Params[0].Address) != 1 || req.Params[0].Address[0] != added.Contract {
			return nil, fmt.Errorf("queried unrelated scope: %+v", req)
		}
		return apiReply(map[string]any{"result": []any{}}, 200), nil
	})}
	if !c.historyPending(old) {
		t.Fatal("did not reopen new asset")
	}
	if _, err := c.backfillHistory(t.Context(), owner, &old); err != nil {
		t.Fatal(err)
	}
	if calls != 2 || !c.archiveComplete(old) || old.Through != 2500 || old.Quiet[added.key()] != 0 {
		t.Fatal("archive moved live baseline or rescanned other assets", calls, old)
	}
	var resumed Snapshot
	data, _ := json.Marshal(old)
	if err := json.Unmarshal(data, &resumed); err != nil {
		t.Fatal(err)
	}
	if _, err := c.backfillHistory(t.Context(), owner, &resumed); err != nil || calls != 2 {
		t.Fatal("completed archive re-read after restart", err, calls)
	}
	n.resetArchive(&resumed)
	if c.archiveComplete(resumed) || resumed.HistoryStart != 2501 || resumed.Through != 2500 || resumed.HistoryGeneration != 1 || old.HistoryStarts[added.key()] != 1 {
		t.Fatal("reset leaked or advanced monitor", resumed)
	}
}

func TestBlockscoutResumeOlderAddressPage(t *testing.T) {
	const owner = "0x9858EfFD232B4033E47d90003D41EC34EcaEda94"
	n := networks[0]
	n.Assets = []Asset{n.native()}
	requests := []string{}
	makeEntry := func(h int64) any {
		return map[string]any{"hash": fmt.Sprintf("0x%064x", h), "from": map[string]string{"hash": owner}, "to": map[string]string{"hash": owner}, "block_number": h, "value": "42", "timestamp": time.Unix(h, 0).UTC().Format(time.RFC3339)}
	}
	c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		q := r.URL.Query().Get("block_number")
		requests = append(requests, q)
		if q == "" {
			return apiReply(map[string]any{"items": []any{makeEntry(4500), makeEntry(4400)}, "next_page_params": map[string]int{"block_number": 4400, "index": 2}}, 200), nil
		}
		if q != "4400" {
			return nil, fmt.Errorf("bad cursor %q", q)
		}
		return apiReply(map[string]any{"items": []any{makeEntry(1950), makeEntry(400)}}, 200), nil
	})}}
	snap := Snapshot{Through: 4999, HistoryStart: 2000, Quiet: map[string]int64{"native": 4999}}
	if _, err := c.backfillHistory(t.Context(), owner, &snap); err != nil {
		t.Fatal(err)
	}
	if snap.HistoryStart != 2000 || snap.Through != 4999 || len(snap.History) != 0 || snap.HistoryComplete || snap.HistoryNativePage == "" || len(requests) != 1 {
		t.Fatal("failed to checkpoint descending page", snap)
	}
	raw, _ := json.Marshal(snap)
	var resumed Snapshot
	_ = json.Unmarshal(raw, &resumed)
	if _, err := c.backfillHistory(t.Context(), owner, &resumed); err != nil {
		t.Fatal(err)
	}
	if resumed.HistoryStart != 401 || len(resumed.History) != 1 {
		t.Fatal("skipped last boundary block", resumed)
	}
	if _, err := c.backfillHistory(t.Context(), owner, &resumed); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 3 || requests[2] != "4400" || len(resumed.History) != 2 || !n.archiveComplete(resumed) {
		t.Fatal("old page restarted at head", requests, resumed)
	}
	if _, err := c.backfillHistory(t.Context(), owner, &resumed); err != nil || len(requests) != 3 {
		t.Fatal("exhausted index restarted", err, requests)
	}
}

func TestBlockscoutBoundaryBlockCanSpanPages(t *testing.T) {
	const owner = "0x9858EfFD232B4033E47d90003D41EC34EcaEda94"
	n := networks[0]
	n.Assets = []Asset{n.native()}
	calls := 0
	c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		calls++
		page := map[string]any{"items": []any{map[string]any{"hash": fmt.Sprintf("0x%064x", calls), "from": map[string]string{"hash": owner}, "to": map[string]string{"hash": owner}, "block_number": 55, "value": "42", "timestamp": time.Unix(55, 0).UTC().Format(time.RFC3339)}}}
		if calls == 1 {
			page["next_page_params"] = map[string]int{"block_number": 55, "index": 2}
		} else if calls != 2 || r.URL.Query().Get("index") != "2" {
			t.Fatal("incorrect resume", r.URL)
		}
		return apiReply(page, 200), nil
	})}}
	snap := Snapshot{Through: 99, HistoryStart: 90, Quiet: map[string]int64{"native": 99}}
	if _, err := c.backfillHistory(t.Context(), owner, &snap); err != nil || calls != 1 || snap.HistoryStart != 56 || len(snap.History) != 1 {
		t.Fatal(err, calls, snap)
	}
	if _, err := c.backfillHistory(t.Context(), owner, &snap); err != nil || calls != 2 || len(snap.History) != 2 || !n.archiveComplete(snap) {
		t.Fatal(err, calls, snap)
	}
}

func TestTronArchiveRetriesSmallerWindowAndIncludesTimestampTies(t *testing.T) {
	const owner = "T9yD14Nj9j7xAB4dbGeiX9h8unkKHxuWwb"
	n := Network{ID: "tron", Tron: true, Assets: []Asset{nativeAsset("TRX", 6)}, indexer: "https://history.wallet.invalid"}
	fail := true
	calls := 0
	c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		calls++
		q := r.URL.Query()
		if q.Get("max_timestamp") != "110" {
			t.Fatal(q)
		}
		if fail {
			if q.Get("min_timestamp") != "107" {
				t.Fatalf("wrong initial range %v", q)
			}
			return apiReply(nil, 429), nil
		}
		if q.Get("min_timestamp") != "109" {
			t.Fatalf("retry didn't shrink: %v", q)
		}
		meta := map[string]string{}
		if q.Get("fingerprint") == "" {
			meta["fingerprint"] = "next-in-same-millisecond"
		} else if q.Get("fingerprint") != "next-in-same-millisecond" {
			t.Fatal(q)
		}
		return apiReply(map[string]any{"success": true, "data": []any{map[string]any{"txID": fmt.Sprintf("%064x", calls), "block_timestamp": 110, "raw_data": map[string]any{"contract": []any{map[string]any{"type": "TransferContract", "parameter": map[string]any{"value": map[string]any{"owner_address": owner, "to_address": owner, "amount": calls}}}}}, "ret": []any{map[string]string{"contractRet": "SUCCESS"}}}}, "meta": meta}, 200), nil
	})}}
	snap := Snapshot{Through: 122, HistoryStart: 111, HistoryFloor: 100, HistorySpan: 4, HistoryStarts: map[string]int64{"native": 111}, Quiet: map[string]int64{"native": 122}}
	if _, err := c.backfillHistory(t.Context(), owner, &snap); err == nil || snap.HistoryStart != 111 || snap.HistorySpan != 2 {
		t.Fatal(err, snap)
	}
	fail = false
	raw, _ := json.Marshal(snap)
	var reopened Snapshot
	_ = json.Unmarshal(raw, &reopened)
	if _, err := c.backfillHistory(t.Context(), owner, &reopened); err != nil || reopened.HistoryStart != 109 || reopened.Through != 122 || len(reopened.History) != 2 || calls != 3 {
		t.Fatal(err, calls, reopened)
	}
}

func TestArchivePageErrorsNeverAdvanceScope(t *testing.T) {
	const owner = "0x9858EfFD232B4033E47d90003D41EC34EcaEda94"
	n := networks[0]
	n.Assets = []Asset{n.native()}
	c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		return apiReply(map[string]any{"items": []any{map[string]any{"block_number": 55, "value": "12", "from": map[string]string{"hash": owner}, "hash": fmt.Sprintf("0x%064x", 55)}}}, 200), nil
	})}}
	snap := Snapshot{Through: 120, HistoryStart: 100, HistoryStarts: map[string]int64{"native": 100}, Quiet: map[string]int64{"native": 120}}
	before, _ := json.Marshal(snap)
	if _, err := c.backfillHistory(context.Background(), owner, &snap); err == nil {
		t.Fatal("index row missing time silently discarded")
	}
	after, _ := json.Marshal(snap)
	if string(before) != string(after) {
		t.Fatal("incomplete archive mutated progress")
	}
	beforeReset := snap
	live := snap
	live.Through = 121
	live.prepareHistory(n, 121, 121)
	n.resetArchive(&snap)
	expected := maps.Clone(snap.HistoryStarts)
	snap.installHistoryForward(beforeReset, live)
	if snap.Through != 121 || snap.HistoryGeneration != 1 || !maps.Equal(snap.HistoryStarts, expected) {
		t.Fatal("live commit overwrote reset", snap)
	}
}

func TestMalformedTrackedEventsDoNotAdvanceArchive(t *testing.T) {
	const owner = "0x9858EfFD232B4033E47d90003D41EC34EcaEda94"
	for _, n := range []Network{networks[0], networks[6]} {
		for _, kind := range []string{transferTopic, approvalTopic} {
			for _, bad := range []string{"data", "index"} {
				t.Run(n.ID+"/"+kind[:8]+"/"+bad, func(t *testing.T) {
					asset := n.Assets[1]
					key := asset.key()
					log := map[string]any{"address": asset.Contract, "transactionHash": fmt.Sprintf("0x%064x", 55), "logIndex": "0x1", "blockNumber": "0x37", "topics": []string{"0x" + kind, "0x0000000000000000000000009858effd232b4033e47d90003d41ec34ecaeda94", "0x0000000000000000000000001111111111111111111111111111111111111111"}, "data": fmt.Sprintf("0x%064x", 20)}
					if n.historyWindow() > 0 {
						log["logIndex"] = 1
					}
					if bad == "data" {
						log["data"] = "0xff"
					} else {
						delete(log, "logIndex")
					}
					c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
						if n.historyWindow() > 0 {
							return apiReply(map[string]any{"header": map[string]int{"number": 55, "timestamp": 110}, "logs": []any{log}}, 200), nil
						}
						return apiReply(map[string]any{"result": []any{log}}, 200), nil
					})}}
					snap := Snapshot{Through: 150, HistoryStart: 99, HistoryStarts: map[string]int64{"native": 1, key: 99}}
					old, _ := json.Marshal(snap)
					if _, err := c.backfillHistory(t.Context(), owner, &snap); err == nil {
						t.Fatal("incomplete event accepted")
					}
					now, _ := json.Marshal(snap)
					if string(old) != string(now) {
						t.Fatal("corrupt log marked completed", snap)
					}
				})
			}
		}
	}
}
