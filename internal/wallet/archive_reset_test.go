package wallet

import (
	"fmt"
	"net/http"
	"slices"
	"testing"
)

func TestOfflineHistoryResetIsScopedAndDurable(t *testing.T) {
	dir := t.TempDir()
	s := NewSession(dir, nil)
	defer s.Close()
	v := run(t, s, Command{Action: "import", Name: "Reset fixture", Words: publicWords, Password: testPassword}).(View)
	id := v.Open.ID
	run(t, s, Command{Action: "add-account"})
	run(t, s, Command{Action: "select-account", Number: 1})
	run(t, s, Command{Action: "network", Network: "bsc"})
	n := s.network
	row := Activity{Hash: "saved", At: 1234, Height: 12, Asset: n.Assets[1].key(), State: "confirmed"}
	seed := Snapshot{Through: 555, IncomingThrough: 556, IncomingStart: 1, HistoryStart: 1, HistoryComplete: true,
		Quiet: map[string]int64{"native": 555, n.Assets[1].key(): 555}, History: []Activity{row},
		MonitorBlock:  &BlockCheckpoint{Height: 555, Hash: fmt.Sprintf("0x%064x", 555)},
		IncomingBlock: &BlockCheckpoint{Height: 556, Hash: fmt.Sprintf("0x%064x", 556)},
	}
	n.recordArchiveFirst(&seed)
	if seed.ArchiveFirst == nil || seed.ArchiveFirst.Hash != row.Hash {
		t.Fatal("completed checkpoint missing first activity")
	}
	var other string
	if err := s.vault.change(func(d *accountState) {
		d.Cache[d.cacheKey("bsc")] = seed
		d.Cache[d.cacheKey("polygon")] = seed
		child := *d
		child.Active = 1
		other = child.cacheKey("bsc")
		d.Cache[other] = seed
	}); err != nil {
		t.Fatal(err)
	}
	for _, bad := range []Command{{Action: "reset-history", ID: id, Number: 2, Network: "bsc"}, {Action: "reset-history", ID: id, Number: 1, Network: "polygon"}, {Action: "reset-history", ID: "other", Number: 1, Network: "bsc"}} {
		if _, err := s.Execute(t.Context(), bad); err == nil {
			t.Fatal("reset accepted a stale scope", bad)
		}
	}
	req := Command{Action: "reset-history", ID: id, Number: 1, Network: "bsc"}
	got := run(t, s, req).(View)
	if got.ArchiveComplete || got.ArchiveEarliestAt != 0 {
		t.Fatal("reset retained completed status")
	}
	run(t, s, Command{Action: "lock"})
	reopened := NewSession(dir, nil)
	defer reopened.Close()
	run(t, reopened, Command{Action: "unlock", ID: id, Password: testPassword})
	d := reopened.vault.data
	target := d.Cache[d.cacheKey("bsc")]
	if target.HistoryGeneration != seed.HistoryGeneration+1 || target.HistoryComplete || target.ArchiveFirst != nil ||
		target.Through != seed.Through || target.IncomingThrough != seed.IncomingThrough || *target.MonitorBlock != *seed.MonitorBlock || *target.IncomingBlock != *seed.IncomingBlock ||
		!slices.Equal(target.History, seed.History) {
		t.Fatal("offline reset changed stored rows, identity, or live cursor", target)
	}
	for _, k := range []string{other, d.cacheKey("polygon")} {
		x := d.Cache[k]
		if !x.HistoryComplete || x.HistoryGeneration != seed.HistoryGeneration || x.ArchiveFirst.Hash != row.Hash {
			t.Fatal("other account or chain was reset", k)
		}
	}
}

func TestTronMonitorCursorUsesTimeAndVerifiesBlockIdentity(t *testing.T) {
	const ts int64 = 1700000000000
	hash := fmt.Sprintf("%064x", 200)
	tip := &BlockCheckpoint{Height: 200, Hash: hash, Time: ts}
	var reads int
	c := node{networks[2], &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		reads++
		if r.URL.Path != "/walletsolidity/getblockbynum" {
			t.Fatalf("wrong checkpoint endpoint %s", r.URL.Path)
		}
		return apiReply(map[string]any{"blockID": hash, "block_header": map[string]any{"raw_data": map[string]any{"number": 200, "timestamp": ts}}}, 200), nil
	})}}
	if cp, e := c.monitorCheckpoint(t.Context(), nil, ts-1, tip); e != nil || cp != nil {
		t.Fatal("rounded time range to an unscanned block", cp, e)
	}
	cp, e := c.monitorCheckpoint(t.Context(), nil, ts, tip)
	if e != nil || cp == nil || *cp != *tip {
		t.Fatal("lost confirmed TRON checkpoint", cp, e)
	}
	if e := c.verifyMonitorCursor(t.Context(), cp); e != nil || reads != 0 {
		t.Fatal("checked old headers during a normal poll")
	}
	if e := c.verifyMonitorCursor(withCursorVerification(t.Context()), cp); e != nil || reads != 1 {
		t.Fatal("could not verify saved TRON identity", e)
	}
	hash = fmt.Sprintf("%064x", 201)
	if e := c.verifyMonitorCursor(withCursorVerification(t.Context()), cp); e == nil {
		t.Fatal("accepted a changed TRON block")
	}
}

func TestLiveAddressQueryStartsAtRequestedRange(t *testing.T) {
	n := networks[0]
	n.Assets = n.Assets[:1]
	owner := "0x0000000000000000000000000000000000000001"
	calls := 0
	c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		calls++
		q := r.URL.Query()
		if q.Get("block_number") != "1100" || q.Get("index") != "2147483647" {
			t.Fatal("reading above the offline catch-up window", r.URL)
		}
		return apiReply(map[string]any{"items": []any{map[string]any{"hash": fmt.Sprintf("0x%064x", 1), "value": "5", "status": "ok", "timestamp": "2026-01-04T05:08:00Z", "block_number": 1100, "from": map[string]string{"hash": owner}, "to": map[string]string{"hash": owner}}}}, 200), nil
	})}}
	rows, err := c.evmRange(t.Context(), owner, 1001, 1100)
	if err != nil || calls != 1 || len(rows) != 1 || rows[0].Height != 1100 {
		t.Fatal("lost transaction at the upper boundary", rows, err)
	}
}
