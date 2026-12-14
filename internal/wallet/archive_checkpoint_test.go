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

func TestResumeEVMCheckpointUsesProvenArchive(t *testing.T) {
	hash := func(i int64) string { return fmt.Sprintf("0x%064x", i) }
	for _, n := range []Network{networks[6], networks[7]} {
		for _, tc := range []struct {
			mode                string
			error, intermediate bool
			archiveCalls        []string
		}{
			{"pruned", false, false, []string{"eth_chainId", "0x28"}},
			{"denied", false, true, []string{"eth_chainId", "0x28", "0x29"}},
			{"pruned message", false, false, []string{"eth_chainId", "0x28"}},
			{"primary fork", true, false, nil}, {"malformed", true, false, nil}, {"throttled", true, false, nil},
			{"wrong chain", true, true, []string{"eth_chainId"}},
			{"archive fork", true, true, []string{"eth_chainId", "0x28"}},
			{"no saved hash", true, true, nil}, {"cancel", true, false, nil},
		} {
			t.Run(n.ID+"/"+tc.mode, func(t *testing.T) {
				ctx, cancel := context.WithCancel(withCursorVerification(t.Context()))
				defer cancel()
				saved := &BlockCheckpoint{Height: 40, Hash: hash(40)}
				if tc.mode == "no saved hash" {
					saved = nil
				}
				var calls []string
				n.rpc = "https://primary.wallet.invalid"
				n.api = apiEndpoints{provider: tatumProvider, key: "fixture", jsonRPC: n.rpc + "/keyed-rpc"}
				c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
					var q struct {
						Method string
						Params []json.RawMessage
					}
					if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
						return nil, err
					}
					if r.URL.Host == "primary.wallet.invalid" {
						if r.Header.Get("x-api-key") != "fixture" || r.URL.Path != "/keyed-rpc" || q.Method != "eth_getBlockByNumber" {
							t.Fatal("wrong primary query")
						}
						switch tc.mode {
						case "primary fork":
							return apiReply(map[string]any{"result": map[string]string{"number": "0x28", "hash": hash(999)}}, 200), nil
						case "denied":
							return apiReply(nil, 403), nil
						case "throttled":
							return apiReply(nil, 429), nil
						case "malformed":
							return apiReply(map[string]any{"result": map[string]string{"number": "0x28", "hash": "oops"}}, 200), nil
						case "pruned message":
							return apiReply(map[string]any{"error": map[string]any{"code": -32602, "message": "Archive requests require a personal token"}}, 200), nil
						case "cancel":
							cancel()
						}
						return apiReply(map[string]any{"result": nil}, 200), nil
					}
					host := map[string]string{"bsc": "bsc-dataseed.bnbchain.org", "polygon": "polygon.drpc.org"}[n.ID]
					if r.URL.Host != host || r.URL.Path != "" || r.Header.Get("x-api-key") != "" {
						t.Fatal("wrong archive host or leaked credentials", r.URL)
					}
					if q.Method == "eth_chainId" {
						calls = append(calls, q.Method)
						id := n.ChainID
						if tc.mode == "wrong chain" {
							id++
						}
						return apiReply(map[string]string{"result": fmt.Sprintf("0x%x", id)}, 200), nil
					}
					var tag string
					if err := json.Unmarshal(q.Params[0], &tag); err != nil {
						return nil, err
					}
					calls = append(calls, tag)
					h, _ := hexutil.DecodeUint64(tag)
					blockHash := hash(int64(h))
					if tc.mode == "archive fork" {
						blockHash = hash(0)
					}
					return apiReply(map[string]any{"result": map[string]string{"number": tag, "hash": blockHash}}, 200), nil
				})}}
				var err error
				if tc.intermediate {
					var next *BlockCheckpoint
					next, err = c.monitorCheckpoint(ctx, saved, 41, &BlockCheckpoint{Height: 100, Hash: hash(100)})
					if err == nil && (next == nil || next.Height != 41 || next.Hash != hash(41)) {
						t.Fatal("unverified intermediate checkpoint", next)
					}
				} else {
					err = c.verifyMonitorCursor(ctx, saved)
				}
				if (err != nil) != tc.error || !slices.Equal(calls, tc.archiveCalls) {
					t.Fatalf("err=%v, archive calls=%v", err, calls)
				}
			})
		}
	}
}
