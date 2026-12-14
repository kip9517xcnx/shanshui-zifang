package wallet

import (
	"encoding/json"
	"fmt"
	"maps"
	"net/http"
	"reflect"
	"strings"
	"testing"

	"github.com/ethereum/go-ethereum/common"
)

const incomingTestOwner = "0xfedcba9876543210fedcba9876543210abcdef01"

func incomingTestLog(asset Asset) map[string]any {
	owner := common.HexToAddress(incomingTestOwner)
	return map[string]any{
		"address": strings.ToLower(asset.Contract), "transactionHash": "0x" + strings.Repeat("ab", 32),
		"blockNumber": "0x10", "logIndex": "0x3", "data": fmt.Sprintf("0x%064x", 1_000_000),
		"topics": []string{"0x" + transferTopic, fmt.Sprintf("0x%064x", 123), common.BytesToHash(owner.Bytes()).Hex()},
	}
}

func TestIncomingTokenRange(t *testing.T) {
	for _, n := range []Network{networks[6], networks[7]} {
		t.Run(n.ID, func(t *testing.T) {
			asset := n.Assets[1]
			first := incomingTestLog(asset)
			second := maps.Clone(first)
			second["logIndex"] = "0x4"
			var logReads, blockReads int
			c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
				var request struct {
					Method string
					Params []any
				}
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					return nil, err
				}
				switch request.Method {
				case "eth_getLogs":
					logReads++
					want := map[string]any{"fromBlock": "0xf", "toBlock": "0x11", "address": asset.Contract,
						"topics": []any{"0x" + transferTopic, nil, "0x" + strings.Repeat("0", 24) + incomingTestOwner[2:]}}
					if !reflect.DeepEqual(request.Params, []any{want}) {
						t.Fatalf("params = %+v, want [%+v]", request.Params, want)
					}
					return apiReply(map[string]any{"result": []any{first, second}}, 200), nil
				case "eth_getBlockByNumber":
					blockReads++
					if !reflect.DeepEqual(request.Params, []any{"0x10", false}) {
						t.Fatal("unexpected block request", request.Params)
					}
					return apiReply(map[string]any{"result": map[string]string{"number": "0x10", "timestamp": "0x64"}}, 200), nil
				default:
					return nil, fmt.Errorf("unexpected RPC %s", request.Method)
				}
			})}}
			rows, err := c.incomingTokenRange(t.Context(), incomingTestOwner, asset, 15, 17)
			if err != nil || len(rows) != 2 || logReads != 1 || blockReads != 1 {
				t.Fatalf("rows=%+v err=%v log reads=%d block reads=%d", rows, err, logReads, blockReads)
			}
			wantAmount := map[string]string{"bsc": "0.000000000001", "polygon": "1"}[n.ID]
			for i, row := range rows {
				if row.Hash != first["transactionHash"] || row.Event != fmt.Sprint(i+3) || row.Asset != asset.key() ||
					row.Amount != wantAmount || row.At != 100000 || row.Height != 16 || row.State != "confirmed" ||
					row.To != common.HexToAddress(incomingTestOwner).Hex() || row.From != common.HexToAddress("0x7b").Hex() || row.Kind != "" {
					t.Fatalf("unexpected deposit %+v", row)
				}
			}
		})
	}
}

func TestIncomingTokenRangeRequiresCompleteResponse(t *testing.T) {
	asset := bscUSDT
	valid := incomingTestLog(asset)
	for _, tc := range []struct {
		name  string
		logs  any
		block any
		ok    bool
	}{
		{name: "empty list", logs: []any{}, ok: true},
		{name: "null result"},
		{name: "missing block", logs: []any{valid}},
		{name: "wrong block", logs: []any{valid}, block: map[string]string{"number": "0x11", "timestamp": "0x64"}},
		{name: "missing timestamp", logs: []any{valid}, block: map[string]string{"number": "0x10"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := node{networks[6], &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
				var request struct{ Method string }
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					return nil, err
				}
				result := tc.logs
				if request.Method == "eth_getBlockByNumber" {
					result = tc.block
				}
				return apiReply(map[string]any{"result": result}, 200), nil
			})}}
			rows, err := c.incomingTokenRange(t.Context(), incomingTestOwner, asset, 15, 17)
			if (err == nil) != tc.ok || len(rows) != 0 {
				t.Fatalf("rows=%+v, error=%v", rows, err)
			}
		})
	}
}

func TestIncomingTokenRangeRejectsInvalidLogs(t *testing.T) {
	valid := incomingTestLog(bscUSDT)
	topics := valid["topics"].([]string)
	for _, tc := range []struct {
		name, field string
		value       any
	}{
		{"removed", "removed", true}, {"missing height", "blockNumber", nil}, {"outside range", "blockNumber", "0x12"},
		{"missing index", "logIndex", nil}, {"invalid index", "logIndex", "0xZ"}, {"invalid hash", "transactionHash", "0x1234"},
		{"wrong contract", "address", polygonUSDT0.Contract}, {"malformed value", "data", "0x01"},
		{"outgoing only", "topics", []string{topics[0], topics[2], topics[1]}},
		{"approval", "topics", []string{"0x" + approvalTopic, topics[1], topics[2]}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := maps.Clone(valid)
			log[tc.field] = tc.value
			c := node{networks[6], &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
				var request struct{ Method string }
				if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
					return nil, err
				}
				if request.Method != "eth_getLogs" {
					t.Fatalf("accepted invalid log and requested %s", request.Method)
				}
				return apiReply(map[string]any{"result": []any{log}}, 200), nil
			})}}
			if rows, err := c.incomingTokenRange(t.Context(), incomingTestOwner, bscUSDT, 15, 17); err == nil || len(rows) != 0 {
				t.Fatalf("accepted invalid log: %+v", rows)
			}
		})
	}
}
