package wallet

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"testing"

	"github.com/fbsobreira/gotron-sdk/pkg/address"
)

func TestBatchResourceBreakdown(t *testing.T) {
	for _, tc := range []struct {
		name        string
		receipt     tronResourceReceipt
		fee, energy string
	}{
		{"delegation covers entire call", tronResourceReceipt{EnergyUsage: 65000, EnergyTotal: 65000, NetFee: 345000}, "0.345", "0"},
		{"partial energy burn", tronResourceReceipt{EnergyUsage: 64000, EnergyTotal: 65000, EnergyFee: 100000}, "0.1", "0.1"},
		{"contract shares energy", tronResourceReceipt{EnergyUsage: 64000, EnergyTotal: 65000, OriginEnergy: 1000}, "0", "0"},
		{"missing breakdown", tronResourceReceipt{}, "0.345", ""},
		{"missing paid energy", tronResourceReceipt{EnergyUsage: 1, EnergyTotal: 65000}, "0", ""},
		{"missing bandwidth fee", tronResourceReceipt{EnergyUsage: 65000, EnergyTotal: 65000}, "0.345", ""},
		{"incorrect total", tronResourceReceipt{EnergyTotal: 65000, EnergyFee: 6500000}, "0", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := tc.receipt.paymentResources(tc.fee)
			if tc.energy == "" {
				if got != nil {
					t.Fatal("incomplete fees shown as a known amount")
				}
				return
			}
			if got == nil || got.EnergyFee != tc.energy || got.EnergyUsed != tc.receipt.EnergyUsage || got.EnergyTotal != tc.receipt.EnergyTotal {
				t.Fatal("wrong receipt split", got)
			}
		})
	}
}

func TestBatchResourcesFromOldTask(t *testing.T) {
	s, q := quickFixture(t, "tron")
	s.link = quickReady{}
	from := s.vault.addresses.TRON
	to := tierTestAddress(8)
	task := BatchTask{ID: "closed", From: from, Network: "tron", Mode: "rent", State: "completed", FeeLimit: "20", FeeUsed: "0.612", FeePaid: "0.612", RentalPaid: "2", FeeReserved: "0", Rows: []BatchRow{
		{BatchItem: BatchItem{To: to, Amount: "1"}, Hash: "payment", RentalHash: "order", State: "confirmed", Attempts: 1},
	}}
	q.TaskID = task.ID
	p := Entry{TaskID: task.ID, Network: task.Network, Activity: Activity{From: from, To: to, Hash: "payment", State: "confirmed", Amount: "1", Asset: tronUSDT.key()}, BatchFee: "0.345"}
	rent := Entry{TaskID: task.ID, Network: task.Network, Activity: Activity{From: from, To: tierTestAddress(6), Hash: "order", State: "confirmed", Amount: "2", Asset: "native"}, BatchFee: "0.267"}
	if err := s.vault.change(func(d *accountState) { d.Batches = []BatchTask{task}; d.Payments = []Entry{rent, p} }); err != nil {
		t.Fatal(err)
	}
	n := 0
	raw := func(addr string) []byte {
		b, err := address.Base58ToAddress(addr)
		if err != nil {
			t.Fatal(err)
		}
		return b[1:]
	}
	event := chainLog{Address: hex.EncodeToString(raw(tronUSDT.Contract)), Topics: []string{transferTopic, fmt.Sprintf("%064x", raw(from)), fmt.Sprintf("%064x", raw(to))}, Data: fmt.Sprintf("%064x", 1000000)}
	s.client = &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Path == "/jsonrpc" {
			return apiReply(map[string]string{"result": "0x2b6653dc"}, 200), nil
		}
		var req struct{ Value string }
		if r.URL.Path != "/walletsolidity/gettransactioninfobyid" || json.NewDecoder(r.Body).Decode(&req) != nil || req.Value != p.Hash {
			t.Fatal("unexpected RPC or foreign hash")
		}
		n++
		return apiReply(map[string]any{"id": p.Hash, "blockNumber": 42, "fee": 345000, "log": []chainLog{event}, "receipt": map[string]any{"result": "SUCCESS", "net_fee": 345000, "energy_usage": 65000, "energy_usage_total": 65000}}, 200), nil
	})}
	q.Action = "batch-list"
	before := run(t, s, q).([]BatchTask)[0].Rows[0]
	if before.RentalFee != "0.267" || before.TransferFee != "0.345" || before.Resources != nil {
		t.Fatal("old fees incorrectly projected", before)
	}
	q.Action, q.Offset, q.Hash = "batch-resources", 1, "other"
	rejects(t, s, q)
	q.Offset = 0
	got := run(t, s, q).(BatchTask)
	run(t, s, q)
	row := got.Rows[0]
	if n != 1 || row.Resources == nil || row.Resources.EnergyUsed != 65000 || row.Resources.BandwidthFee != "0.345" || row.Resources.EnergyFee != "0" || got.FeePaid != task.FeePaid || got.RentalPaid != task.RentalPaid || got.State != "completed" || len(s.runs) != 0 {
		t.Fatal("read-only receipt review disturbed a settled payment", got)
	}
	s.Close()
	run(t, s, Command{Action: "unlock", ID: q.ID, Password: testPassword})
	q.Action = "batch-list"
	after := run(t, s, q).([]BatchTask)[0].Rows[0]
	if after.Resources == nil || *after.Resources != *row.Resources {
		t.Fatal("split not recovered on reopen")
	}
}
