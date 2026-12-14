package wallet

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"
)

func TestOfflineTransactionPagesFilterMergeAndLocate(t *testing.T) {
	s := NewSession(t.TempDir(), nil)
	defer s.Close()
	v := run(t, s, Command{Action: "import", Name: "交易分页", Words: publicWords, Password: testPassword}).(View)
	asset := ethUSDT.key()
	transfer := Activity{Asset: ethUSDT.Contract, Hash: "0xabcd", From: "0xab", To: "0xcd", Amount: "4", State: "confirmed", Height: 7, At: 12, Event: "2"}
	sibling, approval := transfer, transfer
	sibling.Event = "3"
	approval.Kind, approval.Event = "approval", "0"
	future := Activity{Asset: asset, Hash: "0x1234", At: 20}
	old := Activity{Asset: asset, Hash: "0x0123", At: 1}
	local := transfer
	local.Asset, local.Event, local.State, local.At = asset, "", "pending", 32
	local.Hash, local.From, local.To = "0xABCD", "0xAB", "0xCD"
	queued := Entry{Network: v.Network, Activity: Activity{Hash: "0x5678", Asset: asset, State: "pending", At: 15}, Raw: []byte{1}}
	otherAccount, otherNetwork := queued, queued
	otherAccount.Hash, otherAccount.AccountIndex = "elsewhere", 1
	otherNetwork.Hash, otherNetwork.Network = "other", "tron"
	if err := s.vault.change(func(d *accountState) {
		rows := []Activity{old, future, approval, transfer, sibling}
		for i := range 130 {
			rows = append(rows, Activity{Hash: fmt.Sprintf("native-%03d", i), Asset: "native", At: int64(50 + i)})
		}
		d.Cache[d.cacheKey(v.Network)] = Snapshot{History: rows}
		d.Payments = []Entry{{Network: v.Network, Activity: local, Raw: []byte{2}}, queued, otherAccount, otherNetwork}
	}); err != nil {
		t.Fatal(err)
	}
	before := slices.Clone(s.vault.data.Cache[v.Network].History)
	defer func() {
		if !slices.Equal(s.vault.data.Cache[v.Network].History, before) {
			t.Error("reading a legacy unordered ledger changed its stored order")
		}
	}()
	cmd := Command{Action: "transaction-page", ID: v.Open.ID, Number: v.Number, Network: v.Network, Asset: asset, Limit: 2}
	page := func(q Command) TransactionPage {
		t.Helper()
		p := run(t, s, q).(TransactionPage)
		if p.Open.ID != v.Open.ID || p.Number != v.Number || p.Network != q.Network || p.Asset != activityAssetKey(q.Asset) {
			t.Fatal("wrong page scope", p)
		}
		return p
	}
	first := page(cmd)
	if first.Total != 6 || first.Offset != 0 || len(first.History) != 2 || first.History[0].Hash != future.Hash || first.History[1].Hash != queued.Hash || !first.History[1].Local || !first.History[1].CanRetry {
		t.Fatal("incorrect filtered first page", first)
	}
	// This is the same embedded command envelope decoded by the Wails stream.
	var req struct {
		Seq int
		Command
	}
	focus := activityID(transfer)
	wire, err := json.Marshal(map[string]any{"Seq": 7, "Action": cmd.Action, "ID": cmd.ID, "Number": cmd.Number, "Network": cmd.Network,
		"Asset": cmd.Asset, "Limit": 2, "Offset": 0, "FocusKey": focus})
	if err != nil || json.Unmarshal(wire, &req) != nil || req.Seq != 7 {
		t.Fatal("wallet stream command decode", err)
	}
	middle := page(req.Command)
	localKey := "payment/0xabcd/" + asset
	if middle.Offset != 2 || middle.Total != 6 || middle.FocusKey != localKey || len(middle.History) != 2 || middle.History[0].Kind != "approval" {
		t.Fatal("wrong page for a merged chain event", middle)
	}
	matched := middle.History[1]
	if matched.Event != "2" || !matched.Local || matched.CanRetry || matched.State != "confirmed" || matched.At != 12 || matched.Height != 7 || matched.Asset != asset {
		t.Fatal("matched payment must keep the confirmed event details", matched)
	}
	cmd.FocusKey = localKey
	if other := page(cmd); other.FocusKey != localKey || !slices.Equal(other.History, middle.History) {
		t.Fatal("payment and chain identifiers must open the same row", other)
	}
	cmd.Offset, cmd.FocusKey = 900, "absent"
	last := page(cmd)
	if last.Offset != 4 || last.FocusKey != "" || len(last.History) != 2 || last.History[0].Local || last.History[0].Event != "3" || last.History[1].Hash != old.Hash {
		t.Fatal("wrong page after clamping an old offset", last)
	}
	cmd.Offset, cmd.Asset, cmd.Limit, cmd.FocusKey = 0, "", 200, ""
	if all := page(cmd); all.Total != 136 || len(all.History) != walletHistoryPageSize {
		t.Fatal("unfiltered page size and total", all.Total, len(all.History))
	}
	cmd.Asset = "absent"
	empty := page(cmd)
	raw, err := json.Marshal(empty)
	if err != nil || empty.Total != 0 || empty.Offset != 0 || !strings.Contains(string(raw), `"History":[]`) {
		t.Fatal("empty page must contain a list", string(raw), err)
	}
	for _, change := range []func(*Command){func(q *Command) { q.ID += "old" }, func(q *Command) { q.Network = "bsc" }, func(q *Command) { q.Number++ }} {
		stale := cmd
		change(&stale)
		if _, err := s.Execute(t.Context(), stale); err == nil {
			t.Fatal("stale scope received a transaction page", stale)
		}
	}
}

func TestTransactionSearchScopesMergedLedgerBeforePaging(t *testing.T) {
	s := NewSession(t.TempDir(), nil)
	defer s.Close()
	v := run(t, s, Command{Action: "import", Name: "搜索交易", Words: publicWords, Password: testPassword}).(View)
	owner := strings.ToUpper(v.Addresses.EVM)
	asset := ethUSDT.key()
	peer := "0xAbCD7890"
	makeRow := func(hash, from, to string, at int64) Activity {
		return Activity{Hash: hash, Asset: asset, Amount: "1", State: "confirmed", From: from, To: to, At: at, Event: "3"}
	}
	out := makeRow("0xAA0123", owner, peer, 50)
	approval := makeRow("0xAA0123", owner, peer, 49)
	approval.Kind, approval.Event = "approval", "2"
	self := makeRow("0xAA0456", owner, owner, 40)
	in := makeRow("0xbb0123", peer, owner, 10)
	second := makeRow("0xAA0123", peer, owner, 51)
	second.Event = "4"
	native := makeRow("0xabc", peer, owner, 13)
	native.Asset, native.Event = "native", ""
	local := out
	local.Event, local.State = "", "pending"
	pending := makeRow("0xFE1234", owner, peer, 30)
	pending.State, pending.Event = "pending", ""
	if err := s.vault.change(func(d *accountState) {
		d.Cache[v.Network] = Snapshot{History: []Activity{out, in, second, approval, self, native}}
		d.Payments = []Entry{{Activity: local, Network: v.Network}, {Activity: pending, Network: v.Network}}
	}); err != nil {
		t.Fatal(err)
	}
	q := Command{Action: "transaction-page", ID: v.Open.ID, Network: v.Network, Number: v.Number, Search: "  abCD789  ", Asset: asset, Direction: "in", Limit: 1, FocusKey: activityID(in)}
	get := func() TransactionPage { return run(t, s, q).(TransactionPage) }
	if page := get(); page.Total != 2 || page.Offset != 1 || page.FocusKey != q.FocusKey || page.History[0].Hash != in.Hash {
		t.Fatal("combined filters or focused page incorrect", page)
	}
	q.FocusKey = ""
	q.Direction = "out"
	if page := get(); page.Total != 2 || !page.History[0].Local || page.History[0].State != "confirmed" {
		t.Fatal("merged outgoing transfer duplicated or not linked", page)
	}
	q.Offset = 1
	if page := get(); page.Total != 2 || page.History[0].Hash != pending.Hash || !page.History[0].Local {
		t.Fatal("pending transfer missing from next page", page)
	}
	q.Search, q.Direction = "aa0123", "approval"
	if page := get(); page.Total != 1 || page.History[0].Kind != "approval" {
		t.Fatal("approval mixed with transfers", page)
	}
	q.Search, q.Direction = "", "self"
	if page := get(); page.Total != 1 || page.History[0].Hash != self.Hash {
		t.Fatal("self-transfer filtering incorrect", page)
	}
	q.Direction, q.Search = "", "AA0123"
	if page := get(); page.Total != 3 {
		t.Fatal("multiple events in a transaction not searchable", page)
	}
	q.Offset, q.Asset, q.Direction, q.Search = 0, "", "in", ""
	if page := get(); page.Total != 3 {
		t.Fatal("combined asset filter leaked after reset", page)
	}
	q.Search = "missing"
	if page := get(); page.Total != 0 || len(page.History) != 0 {
		t.Fatal("stale matches", page)
	}
	if err := s.vault.change(func(d *accountState) {
		d.Cache[v.Network] = Snapshot{History: []Activity{makeRow("missing", peer, owner, 100)}}
	}); err != nil {
		t.Fatal(err)
	}
	if page := get(); page.Total != 1 || page.History[0].Hash != "missing" {
		t.Fatal("newly committed deposit missing from search", page)
	}
}

func TestTransactionSearchRespectsTronAddressCase(t *testing.T) {
	row := Activity{From: "TSenderAbc", To: "TRecipient", Hash: "aabbcc", Asset: "native"}
	index := transactionIndex{rows: []transactionRef{{activity: &row}}}
	for _, test := range []struct {
		query string
		count int
	}{{"senderAbc", 0}, {"SenderAbc", 1}, {"AABBCC", 1}} {
		got := index.matching(Command{Search: test.query, Direction: "in"}, row.To, true)
		if len(got) != test.count {
			t.Fatal("wrong TRON match count", test.query, len(got))
		}
	}
}

func TestTransactionPageLocatesDistinctUnindexedTokenRows(t *testing.T) {
	s := NewSession(t.TempDir(), nil)
	defer s.Close()
	v := run(t, s, Command{Action: "import", Name: "旧活动", Words: publicWords, Password: testPassword}).(View)
	a := Activity{Hash: "0x123", Asset: ethUSDT.key(), From: "0xabc", To: "0xdef", Amount: "1", At: 2}
	b := a
	b.Amount, b.At = "2", 1
	cmd := Command{Action: "transaction-page", Network: v.Network, ID: v.Open.ID, Number: 1, Limit: 1, FocusKey: "legacy/" + activityContent(b)}
	for _, index := range []string{"", "7"} {
		b.Event = index
		if err := s.vault.change(func(d *accountState) { d.Cache[v.Network] = Snapshot{History: []Activity{a, b}} }); err != nil {
			t.Fatal(err)
		}
		page := run(t, s, cmd).(TransactionPage)
		if page.Offset != 1 || page.FocusKey != (transactionRef{activity: &b}).key() || len(page.History) != 1 || page.History[0].Amount != "2" {
			t.Fatal("wrong page for a legacy transfer", page)
		}
	}
}

func TestPollingSummaryKeepsTransactionPayloadBounded(t *testing.T) {
	s := NewSession(t.TempDir(), nil)
	defer s.Close()
	v := run(t, s, Command{Action: "import", Name: "轮询测试", Words: publicWords, Password: testPassword}).(View)
	if err := s.vault.change(func(d *accountState) {
		snap := Snapshot{HistoryAt: 22}
		for i := range 250 {
			a := Activity{Hash: fmt.Sprint(i), Asset: "native", State: "pending"}
			snap.History = append(snap.History, a)
			d.Payments = append(d.Payments, Entry{Activity: a, Network: v.Network, Raw: []byte{1}})
		}
		d.Cache[d.cacheKey(v.Network)] = snap
	}); err != nil {
		t.Fatal(err)
	}
	summary := func() View { return run(t, s, Command{Action: "summary-view"}).(View) }
	first := summary()
	if first.Snapshot.HistoryTotal != 250 || first.Snapshot.HistoryAt != 22 || len(first.Snapshot.History) != 0 || len(first.Payments) != 0 || first.PaymentsRevision == "" || first.PaymentsRevision != summary().PaymentsRevision {
		t.Fatalf("polling summary lost metadata or still contains ledger rows")
	}
	if err := s.vault.change(func(d *accountState) { d.Payments[0].State = "confirmed"; d.Payments[0].Raw = nil }); err != nil {
		t.Fatal(err)
	}
	settled := summary().PaymentsRevision
	if settled == first.PaymentsRevision {
		t.Fatal("an old payment's receipt must invalidate a transaction page")
	}
	if err := s.vault.change(func(d *accountState) { d.Payments[1].Expires = nowMS() - 1 }); err != nil {
		t.Fatal(err)
	}
	if summary().PaymentsRevision == settled {
		t.Fatal("expiration changing retry eligibility must invalidate the page")
	}
	v = run(t, s, Command{Action: "view"}).(View)
	if len(v.Payments) != 250 || len(v.Snapshot.History) != walletHistoryPageSize {
		t.Fatal("existing full view callers lost their payment or activity data")
	}
}

func TestTransactionIndexTracksCommittedStateAndRetryDeadline(t *testing.T) {
	s := NewSession(t.TempDir(), nil)
	defer s.Close()
	v := run(t, s, Command{Action: "import", Name: "分页测试", Words: publicWords, Password: testPassword}).(View)
	q := Command{Action: "transaction-page", ID: v.Open.ID, Number: 1, Network: v.Network}
	if err := s.vault.change(func(d *accountState) {
		d.Payments = []Entry{{Network: v.Network, Activity: Activity{Hash: "test", State: "pending", Asset: "native"}, Raw: []byte{1}}}
	}); err != nil {
		t.Fatal(err)
	}
	first := run(t, s, q).(TransactionPage)
	if first.Total != 1 || !first.History[0].CanRetry {
		t.Fatal("missing pending transaction", first)
	}
	if err := s.vault.change(func(d *accountState) {
		d.Payments[0].Expires = nowMS() - 1
		d.Cache[q.Network] = Snapshot{History: []Activity{{Asset: "native", At: 100, Hash: "other"}}}
	}); err != nil {
		t.Fatal(err)
	}
	second := run(t, s, q).(TransactionPage)
	if second.Total != 2 || second.History[0].Hash != "other" || second.History[1].CanRetry {
		t.Fatal("stale transaction index after a commit", second)
	}
	run(t, s, Command{Action: "lock"})
	if s.vault.transactions.rows != nil {
		t.Fatal("transaction references retained after locking")
	}
}
