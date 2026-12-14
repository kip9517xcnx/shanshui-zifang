package wallet

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

func incomingIndexFixture(n Network, hash, to, contract string) map[string]any {
	if n.ID == "bsc" {
		return map[string]any{"transactionHash": hash, "to": to, "type": "transfer", "timestamp": int64(100), "tokenInfo": map[string]string{"address": contract}, "value": "123456789"}
	}
	return map[string]any{"transaction_hash": hash, "to": map[string]string{"hash": to}, "token": map[string]string{"address_hash": contract}, "total": map[string]string{"value": "123456789"}}
}

func incomingIndexPage(n Network, items []any) map[string]any {
	if n.ID == "bsc" {
		return map[string]any{"operations": items}
	}
	return map[string]any{"items": items, "next_page_params": nil}
}

func TestIndexedIncomingConfirmsHintsOnBoundRPC(t *testing.T) {
	for _, n := range []Network{networks[6], networks[7]} {
		t.Run(n.ID, func(t *testing.T) {
			asset := n.Assets[1]
			hash := incomingTestLog(asset)["transactionHash"].(string)
			hash2, future, failed := "0x"+strings.Repeat("bb", 32), "0x"+strings.Repeat("cc", 32), "0x"+strings.Repeat("dd", 32)
			item := func(h string) map[string]any { return incomingIndexFixture(n, h, incomingTestOwner, asset.Contract) }
			items := []any{item(hash), item(hash), item(hash2), item(future), item(failed),
				incomingIndexFixture(n, hash, asset.Contract, asset.Contract), incomingIndexFixture(n, hash, incomingTestOwner, incomingTestOwner)}
			n.rpc = "https://rpc.wallet.invalid"
			n.api = apiEndpoints{provider: tatumProvider, key: "fixture"}
			var receipts, blocks int
			c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodGet {
					if r.Header.Get("x-api-key") != "" || strings.Contains(r.URL.String(), "fixture") || r.URL.Query().Get("token") != asset.Contract {
						t.Fatal("wrong index credentials or contract")
					}
					if n.ID == "bsc" {
						if r.URL.Host != "api.binplorer.com" || r.URL.Path != "/getAddressHistory/"+incomingTestOwner || r.URL.Query().Get("apiKey") != "freekey" || r.URL.Query().Get("limit") != "10" || r.URL.Query().Get("type") != "transfer" {
							t.Fatal("wrong BSC address query", r.URL)
						}
					} else if r.URL.Host != "polygon.blockscout.com" || r.URL.Path != "/api/v2/addresses/"+incomingTestOwner+"/token-transfers" {
						t.Fatal("wrong Polygon address query", r.URL)
					}
					return apiReply(incomingIndexPage(n, items), 200), nil
				}
				if r.URL.Host != "rpc.wallet.invalid" || r.Header.Get("x-api-key") != "fixture" {
					t.Fatal("receipt and event reads must use the selected RPC")
				}
				var req struct {
					Method string
					Params []any
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					return nil, err
				}
				var result any
				switch req.Method {
				case "eth_getTransactionReceipt":
					receipts++
					h := req.Params[0].(string)
					height, status := "0x10", "0x1"
					if h == future {
						height = "0x12"
					}
					if h == failed {
						status = "0x0"
					}
					logs := []any{}
					if h == hash || h == hash2 {
						log := incomingTestLog(asset)
						log["transactionHash"], log["blockHash"] = h, hash
						logs = append(logs, log)
						if h == hash {
							second := incomingTestLog(asset)
							second["logIndex"], second["blockHash"] = "0x4", hash
							logs = append(logs, second)
						}
					}
					result = map[string]any{"transactionHash": h, "blockNumber": height, "blockHash": hash, "status": status, "logs": logs}
				case "eth_getBlockByNumber":
					blocks++
					result = map[string]string{"number": "0x10", "timestamp": "0x64", "hash": hash}
				default:
					t.Fatalf("unexpected RPC %s", req.Method)
				}
				return apiReply(map[string]any{"result": result}, 200), nil
			})}}
			rows, next, err := c.indexedIncoming(t.Context(), incomingTestOwner, asset, 17, "")
			if err != nil || next == "" || len(rows) != 0 || receipts != 0 || blocks != 0 {
				t.Fatal("discovery mixed unconfirmed rows or requests into page", next, err)
			}
			rows, next, err = c.indexedIncoming(t.Context(), incomingTestOwner, asset, 17, next)
			if err != nil || next == "" || len(rows) != 2 || rows[0].Hash != hash || rows[0].Event != "3" || rows[1].Event != "4" || receipts != 1 || blocks != 1 {
				t.Fatalf("rows=%+v, next=%q err=%v, receipts=%d blocks=%d", rows, next, err, receipts, blocks)
			}
			rows, next, err = c.indexedIncoming(t.Context(), incomingTestOwner, asset, 17, next)
			if err != nil || next == "" || len(rows) != 1 || rows[0].Hash != hash2 || receipts != 2 || blocks != 2 {
				t.Fatal("second transaction lost", rows, next, err)
			}
			rows, next, err = c.indexedIncoming(t.Context(), incomingTestOwner, asset, 17, next)
			if err != nil || next == "" || len(rows) != 0 || receipts != 3 || blocks != 2 {
				t.Fatal("unfinalized transaction applied", rows, next, err)
			}
			rows, next, err = c.indexedIncoming(t.Context(), incomingTestOwner, asset, 17, next)
			if err != nil || next != "" || len(rows) != 0 || receipts != 4 || blocks != 2 {
				t.Fatalf("failed tx replay: rows=%+v next=%q err=%v", rows, next, err)
			}
		})
	}
}

func TestIndexedIncomingBoundsAndErrors(t *testing.T) {
	n := networks[7]
	asset := n.Assets[1]
	for _, tc := range []struct {
		name                string
		count               int
		badPage, badReceipt bool
	}{
		{name: "empty"}, {name: "bounded", count: 20}, {name: "unusable index", badPage: true}, {name: "mismatched receipt", count: 1, badReceipt: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			items := make([]any, 0, tc.count)
			for i := 0; i < tc.count; i++ {
				items = append(items, incomingIndexFixture(n, fmt.Sprintf("0x%064x", i+1), incomingTestOwner, asset.Contract))
			}
			var receipts int
			c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
				if r.Method == http.MethodGet {
					if tc.badPage {
						return apiReply(map[string]any{}, 200), nil
					}
					return apiReply(incomingIndexPage(n, items), 200), nil
				}
				var req struct {
					Method string
					Params []any
				}
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					return nil, err
				}
				var result any
				switch req.Method {
				case "eth_getTransactionReceipt":
					receipts++
					h := req.Params[0].(string)
					if tc.badReceipt {
						h = fmt.Sprintf("0x%064x", 99)
					}
					result = map[string]any{"transactionHash": h, "blockNumber": fmt.Sprintf("0x%x", receipts), "blockHash": h, "status": "0x1", "logs": []any{}}
				default:
					t.Fatal("unexpected RPC", req.Method)
				}
				return apiReply(map[string]any{"result": result}, 200), nil
			})}}
			rows, next, err := c.indexedIncoming(t.Context(), incomingTestOwner, asset, 100, "")
			if (next != "") != (tc.count > 0) || len(rows) != 0 || (err != nil) != tc.badPage || receipts != 0 {
				t.Fatalf("rows=%+v next=%q err=%v receipts=%d", rows, next, err, receipts)
			}
			if next != "" {
				rows, resumed, err := c.indexedIncoming(t.Context(), incomingTestOwner, asset, 100, next)
				if len(rows) != 0 || receipts != 1 || (err != nil) != tc.badReceipt || (resumed == next) != tc.badReceipt {
					t.Fatal("unverified hash was consumed or successful hash was replayed", rows, resumed, err)
				}
			}
		})
	}
}

func TestIndexedIncomingResumesPolygonPages(t *testing.T) {
	n := networks[7]
	asset := n.Assets[1]
	var pages int
	seen := map[string]bool{}
	c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			pages++
			first, last := 1, 50
			var next any
			q := r.URL.Query()
			switch pages {
			case 1:
				next = map[string]any{"block_number": 200, "index": 4, "token": "bogus", "url": "https://other.invalid", "items_count": 50}
			case 2:
				if r.URL.Host != "polygon.blockscout.com" || len(q) != 3 || q.Get("index") != "4" || q.Get("block_number") != "200" || q.Get("token") != asset.Contract {
					t.Fatal("untrusted pagination fields propagated", r.URL)
				}
				first, last = 51, 53
			default:
				t.Fatal("unexpected extra index request")
			}
			items := []any{}
			for i := first; i <= last; i++ {
				items = append(items, incomingIndexFixture(n, fmt.Sprintf("0x%064x", i), incomingTestOwner, asset.Contract))
			}
			return apiReply(map[string]any{"items": items, "next_page_params": next}, 200), nil
		}
		var req struct {
			Method string
			Params []string
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			return nil, err
		}
		if req.Method != "eth_getTransactionReceipt" || seen[req.Params[0]] {
			t.Fatal("repeated or unexpected RPC", req)
		}
		hash := req.Params[0]
		seen[hash] = true
		return apiReply(map[string]any{"result": map[string]any{"transactionHash": hash, "blockHash": hash, "blockNumber": "0x1", "status": "0x1", "logs": []any{}}}, 200), nil
	})}}
	cursor := ""
	for i := 0; i < 55; i++ {
		before := len(seen)
		// A session reloads this field by decoding the saved snapshot.
		saved, err := json.Marshal(Snapshot{IncomingIndexCursor: cursor})
		if err != nil {
			t.Fatal(err)
		}
		var snapshot Snapshot
		if err := json.Unmarshal(saved, &snapshot); err != nil {
			t.Fatal(err)
		}
		_, next, err := c.indexedIncoming(t.Context(), incomingTestOwner, asset, 100, snapshot.IncomingIndexCursor)
		if err != nil || len(seen)-before > 1 {
			t.Fatal("invalid index step", err)
		}
		cursor = next
		if cursor == "" {
			break
		}
	}
	if len(seen) != 53 || pages != 2 || cursor != "" {
		t.Fatal("skipped hints or repeated pages", len(seen), pages)
	}
}

func TestDepositIndexPersistsDiscoveryAndResumesAtFailedHash(t *testing.T) {
	for _, n := range []Network{networks[6], networks[7]} {
		t.Run(n.ID, func(t *testing.T) {
			asset := n.Assets[1]
			hashes := []string{fmt.Sprintf("0x%064x", 1), fmt.Sprintf("0x%064x", 2), fmt.Sprintf("0x%064x", 3)}
			var pages, requests int
			var receipts []string
			var current string
			failBlock := true
			c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
				requests++
				if deadline, ok := r.Context().Deadline(); !ok || time.Until(deadline) < 15*time.Second || time.Until(deadline) > 20*time.Second {
					t.Fatal("index step did not receive an independent 20-second budget", deadline)
				}
				if r.Method == http.MethodGet {
					pages++
					var items []any
					for _, h := range hashes {
						items = append(items, incomingIndexFixture(n, h, incomingTestOwner, asset.Contract))
					}
					return apiReply(incomingIndexPage(n, items), 200), nil
				}
				var q struct {
					Method string
					Params []any
				}
				if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
					return nil, err
				}
				switch q.Method {
				case "eth_getTransactionReceipt":
					current = q.Params[0].(string)
					receipts = append(receipts, current)
					log := incomingTestLog(asset)
					log["transactionHash"], log["blockHash"] = current, current
					return apiReply(map[string]any{"result": map[string]any{"transactionHash": current, "blockNumber": "0x10", "blockHash": current, "status": "0x1", "logs": []any{log}}}, 200), nil
				case "eth_getBlockByNumber":
					hash := current
					if failBlock && hash == hashes[1] {
						hash = hashes[0]
					}
					return apiReply(map[string]any{"result": map[string]string{"number": "0x10", "timestamp": "0x64", "hash": hash}}, 200), nil
				}
				t.Fatalf("unexpected request %s", q.Method)
				return nil, nil
			})}}
			snap := Snapshot{IncomingAnchor: 20}
			step := func() error { return c.backfillIncomingIndex(t.Context(), incomingTestOwner, asset, &snap) }
			if err := step(); err != nil || snap.IncomingIndexCursor == "" || len(receipts) != 0 || len(snap.History) != 0 {
				t.Fatal("discovery did not checkpoint its unverified hashes", snap, err)
			}
			snap = reopenIncomingSnapshot(t, snap)
			if err := step(); err != nil || len(snap.History) != 1 || snap.History[0].Hash != hashes[0] {
				t.Fatal("verified row did not commit with the new cursor", snap, err)
			}
			pending := snap.IncomingIndexCursor
			if err := step(); err == nil || snap.IncomingIndexCursor != pending || len(snap.History) != 1 || snap.IncomingIndexRead || snap.IncomingIndexRetryAt <= nowMS() || snap.IncomingIndexRetryAt > nowMS()+15_000 {
				t.Fatal("failed block confirmation lost the candidate or previous row", snap, err)
			}
			snap = reopenIncomingSnapshot(t, snap)
			calls := requests
			if err := step(); err != nil || requests != calls {
				t.Fatal("restart ignored the persisted retry time", requests, err)
			}
			failBlock, snap.IncomingIndexRetryAt = false, nowMS()-1
			for range 2 {
				if err := step(); err != nil {
					t.Fatal(err)
				}
			}
			if !snap.IncomingIndexRead || snap.IncomingIndexCursor != "" || len(snap.History) != 3 || pages != 1 || !slices.Equal(receipts, []string{hashes[0], hashes[1], hashes[1], hashes[2]}) {
				t.Fatal("address page or verified transactions were lost or replayed", pages, receipts, snap)
			}
		})
	}
}

func TestBSCIncomingPagesAdvanceAcrossSameSecond(t *testing.T) {
	n := networks[6]
	asset := n.Assets[1]
	at := time.Now().Add(-time.Hour).Unix()
	var calls int
	c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		before := r.URL.Query().Get("timestamp")
		want := []string{"", strconv.FormatInt(at, 10), strconv.FormatInt(at-1, 10)}
		if before != want[calls] {
			t.Fatalf("before=%q want %q", before, want[calls])
		}
		calls++
		items := []any{}
		if before != want[2] {
			for i := 0; i < 10; i++ {
				item := incomingIndexFixture(n, fmt.Sprintf("0x%064x", i+1), incomingTestOwner, asset.Contract)
				item["timestamp"] = at
				items = append(items, item)
			}
		}
		return apiReply(incomingIndexPage(n, items), 200), nil
	})}}
	cursor := ""
	for i, want := range []int{10, 10, 0} {
		hashes, next, err := c.bscIncomingHints(t.Context(), incomingTestOwner, asset.Contract, cursor)
		if err != nil || len(hashes) != want || next == cursor || i == 2 && next != "" {
			t.Fatalf("hashes=%d next=%q err=%v", len(hashes), next, err)
		}
		cursor = next
	}
}

func TestBSCIncomingIndexRejectsReplayedPageAndLimitsFreeKeyAge(t *testing.T) {
	n := networks[6]
	asset := n.Assets[1]
	cutoff := time.Now().Add(-time.Hour).Unix()
	calls := 0
	c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		want := strconv.FormatInt(cutoff-int64(calls), 10)
		if r.URL.Query().Get("timestamp") != want || r.URL.Query().Has("before") {
			t.Fatal("wrong timestamp query", r.URL)
		}
		calls++
		item := incomingIndexFixture(n, fmt.Sprintf("0x%064x", 1), incomingTestOwner, asset.Contract)
		item["timestamp"] = cutoff + 100
		return apiReply(incomingIndexPage(n, []any{item}), 200), nil
	})}}
	for _, since := range []int64{cutoff, time.Now().Add(-31 * 24 * time.Hour).Unix()} {
		hashes, next, err := c.bscIncomingHints(t.Context(), incomingTestOwner, asset.Contract, strconv.FormatInt(since, 10))
		if err != nil || len(hashes) != 0 || next != "" {
			t.Fatalf("replayed or unavailable index returned history: rows=%d next=%s err=%v", len(hashes), next, err)
		}
	}
	if calls != 2 {
		t.Fatal("wrong number of index attempts", calls)
	}
}

func TestIndexedIncomingArchiveFallback(t *testing.T) {
	for _, n := range []Network{networks[6], networks[7]} {
		for _, scenario := range []string{"receipt denied", "pruned receipt", "block denied", "wrong chain", "archive unavailable", "canceled"} {
			t.Run(n.ID+"/"+scenario, func(t *testing.T) {
				asset := n.Assets[1]
				hash := incomingTestLog(asset)["transactionHash"].(string)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				n.rpc = "https://primary.invalid"
				n.api = apiEndpoints{provider: tatumProvider, key: "fixture", jsonRPC: n.rpc + "/v1"}
				archiveHost := map[string]string{"bsc": "bsc-dataseed.bnbchain.org", "polygon": "polygon.drpc.org"}[n.ID]
				var primary, checks, archiveReads int
				c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
					if r.Method == http.MethodGet {
						item := incomingIndexFixture(n, hash, incomingTestOwner, asset.Contract)
						return apiReply(incomingIndexPage(n, []any{item}), 200), nil
					}
					var req struct{ Method string }
					if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
						return nil, err
					}
					switch r.URL.Host {
					case "primary.invalid":
						primary++
						if r.Header.Get("x-api-key") != "fixture" || r.URL.Path != "/v1" {
							t.Fatal("lost user-selected provider credentials")
						}
						if scenario == "canceled" {
							cancel()
						}
						if scenario == "pruned receipt" {
							return apiReply(map[string]any{"result": nil}, 200), nil
						}
						if scenario != "block denied" || req.Method == "eth_getBlockByNumber" {
							return apiReply(nil, 403), nil
						}
					case archiveHost:
						if r.URL.Path != "" || r.Header.Get("x-api-key") != "" || r.Header.Get("Authorization") != "" {
							t.Fatal("archive used selected provider settings", r.URL.Path)
						}
						if req.Method == "eth_chainId" {
							checks++
							id := n.ChainID
							if scenario == "wrong chain" {
								id++
							}
							return apiReply(map[string]string{"result": fmt.Sprintf("0x%x", id)}, 200), nil
						}
						if checks != 1 {
							t.Fatal("archive confirmation before chain ID verification")
						}
						archiveReads++
						if scenario == "archive unavailable" {
							return apiReply(nil, 503), nil
						}
					default:
						t.Fatal("unexpected host", r.URL.Host)
					}
					var result any
					switch req.Method {
					case "eth_getTransactionReceipt":
						log := incomingTestLog(asset)
						log["blockHash"] = hash
						result = map[string]any{"transactionHash": hash, "blockNumber": "0x10", "blockHash": hash, "status": "0x1", "logs": []any{log}}
					case "eth_getBlockByNumber":
						result = map[string]string{"number": "0x10", "hash": hash, "timestamp": "0x64"}
					default:
						t.Fatal("unexpected RPC", req.Method)
					}
					return apiReply(map[string]any{"result": result}, 200), nil
				})}}
				_, discovered, err := c.indexedIncoming(ctx, incomingTestOwner, asset, 100, "")
				if err != nil || discovered == "" || primary != 0 {
					t.Fatal("index discovery failed", discovered, err)
				}
				rows, _, err := c.indexedIncoming(ctx, incomingTestOwner, asset, 100, discovered)
				ok := scenario == "receipt denied" || scenario == "pruned receipt" || scenario == "block denied"
				if primary == 0 || (err == nil) != ok || (len(rows) == 1) != ok || ok && rows[0].At != 100000 {
					t.Fatalf("rows=%+v err=%v", rows, err)
				}
				if scenario == "canceled" && checks != 0 || scenario != "canceled" && checks != 1 || scenario == "wrong chain" && archiveReads != 0 {
					t.Fatal("unexpected archive reads", checks, archiveReads)
				}
			})
		}
	}
}
