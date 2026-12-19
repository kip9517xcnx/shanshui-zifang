package wallet

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"

	"github.com/fbsobreira/gotron-sdk/pkg/proto/core"
	"google.golang.org/protobuf/proto"
)

func TestTronFeeReceiptAccounting(t *testing.T) {
	for _, tc := range []struct {
		name, fee string
		native    bool
		r         tronResourceReceipt
		want      string
	}{
		{"exact SUN", "1234567", false, tronResourceReceipt{NetFee: 234567, EnergyFee: 1000000}, "1.234567"},
		{"charged on failure", "10000000", false, tronResourceReceipt{Result: "REVERT", EnergyFee: 10000000}, "10"},
		{"explicit zero", "0", true, tronResourceReceipt{}, "0"},
		{"free rent bandwidth", "", true, tronResourceReceipt{NetUsage: 267}, "0"},
		{"delegated energy", "", false, tronResourceReceipt{NetUsage: 345, EnergyUsage: 65000, EnergyTotal: 65000}, "0"},
		{"shared energy", "", false, tronResourceReceipt{NetUsage: 345, EnergyUsage: 60000, OriginEnergy: 5000, EnergyTotal: 65000}, "0"},
		{"missing", "", true, tronResourceReceipt{}, ""},
		{"missing energy", "", false, tronResourceReceipt{NetUsage: 345}, ""},
		{"inconsistent fee", "10", false, tronResourceReceipt{NetFee: 10, EnergyFee: 1}, ""},
		{"negative", "-1", true, tronResourceReceipt{}, ""},
		{"null", "null", true, tronResourceReceipt{NetUsage: 267}, ""},
		{"fractional SUN", "0.001", true, tronResourceReceipt{}, ""},
		{"overflow", "9223372036854775808", true, tronResourceReceipt{}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := tc.r.networkFee(json.RawMessage(tc.fee), tc.native); got != tc.want {
				t.Fatalf("got %q want %q", got, tc.want)
			}
		})
	}
}

func TestTronBudgetAttemptHistory(t *testing.T) {
	task := BatchTask{ID: "task", Network: "tron", Mode: "rent", From: "sender", FeeUsed: "16.6524", Rows: []BatchRow{{State: "confirmed", RentalHash: "rent2", Hash: "token2", Attempts: 2}}}
	entry := func(hash, state, asset, fee string) Entry {
		return Entry{TaskID: task.ID, Network: task.Network, Activity: Activity{From: task.From, Hash: hash, State: state, Asset: asset, Amount: "2"}, BatchFee: fee}
	}
	payments := []Entry{entry("rent0", "failed", "native", "0.1"), entry("rent1", "confirmed", "native", "0.05"), entry("token1", "failed", tronUSDT.key(), "1.25"), entry("rent2", "confirmed", "native", "0"), entry("token2", "confirmed", tronUSDT.key(), "0.000001")}
	other := entry("foreign", "confirmed", "native", "1")
	other.AccountIndex = 1
	task.tronFeeSummary(append(payments, payments[0], other))
	if task.FeePaid != "1.400001" || task.FeeUsed != task.FeePaid || task.FeeReserved != "0" || task.RentalPaid != "4" || task.FeeReview {
		t.Fatal("failed charges, repeated receipts or prior rents were counted incorrectly", task)
	}
	task.FeeUsed = "16.6524"
	task.tronFeeSummary(payments[2:])
	if !task.FeeReview || task.FeeUsed != "16.6524" {
		t.Fatal("incomplete journal released funds")
	}
	task.Rows[0] = BatchRow{State: "energy", Attempts: 1, RentalHash: "rent2"}
	task.tronFeeSummary(payments[2:4])
	if !task.FeeReview || task.FeeUsed != "16.6524" {
		t.Fatal("a new rental hid a missing older one")
	}
	task.Rows[0] = BatchRow{State: "confirmed", RentalHash: "rent2", Hash: "token2", Attempts: 2}
	payments[2].BatchFee = ""
	task.tronFeeSummary(payments)
	if !task.FeeReview || task.FeeReserved != "16.502399" || task.FeeUsed != "16.6524" {
		t.Fatal("missing fee released funds", task)
	}
}

func TestTronBatchSignedCeiling(t *testing.T) {
	raw := &core.TransactionRaw{Expiration: nowMS() + 60000, FeeLimit: 12000000}
	unsigned, err := proto.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	d := &draft{Quote: Quote{Intent: Intent{Network: "tron", Asset: tronUSDT.key()}, FeeCeiling: "12.345", Tron: &TronEstimate{}}, txExpires: raw.Expiration, unsigned: unsigned}
	task := BatchTask{FeeLimit: "20", FeeUsed: "7.655"}
	if used, err := reserveFees(task, networks[2], d); err != nil || used != "20" {
		t.Fatal("exact fit rejected", used, err)
	}
	task.FeeUsed = "7.655001"
	if _, err := reserveFees(task, networks[2], d); err == nil || !strings.Contains(err.Error(), "20.000001") {
		t.Fatal("one SUN over limit was not explained", err)
	}
	task.FeeUsed = "0"
	d.FeeCeiling = "0.01"
	if _, err := reserveFees(task, networks[2], d); err == nil {
		t.Fatal("understated contract limit accepted")
	}
}

func TestTronBatchMonitorFeeConflict(t *testing.T) {
	s := NewSession(t.TempDir(), nil)
	t.Cleanup(s.Close)
	run(t, s, Command{Action: "import", Name: "回执费用", Words: publicWords, Password: testPassword})
	s.mu.Lock()
	defer s.mu.Unlock()
	p := Entry{Activity: Activity{Hash: "rent", State: "confirmed", Asset: "native", Amount: "2"}, Network: "tron", TaskID: "batch", BatchFee: "0.1"}
	task := BatchTask{ID: p.TaskID, Network: p.Network, Mode: "rent", State: "paused", FeeUsed: "0.267", FeePaid: "0", FeeReserved: "0.267", PendingHash: p.Hash, PendingKind: "rental", PendingRows: []int{0}, Rows: []BatchRow{{State: "renting", RentalHash: p.Hash}}}
	if err := s.vault.change(func(d *accountState) { d.Batches = []BatchTask{task}; d.Payments = []Entry{p} }); err != nil {
		t.Fatal(err)
	}
	p.BatchFee = "0.2"
	if err := s.resolveBatchReceipt(0, s.batchSnapshot(0), p, "confirmed"); err == nil {
		t.Fatal("two different fees were silently accepted")
	}
	retained := s.batchSnapshot(0)
	if retained.PendingHash != p.Hash || retained.FeeUsed != "0.267" || retained.Rows[0].State != "renting" {
		t.Fatal("conflict released the reservation", retained)
	}
	if err := s.resolveBatchReceipt(0, retained, p, "confirmed"); err != nil {
		t.Fatal(err)
	}
	done := s.batchSnapshot(0)
	if done.PendingHash != "" || done.FeeUsed != "0.2" || done.FeeReserved != "0" || done.RentalPaid != "2" || done.Rows[0].State != "energy" {
		t.Fatal("fresh receipt did not settle the original rent", done)
	}
	// Reverse arrival order: a late monitor observation must also block a
	// subsequent signature and invalidate a plan already being estimated.
	w := scanWork{c: node{Network: networks[2]}, key: "tron"}
	scan := scanResult{changes: map[string]string{p.Hash: "confirmed"}, batchFees: map[string]string{p.Hash: "0.25"}}
	if err := s.saveScan(w, scan); err != nil {
		t.Fatal(err)
	}
	conflict := s.batchSnapshot(0)
	if !conflict.FeeReview || conflict.Revision <= done.Revision || conflict.FeeReserved != "0.2" || conflict.Rows[0].State != "energy" {
		t.Fatal("late fee conflict was ignored", conflict)
	}
	p.BatchFee = "0.25"
	if err := s.saveBatchFees(0, conflict, []Entry{p}); err != nil {
		t.Fatal(err)
	}
	settled := s.batchSnapshot(0)
	if settled.FeeReview || settled.FeePaid != "0.25" || settled.RentalPaid != "2" {
		t.Fatal("late conflict changed the paid rental", settled)
	}
}

func TestTronManualBatchFeeReview(t *testing.T) {
	s, q := quickFixture(t, "tron")
	task := BatchTask{ID: "manual", Network: q.Network, Mode: "rent", State: "stopped", From: s.vault.addresses.TRON, FeeUsed: "0.8", FeeLimit: "20"}
	var payments []Entry
	for _, hash := range []string{"one", "two", "three"} {
		payments = append(payments, Entry{Network: q.Network, TaskID: task.ID, Activity: Activity{Hash: hash, From: task.From, Asset: "native", Amount: "2", State: "confirmed"}})
	}
	if err := s.vault.change(func(d *accountState) { d.Batches = []BatchTask{task}; d.Payments = payments }); err != nil {
		t.Fatal(err)
	}
	s.link = quickReady{}
	reads := 0
	s.client = &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		switch r.URL.Path {
		case "/jsonrpc":
			return apiReply(map[string]string{"result": "0x2b6653dc"}, http.StatusOK), nil
		case "/walletsolidity/gettransactioninfobyid":
			var request struct{ Value string }
			if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
				t.Fatal(err)
			}
			reads++
			return apiReply(map[string]any{"id": request.Value, "blockNumber": 42, "fee": 50000}, http.StatusOK), nil
		default:
			t.Fatalf("unexpected operation during fee review: %s", r.URL.Path)
			return nil, nil
		}
	})}
	q.Action, q.TaskID = "batch-check", task.ID
	partial := run(t, s, q).(BatchTask)
	if !partial.FeeReview || partial.FeeReserved != "0.7" || partial.FeePaid != "0.1" || reads != 2 {
		t.Fatal("first pass", partial)
	}
	done := run(t, s, q).(BatchTask)
	again := run(t, s, q).(BatchTask)
	if done.FeeReview || done.FeeUsed != "0.15" || done.RentalPaid != "6" || done.FeeReserved != "0" || done.State != "stopped" || again.Revision != done.Revision || reads != 3 || len(s.runs) != 0 {
		t.Fatal("manual fee review repeated requests or changed task scope", done)
	}
}
