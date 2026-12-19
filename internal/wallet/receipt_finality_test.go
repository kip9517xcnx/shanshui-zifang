package wallet

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/fbsobreira/gotron-sdk/pkg/address"
)

func TestBatchEVMReceiptFinality(t *testing.T) {
	from, to := common.Address{1}, common.Address{2}
	p := Entry{TaskID: "direct", Network: "bsc", Activity: Activity{
		Hash: common.Hash{3}.Hex(), From: from.Hex(), To: to.Hex(), Asset: bscUSDT.key(), Amount: "0.000000000000000001",
	}}
	for _, tc := range []struct {
		name, status, logHash, logIndex string
		removed                         bool
		want                            string
	}{
		{"success", "0x1", p.Hash, "0x0", false, "confirmed"},
		{"revert", "0x0", "", "", false, "failed"},
		{"failure with transfer", "0x0", p.Hash, "0x0", false, "unverified"},
		{"unknown status", "0x2", p.Hash, "0x0", false, "unverified"},
		{"foreign transfer", "0x1", common.Hash{4}.Hex(), "0x0", false, "unverified"},
		{"removed transfer", "0x1", p.Hash, "0x0", true, "unverified"},
		{"missing index", "0x1", p.Hash, "", false, "unverified"},
		{"missing hash", "0x1", "", "0x0", false, "unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var logs []any
			if tc.logHash != "" || tc.logIndex != "" {
				logs = append(logs, map[string]any{
					"address": bscUSDT.Contract, "transactionHash": tc.logHash, "logIndex": tc.logIndex, "removed": tc.removed,
					"topics": []string{"0x" + transferTopic, common.BytesToHash(from.Bytes()).Hex(), common.BytesToHash(to.Bytes()).Hex()},
					"data":   common.BigToHash(big.NewInt(1)).Hex(),
				})
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var req struct{ Method string }
				if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
					t.Error(err)
					return
				}
				if req.Method == "eth_getBlockByNumber" {
					emit(w, map[string]any{"result": map[string]string{"number": "0x20"}})
					return
				}
				emit(w, map[string]any{"result": map[string]any{
					"transactionHash": p.Hash, "blockNumber": "0x10", "status": tc.status, "logs": logs,
				}})
			}))
			defer srv.Close()
			n := Network{ID: "bsc", ChainID: 56, Assets: []Asset{nativeAsset("BNB", 18), bscUSDT}, rpc: srv.URL}
			got, err := (node{n, srv.Client()}).evmReceipt(t.Context(), p)
			if err != nil || got != tc.want {
				t.Fatalf("got %q, want %q, error %v", got, tc.want, err)
			}
			if tc.removed || tc.logHash != "" && tc.logHash != p.Hash {
				single := p
				single.TaskID = ""
				if state, err := (node{n, srv.Client()}).evmReceipt(t.Context(), single); err != nil || state != "unverified" {
					t.Fatal("accepted a foreign or removed single-payment event", state, err)
				}
			}
		})
	}
}

func TestBatchTronReceiptFinality(t *testing.T) {
	from, to := bytes.Repeat([]byte{0x13}, 20), bytes.Repeat([]byte{0x14}, 20)
	token, err := address.Base58ToAddress(tronUSDT.Contract)
	if err != nil {
		t.Fatal(err)
	}
	transfer := chainLog{Address: hex.EncodeToString(token[1:]), Data: fmt.Sprintf("%064x", 1_000_000),
		Topics: []string{transferTopic, fmt.Sprintf("%064x", from), fmt.Sprintf("%064x", to)}}
	for _, tc := range []struct {
		name, result, status, asset string
		logged                      bool
		want                        string
	}{
		{"native default", "SUCESS", "DEFAULT", "native", false, "confirmed"},
		{"native omitted status", "", "", "native", false, "confirmed"},
		{"native failure", "FAILED", "DEFAULT", "native", false, "failed"},
		{"native with token log", "SUCESS", "DEFAULT", "native", true, "unverified"},
		{"native with VM failure", "FAILED", "REVERT", "native", false, "unverified"},
		{"token success", "", "SUCCESS", tronUSDT.key(), true, "confirmed"},
		{"token revert", "FAILED", "REVERT", tronUSDT.key(), false, "failed"},
		{"unknown result", "", "UNKNOWN", tronUSDT.key(), false, "unverified"},
		{"unknown result with transfer", "", "UNKNOWN", tronUSDT.key(), true, "unverified"},
		{"conflicting results", "FAILED", "SUCCESS", tronUSDT.key(), true, "unverified"},
		{"failure with transfer", "FAILED", "REVERT", tronUSDT.key(), true, "unverified"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			p := Entry{TaskID: "rent", Network: "tron", Activity: Activity{
				Hash: hex.EncodeToString(bytes.Repeat([]byte{0x19}, 32)), Amount: "1", Asset: tc.asset,
				From: address.Address(append([]byte{0x41}, from...)).String(), To: address.Address(append([]byte{0x41}, to...)).String(),
			}}
			var logs []chainLog
			if tc.logged {
				logs = append(logs, transfer)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				emit(w, map[string]any{"id": p.Hash, "blockNumber": 12, "result": tc.result,
					"receipt": map[string]string{"result": tc.status}, "log": logs})
			}))
			defer srv.Close()
			n := networks[2]
			n.rpc = srv.URL
			got, err := (node{n, srv.Client()}).tronReceipt(t.Context(), &p)
			if err != nil || got != tc.want {
				t.Fatalf("got %q, want %q, error %v", got, tc.want, err)
			}
		})
	}
}

func TestUnverifiedRentStaysAttachedUntilResolved(t *testing.T) {
	rent := Entry{Rental: &rentalWait{Required: 65_000}}
	resources := &TronResources{Energy: 65_000}
	updatePayment(&rent, "unverified")
	rent.settleRental(resources, 1)
	if rent.Rental == nil {
		t.Fatal("inconsistent receipt made a second rental possible")
	}
	updatePayment(&rent, "confirmed")
	rent.settleRental(resources, 1)
	if rent.Rental != nil {
		t.Fatal("verified delivery did not resolve the original order")
	}
}

func TestSingleUnverifiedPaymentRecoversWithoutSecondSignature(t *testing.T) {
	rpc := &directBatchRPC{omitStatus: true}
	item := BatchItem{To: common.Address{3}.Hex(), Amount: "8"}
	s, task, batch := rpc.create(t, "0.001", []BatchItem{item})
	quote := Command{Action: "quote", Network: task.Network, Asset: bscUSDT.key(), To: item.To, Amount: item.Amount}
	price := run(t, s, quote).(Quote)
	sent := run(t, s, Command{Action: "send", Network: task.Network, QuoteID: price.ID, PIN: testPIN}).(View)
	check := Command{Action: "retry", Network: task.Network, Hash: sent.Transfer.Hash, PIN: testPIN}
	initial := run(t, s, check).(View)
	if initial.Transfer.State != "unverified" || initial.Payments[0].CanRetry || len(s.vault.data.Payments[0].Raw) == 0 {
		t.Fatal("malformed receipt lost the original transaction or allowed replay")
	}
	rejects(t, s, quote)
	rejects(t, s, batch)
	rpc.mu.Lock()
	rpc.holdFirst = true
	rpc.mu.Unlock()
	if seen := run(t, s, check).(View); seen.Transfer.State != "unverified" {
		t.Fatal("missing receipt changed the uncertain outcome")
	}
	// Older versions dropped the raw bytes. An encrypted journal containing
	// just the hash must still allow the monitor to finish the original.
	if err := s.vault.change(func(d *accountState) { d.Payments[0].Raw = nil }); err != nil {
		t.Fatal(err)
	}
	s.Close()
	run(t, s, Command{Action: "unlock", ID: batch.ID, Password: testPassword})
	waitRoute(t, s.link)
	rejects(t, s, quote)
	rpc.mu.Lock()
	rpc.holdFirst, rpc.omitStatus = false, false
	rpc.mu.Unlock()
	w := s.work(node{s.network, s.client}, 0, task.From)
	if len(w.pending) != 1 || w.pending[0].Hash != check.Hash {
		t.Fatal("old receipt lost on reopen")
	}
	state, err := w.c.receipt(t.Context(), &w.pending[0])
	if err != nil || state != "confirmed" {
		t.Fatal("missing final receipt", state, err)
	}
	if err = s.saveScan(w, scanResult{snap: w.before, changes: map[string]string{check.Hash: state}}); err != nil {
		t.Fatal(err)
	}
	if seen := run(t, s, check).(View); seen.Transfer.State != "confirmed" {
		t.Fatal("recovered receipt not persisted")
	}
	run(t, s, quote)
	rpc.verifyPayments(t, task.From, item)
}
