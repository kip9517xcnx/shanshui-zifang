package wallet

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"testing"
)

func TestBackfillHistoryKeepsForwardCursorAndLoadedRows(t *testing.T) {
	const owner = "0x9858EfFD232B4033E47d90003D41EC34EcaEda94"
	const contract = "0x1111111111111111111111111111111111111111"
	n := networks[0]
	n.Assets = []Asset{nativeAsset("ETH", 18), {Symbol: "USDT", Contract: contract, Decimals: 6}}
	n.indexer, n.rpc = "https://history.wallet.invalid", "https://rpc.wallet.invalid"
	var gotStart, gotEnd int64
	c := node{Network: n, http: &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		if r.Method == http.MethodGet {
			if r.URL.Path != "/api/v2/addresses/"+url.PathEscape(owner)+"/transactions" {
				return nil, fmt.Errorf("unexpected GET %s", r.URL)
			}
			return apiReply(map[string]any{"items": []any{}}, http.StatusOK), nil
		}
		var request struct {
			Method string
			Params []map[string]json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			return nil, err
		}
		if request.Method != "eth_getLogs" {
			return nil, fmt.Errorf("unexpected RPC %s", request.Method)
		}
		var startText, endText string
		_ = json.Unmarshal(request.Params[0]["fromBlock"], &startText)
		_ = json.Unmarshal(request.Params[0]["toBlock"], &endText)
		gotStart, _ = strconv.ParseInt(startText[2:], 16, 64)
		gotEnd, _ = strconv.ParseInt(endText[2:], 16, 64)
		return apiReply(map[string]any{"result": []any{}}, http.StatusOK), nil
	})}}
	old := Activity{Hash: "old", Asset: "native", Amount: "1", At: 1, Height: 10}
	snap := Snapshot{History: []Activity{old}, Through: 2000, HistoryStart: 1000, Quiet: map[string]int64{"native": 1500, contract: 1500}}
	added, err := c.backfillHistory(t.Context(), owner, &snap)
	if err != nil || added != 0 {
		t.Fatalf("backfill: added=%d err=%v", added, err)
	}
	if gotStart != 1 || gotEnd != 999 || snap.Through != 2000 || snap.HistoryStart != gotStart || !snap.HistoryComplete || !snap.KeepHistory || len(snap.History) != 1 || snap.History[0] != old {
		t.Fatalf("wrong reverse scan state range=%d..%d snapshot=%+v", gotStart, gotEnd, snap)
	}
}

func TestBackfillHistoryFailureLeavesSnapshotUntouched(t *testing.T) {
	const owner = "0x9858EfFD232B4033E47d90003D41EC34EcaEda94"
	const contract = "0x1111111111111111111111111111111111111111"
	n := networks[0]
	n.Assets = []Asset{nativeAsset("ETH", 18), {Symbol: "USDT", Contract: contract, Decimals: 6}}
	n.indexer, n.rpc = "https://history.wallet.invalid", "https://rpc.wallet.invalid"
	c := node{Network: n, http: &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		return apiReply(map[string]any{"items": []any{}}, http.StatusOK), nil
	})}}
	snap := Snapshot{History: []Activity{{Hash: "saved", Asset: "native", Height: 10}}, Through: 2000, HistoryStart: 1000, Quiet: map[string]int64{"native": 1500, contract: 1500}}
	before, _ := json.Marshal(snap)
	_, err := c.backfillHistory(t.Context(), owner, &snap)
	if err == nil {
		t.Fatal("missing log RPC was treated as successful empty history")
	}
	after, _ := json.Marshal(snap)
	if string(after) != string(before) {
		t.Fatalf("failed backfill modified snapshot: before=%s after=%s", before, after)
	}
}

func TestMergeHistoryPreservesEverySameBlockEvent(t *testing.T) {
	previous := make([]Activity, 500)
	for i := range previous {
		previous[i] = Activity{Hash: "existing", Asset: "token", Amount: "1", Height: 7, Event: fmt.Sprint(i)}
	}
	rows := make([]Activity, 501)
	for i := range rows {
		rows[i] = Activity{Hash: "same-block", Asset: "token", Amount: "1", Height: 7, Event: fmt.Sprint(i)}
	}
	merged, additions := mergeHistory(previous, rows)
	if len(merged) != 1001 || len(additions) != 501 {
		t.Fatalf("same-block records lost: merged=%d additions=%d", len(merged), len(additions))
	}
}

func TestTronBackfillReadsSevenDaysTowardConfirmedFloor(t *testing.T) {
	const owner = "T9yD14Nj9j7xAB4dbGeiX9h8unkKHxuWwb"
	const floor int64 = 1529884800000
	n := Network{ID: "tron", Tron: true, Assets: []Asset{nativeAsset("TRX", 6)}, rpc: "https://rpc.wallet.invalid", indexer: "https://history.wallet.invalid"}
	var minTimestamp, maxTimestamp string
	c := node{Network: n, http: &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/walletsolidity/getblockbynum" {
			return apiReply(map[string]any{"block_header": map[string]any{"raw_data": map[string]int64{"number": 0, "timestamp": floor}}}, http.StatusOK), nil
		}
		minTimestamp = r.URL.Query().Get("min_timestamp")
		maxTimestamp = r.URL.Query().Get("max_timestamp")
		return apiReply(map[string]any{"success": true, "data": []any{}}, http.StatusOK), nil
	})}}
	month := int64(30 * 24 * 60 * 60 * 1000)
	week := int64(7 * 24 * 60 * 60 * 1000)
	end := floor + month
	snap := Snapshot{Through: end + 1000, HistoryStart: end, Quiet: map[string]int64{"native": end}}
	added, err := c.backfillHistory(t.Context(), owner, &snap)
	if err != nil || added != 0 {
		t.Fatalf("backfill: added=%d err=%v", added, err)
	}
	wantStart, wantEnd := end-week, end-1
	if minTimestamp != fmt.Sprint(wantStart) || maxTimestamp != fmt.Sprint(wantEnd) {
		t.Fatalf("TRON range %s..%s, want %d..%d", minTimestamp, maxTimestamp, wantStart, wantEnd)
	}
	if snap.HistoryStart != wantStart || snap.HistoryComplete || snap.HistoryFloor != floor || snap.Through != end+1000 || !snap.KeepHistory {
		t.Fatalf("TRON historical coverage not persisted correctly: %+v", snap)
	}
}

func TestTronBackfillWithoutFloorRemainsAvailable(t *testing.T) {
	const owner = "T9yD14Nj9j7xAB4dbGeiX9h8unkKHxuWwb"
	n := Network{ID: "tron", Tron: true, Assets: []Asset{nativeAsset("TRX", 6)}, rpc: "https://rpc.wallet.invalid", indexer: "https://history.wallet.invalid"}
	var floorProbes int
	c := node{Network: n, http: &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/walletsolidity/getblockbynum" {
			floorProbes++
			return apiReply(map[string]any{"Error": "unsupported"}, http.StatusOK), nil
		}
		return apiReply(map[string]any{"success": true, "data": []any{}}, http.StatusOK), nil
	})}}
	day := int64(24 * 60 * 60 * 1000)
	end := int64(1_700_000_000_000)
	snap := Snapshot{Through: end + day, HistoryStart: end, Quiet: map[string]int64{"native": end}}
	if _, err := c.backfillHistory(t.Context(), owner, &snap); err != nil {
		t.Fatal("history should load even without a genesis timestamp", err)
	}
	if floorProbes != 1 || snap.HistoryFloor != -1 || snap.HistoryComplete || snap.HistoryStart != end-7*day {
		t.Fatalf("unknown floor incorrectly marked complete: probes=%d snapshot=%+v", floorProbes, snap)
	}
	if _, err := c.backfillHistory(t.Context(), owner, &snap); err != nil {
		t.Fatal("history should keep moving backward", err)
	}
	if floorProbes != 1 || snap.HistoryStart != end-14*day || snap.HistoryComplete {
		t.Fatalf("unknown floor did not continue by seven-day pages: probes=%d snapshot=%+v", floorProbes, snap)
	}
	snap.HistoryStarts["native"] = 1
	if _, err := c.backfillHistory(t.Context(), owner, &snap); err != nil {
		t.Fatal("history should stop at the earliest representable timestamp", err)
	}
	if !snap.HistoryComplete || snap.HistoryStart != 1 {
		t.Fatalf("unknown floor did not stop at the available lower bound: %+v", snap)
	}
}
