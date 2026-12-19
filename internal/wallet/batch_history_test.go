package wallet

import (
	"testing"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/route"
)

func TestBatchLedgerKeepsIdenticalDistributionRows(t *testing.T) {
	item := BatchItem{To: "0x2222222222222222222222222222222222222222", Amount: "3"}
	e := Entry{TaskID: "example", Network: "bsc", Activity: Activity{Hash: "0xabc", From: "0x1111111111111111111111111111111111111111", To: "0x3333333333333333333333333333333333333333", Amount: "6", Asset: bscUSDT.key(), State: "confirmed"}, Distribution: &Distribution{Kind: distributionTransfer, Rows: []BatchItem{item, item}}}
	a := e.Activity
	a.To, a.Amount, a.Event = item.To, item.Amount, "5"
	b := a
	b.Event = "6"
	for _, history := range [][]Activity{nil, {a}, {b, a}} {
		rows := transactionRows(history, []Entry{e}, 0, "bsc", bscUSDT.key())
		if len(rows) != 2 || rows[0].key() == rows[1].key() {
			t.Fatal("same-address transfers were collapsed or duplicated")
		}
		for _, r := range rows {
			v := r.view(nowMS())
			if v.TaskID != e.TaskID || v.To != item.To || v.Amount != item.Amount || v.PaymentEvent == "" {
				t.Fatal("lost distribution row")
			}
		}
	}
}

func TestBatchQueueAndGrantRevocation(t *testing.T) {
	f := &directBatchRPC{holdFirst: true}
	item := BatchItem{To: "0x2222222222222222222222222222222222222222", Amount: "1"}
	s, one, q := f.create(t, "0.001", []BatchItem{item})
	// Hold the original work before it can contact the local node.
	s.mu.Lock()
	ctx := s.routeContext
	original := s.link
	s.link = blockedBatchLink{original}

	if err := s.authorizeBatch(0, one, node{s.network, s.client}, q); err != nil {
		s.mu.Unlock()
		t.Fatal(err)
	}
	first := s.runs[one.ID]
	s.link = original
	s.mu.Unlock()
	create := Command{Action: "batch-create", ID: q.ID, Number: 1, Network: q.Network, Name: "排队验收", Batch: &BatchInput{Mode: "direct", FeeLimit: "0.001", Rows: []BatchItem{item}}}
	two := run(t, s, create).(BatchTask)
	q.TaskID, q.Revision = two.ID, two.Revision
	if next := run(t, s, q).(BatchTask); next.State != "queued" {
		t.Fatal("second task ran before first")
	}
	s.mu.Lock()
	second := s.runs[two.ID]
	InvalidatePaymentGrants()
	if err := s.authorizeBatch(0, one, node{s.network, s.client}, q); err != errPaymentInvalidated {
		s.mu.Unlock()
		t.Fatal("a batch command queued before the lock was reauthorized", err)
	}
	if s.batchActive(t.Context(), first) || s.batchActive(t.Context(), second) {
		s.mu.Unlock()
		t.Fatal("lock event did not block signing before the service mutex became available")
	}
	s.clearAuthorizations()
	if len(s.runs) != 0 || ctx.Err() != nil || first.key.D.Sign() != 0 || second.key.D.Sign() != 0 {
		s.mu.Unlock()
		t.Fatal("grant revocation did not isolate monitoring and signing")
	}
	s.mu.Unlock()
	select {
	case <-second.done:
	case <-time.After(3 * time.Second):
		t.Fatal("queued worker did not exit")
	}
	q.Action = "batch-list"
	for _, task := range run(t, s, q).([]BatchTask) {
		if task.State != "paused" || task.Expires != 0 {
			t.Fatal("stale task grant")
		}
	}
	f.verifyPayments(t, one.From)
}

type blockedBatchLink struct{ Link }

func (blockedBatchLink) Status() route.Status { return route.Status{State: "idle"} }
