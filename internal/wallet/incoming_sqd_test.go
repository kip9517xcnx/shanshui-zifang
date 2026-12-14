package wallet

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"slices"
	"strings"
	"testing"
	"testing/iotest"
)

func TestHistoricalIncomingRangeSQDFallback(t *testing.T) {
	for _, mode := range []string{"complete", "empty second page", "malformed tail", "wrong recipient", "invalid index", "index lag"} {
		t.Run(mode, func(t *testing.T) {
			n := networks[7]
			const start, end = 100, 500_000
			var pages int
			c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.Path {
				case "", "/":
					return apiReply(map[string]any{"error": map[string]int{"code": -32005}}, 200), nil
				case "/datasets/polygon-mainnet/finalized-head":
					head := end
					if mode == "index lag" {
						head--
					}
					return apiReply(map[string]int{"number": head}, 200), nil
				case "/datasets/polygon-mainnet/stream":
					pages++
					var query struct {
						FromBlock, ToBlock int
						Transactions       json.RawMessage
						Logs               []map[string][]string
					}
					if err := json.NewDecoder(r.Body).Decode(&query); err != nil {
						return nil, err
					}
					wantLogs := []map[string][]string{{"address": {polygonUSDT0.key()}, "topic0": {"0x" + transferTopic}, "topic2": {"0x" + strings.Repeat("0", 24) + incomingTestOwner[2:]}}}
					if query.ToBlock != end || query.Transactions != nil || !reflect.DeepEqual(query.Logs, wantLogs) ||
						(pages == 1 && query.FromBlock != start) || (pages == 2 && query.FromBlock != start+1) || pages > 2 {
						t.Fatalf("incorrect SQD query: %+v", query)
					}
					if pages == 1 {
						log := incomingTestLog(polygonUSDT0)
						log["logIndex"] = 3
						if mode == "wrong recipient" {
							topics := log["topics"].([]string)
							topics[1], topics[2] = topics[2], topics[1]
						}
						if mode == "invalid index" {
							delete(log, "logIndex")
						}
						return apiReply(map[string]any{"header": map[string]int{"number": start, "timestamp": 60}, "logs": []any{log}}, 200), nil
					}
					switch mode {
					case "empty second page":
						return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(""))}, nil
					case "malformed tail":
						return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader("{"))}, nil
					}
					return apiReply(map[string]any{"header": map[string]int{"number": end, "timestamp": 70}}, 200), nil
				}
				t.Fatalf("unexpected endpoint %s", r.URL)
				return nil, nil
			})}}
			rows, err := c.historicalIncomingRange(t.Context(), incomingTestOwner, polygonUSDT0, start, end)
			if mode == "complete" {
				if err != nil || len(rows) != 1 || pages != 2 || rows[0].Amount != "1" || rows[0].Event != "3" || rows[0].Height != start || rows[0].At != 60000 {
					t.Fatalf("unexpected result: rows=%+v pages=%d err=%v", rows, pages, err)
				}
			} else if err == nil || len(rows) != 0 || mode == "index lag" && pages != 0 {
				t.Fatalf("accepted incomplete or malformed coverage: rows=%+v pages=%d err=%v", rows, pages, err)
			}
		})
	}
}

func TestIncomingArchivePageResumesFromProvenWatermark(t *testing.T) {
	const end = 90_000_000
	const watermark = 2_000_009
	var calls int
	c := node{networks[7], &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		calls++
		var q struct{ FromBlock, ToBlock int }
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			return nil, err
		}
		if r.Method != "POST" || r.URL.Path != "/datasets/polygon-mainnet/stream" || q.ToBlock != end {
			t.Fatal("unexpected request", r.Method, r.URL, q)
		}
		switch calls {
		case 1:
			if q.FromBlock != 1 {
				t.Fatal("first page did not start at 1", q)
			}
			return apiReply(map[string]any{"header": map[string]int{"number": watermark, "timestamp": 10}}, 200), nil
		case 2:
			if q.FromBlock != watermark+1 {
				t.Fatal("second page did not continue at next block", q)
			}
			log := incomingTestLog(polygonUSDT0)
			log["logIndex"] = 7
			return apiReply(map[string]any{"header": map[string]int{"number": end, "timestamp": 100}, "logs": []any{log}}, 200), nil
		}
		t.Fatal("unexpected request", calls)
		return nil, nil
	})}}
	rows, last, err := c.incomingArchivePage(t.Context(), incomingTestOwner, polygonUSDT0, 1, end)
	if err != nil || calls != 1 || last != watermark || len(rows) != 0 {
		t.Fatalf("first page rows=%+v last=%d calls=%d err=%v", rows, last, calls, err)
	}
	rows, last, err = c.incomingArchivePage(t.Context(), incomingTestOwner, polygonUSDT0, last+1, end)
	if err != nil || calls != 2 || last != end || len(rows) != 1 || rows[0].Height != end || rows[0].Event != "7" || rows[0].Amount != "1" {
		t.Fatalf("second page rows=%+v last=%d calls=%d err=%v", rows, last, calls, err)
	}
}

func TestIncomingArchivePageRejectsUnverifiedWatermark(t *testing.T) {
	for _, mode := range []string{"before start", "after end", "wrong contract", "missing position", "interrupted body"} {
		t.Run(mode, func(t *testing.T) {
			c := node{networks[7], &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
				height := 1000
				log := incomingTestLog(polygonUSDT0)
				log["logIndex"] = 100
				switch mode {
				case "before start":
					height = 10
				case "after end":
					height = 1001
				case "wrong contract":
					log["address"] = bscUSDT.Contract
				case "missing position":
					delete(log, "logIndex")
				}
				resp := apiReply(map[string]any{"header": map[string]int{"number": height, "timestamp": 100}, "logs": []any{log}}, 200)
				if mode == "interrupted body" {
					resp.Body = io.NopCloser(io.MultiReader(resp.Body, iotest.ErrReader(io.ErrUnexpectedEOF)))
				}
				return resp, nil
			})}}
			if rows, last, err := c.incomingArchivePage(t.Context(), incomingTestOwner, polygonUSDT0, 100, 1000); err == nil || len(rows) != 0 || last != 0 {
				t.Fatalf("unverified watermark or rows returned: %+v %d %v", rows, last, err)
			}
		})
	}
}

func TestSyncIncomingJoinsArchiveAndRecentRanges(t *testing.T) {
	const head = 100_000
	var archiveReads int
	c := node{networks[7], &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host == "polygon.gateway.tenderly.co" {
			return apiReply(nil, http.StatusTooManyRequests), nil
		}
		switch r.URL.Path {
		case "", "/":
			var q struct{ Method string }
			if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
				return nil, err
			}
			switch q.Method {
			case "eth_getBlockByNumber":
				return apiReply(map[string]any{"result": map[string]string{"number": fmt.Sprintf("0x%x", head)}}, 200), nil
			case "eth_getLogs":
				return apiReply(map[string]any{"result": []any{}}, 200), nil
			}
		case "/datasets/polygon-mainnet/finalized-head":
			return apiReply(map[string]int{"number": head}, 200), nil
		case "/datasets/polygon-mainnet/stream":
			var q struct{ FromBlock, ToBlock int }
			if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
				return nil, err
			}
			archiveReads++
			if archiveReads == 1 && (q.FromBlock != 1 || q.ToBlock != 80_000) || archiveReads == 2 && (q.FromBlock != 40_001 || q.ToBlock != 70_000) || archiveReads > 2 {
				t.Fatalf("archive request %d = %+v", archiveReads, q)
			}
			last := q.ToBlock
			if archiveReads == 1 {
				last = 40_000
			}
			log := incomingTestLog(polygonUSDT0)
			log["transactionHash"] = fmt.Sprintf("0x%064x", last)
			log["logIndex"] = 0
			return apiReply(map[string]any{"header": map[string]int{"number": last, "timestamp": last}, "logs": []any{log}}, 200), nil
		}
		t.Fatalf("unexpected request to %s", r.URL)
		return nil, nil
	})}}
	snap := Snapshot{IncomingStart: 90_001, IncomingThrough: head, IncomingIndexRead: true}
	fresh, more, err := c.syncIncoming(t.Context(), incomingTestOwner, &snap)
	if err != nil || !more || len(fresh) != 0 || len(snap.History) != 1 || snap.IncomingStart != 80_001 || snap.IncomingArchiveThrough != 40_000 || snap.IncomingThrough != head {
		t.Fatalf("disjoint ranges: snapshot=%+v fresh=%+v more=%v err=%v", snap, fresh, more, err)
	}
	fresh, more, err = c.syncIncoming(t.Context(), incomingTestOwner, &snap)
	if err != nil || more || len(fresh) != 0 || len(snap.History) != 2 || snap.IncomingStart != 1 || snap.IncomingArchiveThrough != 0 || snap.IncomingThrough != head {
		t.Fatalf("joined ranges: snapshot=%+v fresh=%+v more=%v err=%v", snap, fresh, more, err)
	}
	completed := slices.Clone(snap.History)
	fresh, more, err = c.syncIncoming(t.Context(), incomingTestOwner, &snap)
	if err != nil || more || len(fresh) != 0 || archiveReads != 2 || !slices.Equal(snap.History, completed) {
		t.Fatalf("replayed completed history: snapshot=%+v fresh=%+v more=%v err=%v", snap, fresh, more, err)
	}
}

func TestBSCEmptyRPCRequiresCompleteArchiveBeforeClosingGap(t *testing.T) {
	const head = 20_000
	n := networks[6]
	ready := false
	var pages, heads int
	c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.String() {
		case n.rpc:
			var req struct{ Method string }
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				return nil, err
			}
			if req.Method == "eth_getBlockByNumber" {
				return apiReply(map[string]any{"result": map[string]string{"number": fmt.Sprintf("0x%x", head)}}, 200), nil
			}
			if req.Method != "eth_getLogs" {
				t.Fatal("unexpected RPC", req.Method)
			}
			return apiReply(map[string]any{"result": []any{}}, 200), nil
		case n.indexer + "/finalized-head":
			heads++
			if !ready || heads == 3 || heads == 5 {
				return apiReply(nil, http.StatusTooManyRequests), nil
			}
			return apiReply(map[string]int{"number": head}, 200), nil
		case n.indexer + "/stream":
			var req struct{ FromBlock, ToBlock int }
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				return nil, err
			}
			pages++
			if req.ToBlock != head || req.FromBlock != 10_001 && req.FromBlock != 15_001 {
				t.Fatalf("archive advanced past an unverified gap: %+v", req)
			}
			if req.FromBlock == 10_001 {
				log := incomingTestLog(bscUSDT)
				log["logIndex"] = 3
				return apiReply(map[string]any{"header": map[string]int{"number": 15_000, "timestamp": 90}, "logs": []any{log}}, 200), nil
			}
			return apiReply(map[string]any{"header": map[string]int{"number": head}}, 200), nil
		}
		t.Fatal("unexpected lookup", r.URL)
		return nil, nil
	})}}
	var snap Snapshot
	if _, _, err := c.monitorIncoming(t.Context(), incomingTestOwner, &snap); err != nil || snap.IncomingStart != head+1 || snap.IncomingThrough != head {
		t.Fatal("empty live baseline skipped its own window", err, snap)
	}
	snap.IncomingIndexRead = true
	snap.IncomingArchiveThrough = 10_000
	if err := c.backfillIncoming(t.Context(), incomingTestOwner, &snap); err == nil || snap.IncomingStart != head+1 || snap.IncomingArchiveThrough != 10_000 || len(snap.History) != 0 {
		t.Fatal("empty RPC response closed a gap during an archive outage", err, snap)
	}
	// The narrow scan still fails, but the prefix worker obtains the next
	// verified page. Resume the last gap without dropping the recovered row.
	ready = true
	snap = reopenIncomingSnapshot(t, snap)
	if err := c.backfillIncoming(t.Context(), incomingTestOwner, &snap); err == nil || snap.IncomingStart != head+1 || snap.IncomingArchiveThrough != 15_000 || pages != 1 || len(snap.History) != 1 {
		t.Fatal("partial prefix could not be resumed", err, snap, pages)
	}
	snap = reopenIncomingSnapshot(t, snap)
	if err := c.backfillIncoming(t.Context(), incomingTestOwner, &snap); err != nil || snap.IncomingStart != 1 || snap.IncomingThrough != head || pages != 2 || len(snap.History) != 1 || snap.History[0].Height != 15_000 {
		t.Fatal("gap closed without recovering the hidden event", err, snap, pages)
	}
	snap = reopenIncomingSnapshot(t, snap)
	if err := c.backfillIncoming(t.Context(), incomingTestOwner, &snap); err != nil || pages != 2 || len(snap.History) != 1 {
		t.Fatal("verified coverage was replayed on restart", err, pages)
	}
}

func TestLiveIncomingRangeUsesRPCFirst(t *testing.T) {
	for _, cancelRPC := range []bool{false, true} {
		ctx, cancel := context.WithCancel(t.Context())
		var calls int
		c := node{networks[6], &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
			calls++
			if r.URL.Host != "bsc-rpc.publicnode.com" {
				t.Fatalf("unexpected fallback to %s", r.URL)
			}
			if cancelRPC {
				cancel()
				return nil, context.Canceled
			}
			return apiReply(map[string]any{"result": []any{}}, 200), nil
		})}}
		rows, _, err := c.readIncomingRange(ctx, incomingTestOwner, bscUSDT, 100, 101, incomingBaseline)
		cancel()
		if calls != 1 || len(rows) != 0 || (cancelRPC && !errors.Is(err, context.Canceled)) || (!cancelRPC && err != nil) {
			t.Fatalf("calls=%d, rows=%+v, err=%v", calls, rows, err)
		}
	}
}
