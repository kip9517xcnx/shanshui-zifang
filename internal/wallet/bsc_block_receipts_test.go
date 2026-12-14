package wallet

import (
	"encoding/json"
	"net/http"
	"reflect"
	"strings"
	"testing"
)

func TestBSCBlockReceiptsOnBusyIndex(t *testing.T) {
	n := networks[6]
	blockHash := "0x" + strings.Repeat("11", 32)
	hashes := []string{"0x" + strings.Repeat("ab", 32), "0x" + strings.Repeat("cd", 32)}
	for _, scenario := range []string{"stream", "head", "missing receipt", "wrong block", "duplicate log", "missing topic", "wrong chain", "lagging", "long range"} {
		t.Run(scenario, func(t *testing.T) {
			fault := scenario
			var batches int
			var checkedChain, checkedTip bool
			c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
				switch r.URL.String() {
				case n.indexer + "/finalized-head":
					if fault == "head" {
						return apiReply(nil, 529), nil
					}
					return apiReply(map[string]int{"number": 32}, 200), nil
				case n.indexer + "/stream":
					return apiReply(nil, 529), nil
				}
				var q struct {
					Method string
					Params []any
				}
				if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
					return nil, err
				}
				if r.URL.String() == n.rpc && q.Method == "eth_getLogs" {
					return apiReply(map[string]any{"result": []any{}}, 200), nil
				}
				if r.URL.String() != "https://bsc-dataseed.bnbchain.org" || fault == "long range" || r.Header.Get("x-api-key") != "" {
					t.Fatal("unexpected archive request", r.URL, q.Method)
				}
				var result any
				switch q.Method {
				case "eth_chainId":
					checkedChain = true
					result = "0x38"
					if fault == "wrong chain" {
						result = "0x1"
					}
				case "eth_getBlockByNumber":
					if reflect.DeepEqual(q.Params, []any{"finalized", false}) {
						checkedTip = true
						height := "0x20"
						if fault == "lagging" {
							height = "0xf"
						}
						result = map[string]string{"number": height, "hash": "0x" + strings.Repeat("22", 32)}
					} else if reflect.DeepEqual(q.Params, []any{"0x10", false}) {
						result = map[string]any{"number": "0x10", "hash": blockHash, "timestamp": "0x3c", "transactions": hashes}
					} else {
						t.Fatal("unexpected block query", q.Params)
					}
				case "eth_getBlockReceipts":
					if !reflect.DeepEqual(q.Params, []any{blockHash}) {
						t.Fatal("receipts not pinned to block hash", q.Params)
					}
					batches++
					var receipts []map[string]any
					for i, index := range []string{"0x0", "0x1"} {
						log := incomingTestLog(bscUSDT)
						log["transactionHash"], log["transactionIndex"], log["blockHash"], log["logIndex"] = hashes[i], index, blockHash, index
						if i == 1 {
							log["topics"].([]string)[2] = "0x" + strings.Repeat("0", 64)
							if fault == "duplicate log" {
								log["logIndex"] = "0x0"
							}
							if fault == "missing topic" {
								log["topics"] = log["topics"].([]string)[:2]
							}
						}
						receipts = append(receipts, map[string]any{"transactionHash": hashes[i], "transactionIndex": index,
							"blockNumber": "0x10", "blockHash": blockHash, "status": "0x1", "logs": []any{log}})
					}
					switch fault {
					case "missing receipt":
						receipts = receipts[:1]
					case "wrong block":
						receipts[1]["blockHash"] = "0x" + strings.Repeat("ff", 32)
					}
					result = receipts
				default:
					t.Fatal("unexpected archive method", q.Method)
				}
				return apiReply(map[string]any{"result": result}, 200), nil
			})}}
			if scenario == "long range" {
				if _, err := c.historicalIncomingRange(t.Context(), incomingTestOwner, bscUSDT, 1, 16); err == nil {
					t.Fatal("accepted unverified range")
				}
				return
			}
			if scenario == "stream" || scenario == "head" {
				rows, err := c.historicalIncomingRange(t.Context(), incomingTestOwner, bscUSDT, 16, 16)
				if err != nil || batches != 1 || len(rows) != 1 || rows[0].Hash != hashes[0] || rows[0].Event != "0" || rows[0].Height != 16 || rows[0].At != 60000 {
					t.Fatal("single-block archive fallback", rows, batches, err)
				}
				return
			}
			snap := Snapshot{IncomingStart: 1, BSCReviewFrom: 16, BSCReviewEnd: 16}
			if err := c.backfillIncoming(t.Context(), incomingTestOwner, &snap); err == nil || snap.BSCReviewFrom != 16 || snap.BSCReviewEnd != 16 || len(snap.History) != 0 {
				t.Fatal("incomplete block changed the review", snap, err)
			}
			if !checkedChain || scenario == "lagging" && !checkedTip || (scenario == "missing receipt" || scenario == "wrong block") && batches != 1 {
				t.Fatal("did not exercise the failing archive response")
			}
			fault = "head"
			snap = reopenIncomingSnapshot(t, snap)
			if err := c.backfillIncoming(t.Context(), incomingTestOwner, &snap); err != nil || c.incomingPending(snap) || len(snap.History) != 1 || snap.History[0].Hash != hashes[0] {
				t.Fatal("review failed to retry the original block", snap, err)
			}
		})
	}
}
