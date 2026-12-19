package wallet

import (
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/crypto"
)

// Deliver stale receipt responses after the monitor has written its result
// without depending on goroutine timing or on the availability of a node.
func TestBatchReceiptUsesJournalFinality(t *testing.T) {
	s := NewSession(t.TempDir(), nil)
	t.Cleanup(s.Close)
	run(t, s, Command{Action: "import", Name: "回执回归", Words: publicWords, Password: testPassword})
	for _, tc := range []struct{ journal, late string }{
		{"confirmed", "expired"}, {"confirmed", "failed"}, {"confirmed", "unknown"},
		{"confirmed", "unverified"}, {"confirmed", "included"}, {"confirmed", "replaced"},
		{"failed", "confirmed"}, {"failed", "pending"},
		{"unknown", "expired"}, {"unknown", "replaced"}, {"unknown", "unverified"},
	} {
		t.Run(tc.journal+"-then-"+tc.late, func(t *testing.T) {
			s.mu.Lock()
			defer s.mu.Unlock()
			pending := Entry{Network: "tron", TaskID: "batch", Activity: Activity{Hash: "payment", State: "unknown"}, Raw: []byte{1}}
			task := BatchTask{
				ID: pending.TaskID, Network: pending.Network, State: "paused",
				PendingHash: pending.Hash, PendingKind: "payment", PendingRows: []int{0},
				Rows: []BatchRow{{State: "sending", Hash: pending.Hash}},
			}
			if err := s.vault.change(func(d *accountState) {
				d.Batches = []BatchTask{task}
				d.Payments = []Entry{pending}
				updatePayment(&d.Payments[0], tc.journal)
			}); err != nil {
				t.Fatal(err)
			}
			err := s.resolveBatchReceipt(0, s.batchSnapshot(0), pending, tc.late)
			got := s.batchSnapshot(0)
			if s.vault.data.Payments[0].State != tc.journal {
				t.Fatal("late response overwrote payment state")
			}
			if tc.journal == "unknown" {
				if got.PendingHash != pending.Hash || got.Rows[0].State == "failed" || got.Rows[0].State == "confirmed" || len(s.vault.data.Payments[0].Raw) == 0 {
					t.Fatal("ambiguous payment became eligible for a new signature or lost its original transaction")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if got.PendingHash != "" || got.Rows[0].State != tc.journal || len(s.vault.data.Payments[0].Raw) != 0 {
				t.Fatal("task did not adopt the durable outcome")
			}
			if tc.journal == "confirmed" && got.State != "completed" {
				t.Fatal("confirmed payment left unfinished")
			}
		})
	}
}

func TestBatchReopenDropsOrphanedAuthorization(t *testing.T) {
	s := NewSession(t.TempDir(), nil)
	t.Cleanup(s.Close)
	view := run(t, s, Command{Action: "import", Name: "重开任务", Words: publicWords, Password: testPassword}).(View)
	run(t, s, Command{Action: "network", Network: "bsc"})
	if err := s.vault.change(func(d *accountState) {
		for _, state := range []string{"paused", "partial", "stopped", "completed", "running", "queued"} {
			d.Batches = append(d.Batches, BatchTask{
				ID: state, State: state, Network: "bsc", Mode: "contract",
				Expires:     time.Now().Add(30 * time.Minute).UnixMilli(),
				PendingHash: "revoke-" + state, PendingKind: distributionRevoke,
			})
		}
	}); err != nil {
		t.Fatal(err)
	}
	s.Close()
	run(t, s, Command{Action: "unlock", ID: view.Open.ID, Password: testPassword})
	tasks := run(t, s, Command{Action: "batch-list", ID: view.Open.ID, Number: 1, Network: "bsc"}).([]BatchTask)
	if len(tasks) != 6 {
		t.Fatalf("restored %d tasks", len(tasks))
	}
	for _, task := range tasks {
		if task.Expires != 0 || task.State == "running" || task.State == "queued" || task.PendingHash != "revoke-"+task.ID {
			t.Fatalf("reopened %s task retained a grant or lost the pending revocation", task.ID)
		}
	}
}

func TestManualRentalFinishRevokesPairedPayment(t *testing.T) {
	s := NewSession(t.TempDir(), nil)
	t.Cleanup(s.Close)
	view := run(t, s, Command{Action: "import", Name: "结束租赁", Words: publicWords, Password: testPassword}).(View)
	run(t, s, Command{Action: "network", Network: "tron"})
	if err := s.vault.change(func(d *accountState) {
		d.Payments = []Entry{{Network: "tron", Activity: Activity{Hash: "rent", Asset: "native", State: "confirmed"}, Rental: &rentalWait{Required: 65000}}}
	}); err != nil {
		t.Fatal(err)
	}
	key, err := crypto.GenerateKey()
	if err != nil {
		t.Fatal(err)
	}
	transfer := &draft{
		Quote: Quote{
			Intent:     Intent{Network: "tron", Asset: tronUSDT.key(), From: s.vault.addresses.TRON, Amount: "1"},
			FeeCeiling: "10",
			Tron:       &TronEstimate{Energy: 65000, Resources: TronResources{Energy: 65000}},
		},
		rentalHash: "rent",
	}
	s.paired = &pairedPayment{
		epoch: paymentEpoch.Load(), intent: transfer.Intent, hash: "rent", limit: "10",
		expires: time.Now().Add(time.Minute).UnixMilli(), key: key, timer: time.NewTimer(time.Minute),
	}
	if s.pairMatches(transfer) {
		t.Fatal("grant accepted before resource delivery")
	}
	result := run(t, s, Command{Action: "finish-rental", ID: view.Open.ID, Number: 1, Network: "tron", Hash: "rent"}).(View)
	if result.WaitingRental != nil || s.paired != nil || key.D.Sign() != 0 || s.pairMatches(transfer) {
		t.Fatal("ending the wait left the original payment authorized")
	}
}
