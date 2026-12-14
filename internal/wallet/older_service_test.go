package wallet

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestOlderHistoryServiceBackfillsAndRetainsAccountRecords(t *testing.T) {
	const owner = "0x9858EfFD232B4033E47d90003D41EC34EcaEda94" // publicWords, first account
	const sender = "0x2222222222222222222222222222222222222222"
	hash := func(height int) string { return fmt.Sprintf("0x%064x", height) }
	const firstHead = 1000
	var head atomic.Int64
	head.Store(firstHead)
	var rejectIndex atomic.Bool
	var blockBalance atomic.Bool
	var requestMu sync.Mutex
	requests := map[string]int{}
	balanceStarted, balanceRelease := make(chan struct{}), make(chan struct{})
	resumeBalance := sync.OnceFunc(func() { close(balanceRelease) })
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requestMu.Lock()
		requests[r.Method+" "+r.URL.Path]++
		requestMu.Unlock()
		if r.Method == "GET" {
			if strings.HasSuffix(r.URL.Path, "/blocks") {
				emit(w, []any{map[string]any{"height": head.Load()}})
				return
			}
			if rejectIndex.Load() {
				http.Error(w, "synthetic index failure", http.StatusServiceUnavailable)
				return
			}
			items := []any{}
			if strings.Contains(strings.ToLower(r.URL.Path), strings.ToLower(owner)) {
				for _, h := range []int{1001, 990, 340, 5} {
					items = append(items, map[string]any{
						"hash": hash(h), "block_number": h, "status": "ok", "timestamp": time.Unix(int64(h), 0).UTC().Format(time.RFC3339),
						"value": "1000000000000000000", "from": map[string]string{"hash": sender}, "to": map[string]string{"hash": owner},
					})
				}
			}
			emit(w, map[string]any{"items": items})
			return
		}
		var rpc struct {
			Method string
			Params []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&rpc); err != nil {
			t.Error(err)
			return
		}
		var result any
		switch rpc.Method {
		case "eth_chainId":
			result = "0x1"
		case "eth_getBlockByNumber":
			var requested string
			if len(rpc.Params) != 0 {
				_ = json.Unmarshal(rpc.Params[0], &requested)
			}
			if requested == "finalized" {
				result = map[string]string{"number": fmt.Sprintf("0x%x", head.Load())}
			} else {
				result = map[string]string{"number": requested}
			}
		case "eth_getBalance":
			if blockBalance.Swap(false) {
				close(balanceStarted)
				select {
				case <-balanceRelease:
				case <-r.Context().Done():
					return
				}
			}
			result = "0x0"
		default:
			t.Errorf("unexpected RPC %s", rpc.Method)
			return
		}
		emit(w, map[string]any{"result": result})
	})
	mgr, _, n := fixtureClient(t, handler)
	n.Assets = n.Assets[:1]
	n.Test = true // Do not look up market prices in this local-only fixture.
	dir := t.TempDir()
	var historicalNotices atomic.Int32
	var noticeMu sync.Mutex
	var notices []ScanNotice
	svc := NewService(dir, bridge(mgr), func(n ScanNotice) {
		noticeMu.Lock()
		notices = append(notices, n)
		noticeMu.Unlock()
		if n.Hash == hash(340) || n.Hash == hash(5) {
			historicalNotices.Add(1)
		}
	})
	countRequests := func() map[string]int {
		requestMu.Lock()
		defer requestMu.Unlock()
		copy := make(map[string]int, len(requests))
		for path, count := range requests {
			copy[path] = count
		}
		return copy
	}
	lastRefreshNotice := func() ScanNotice {
		noticeMu.Lock()
		defer noticeMu.Unlock()
		for i := len(notices) - 1; i >= 0; i-- {
			if notices[i].RefreshState != "" {
				return notices[i]
			}
		}
		return ScanNotice{}
	}
	defer svc.Close()
	defer resumeBalance()
	view := func(q Command) View {
		t.Helper()
		value, err := svc.Execute(t.Context(), q)
		if err != nil {
			t.Fatalf("%s: %v", q.Action, err)
		}
		return value.(View)
	}
	read := func() View { return view(Command{Action: "view"}) }
	imported := view(Command{Action: "import", Name: "History fixture", Words: publicWords, Password: testPassword})
	// The service constructs a fresh session on import. Substitute the fixture
	// network before binding so every history request travels over the test route.
	s := svc.active
	s.mu.Lock()
	s.catalog = []Network{n}
	s.useNetwork(n.ID)
	s.mu.Unlock()
	view(Command{Action: "network", Network: n.ID})
	view(Command{Action: "bind", RouteID: "test-route"})
	waitRoute(t, s.link)
	refresh := func() {
		t.Helper()
		if _, err := svc.Execute(t.Context(), Command{Action: "refresh", Network: n.ID}); err != nil {
			t.Fatal(err)
		}
	}
	waitHead := func(want int64) View {
		t.Helper()
		deadline := time.Now().Add(8 * time.Second)
		for time.Now().Before(deadline) {
			if v := read(); v.Snapshot.Through == want && !v.Syncing {
				return v
			}
			time.Sleep(15 * time.Millisecond)
		}
		v := read()
		t.Fatalf("cache never reached block %d; snapshot = %+v; route = %+v; routed requests = %v; last refresh notice = %+v", want, v.Snapshot, s.link.Status(), countRequests(), lastRefreshNotice())
		return View{}
	}
	refresh()
	initial := waitHead(firstHead)
	if len(initial.Snapshot.History) != 1 || initial.Snapshot.History[0].Hash != hash(990) || !initial.ExplorerAvailable {
		t.Fatal("unexpected first sync", initial.Snapshot)
	}
	older := Command{Action: "older-history", ID: imported.Open.ID, Network: n.ID, Number: 1}
	rejectIndex.Store(true)
	if _, err := svc.Execute(t.Context(), older); err == nil {
		t.Fatal("index outage treated as a valid empty page")
	}
	afterFailure := read().Snapshot
	if afterFailure.HistoryStart != initial.Snapshot.HistoryStart || afterFailure.Through != initial.Snapshot.Through || !slices.Equal(afterFailure.History, initial.Snapshot.History) {
		t.Fatal("failed request changed coverage or history", afterFailure)
	}
	rejectIndex.Store(false)

	// Pause a real background refresh after it has captured the original
	// snapshot. Release it while the history service processes the older page.
	head.Store(1001)
	blockBalance.Store(true)
	refresh()
	select {
	case <-balanceStarted:
	case <-time.After(5 * time.Second):
		t.Fatal("background refresh did not begin")
	}
	type pageResult struct {
		value any
		err   error
	}
	loaded := make(chan pageResult, 1)
	go func() { value, err := svc.Execute(t.Context(), older); loaded <- pageResult{value, err} }()
	var page pageResult
	select {
	case page = <-loaded:
		resumeBalance()
	case <-time.After(100 * time.Millisecond):
		resumeBalance()
		select {
		case page = <-loaded:
		case <-time.After(10 * time.Second):
			t.Fatal("older page did not finish")
		}
	}
	if page.err != nil {
		t.Fatal("retry after index recovery", page.err)
	}
	backfilled := page.value.(View)
	if backfilled.OlderAdded != 1 || backfilled.Snapshot.HistoryStart >= initial.Snapshot.HistoryStart {
		t.Fatal("missing earlier page", backfilled.Snapshot)
	}
	refresh()
	caughtUp := waitHead(1001)
	if caughtUp.Snapshot.HistoryStart != backfilled.Snapshot.HistoryStart || len(caughtUp.Snapshot.History) != 3 {
		t.Fatal("older and forward reads overwrote one another", caughtUp.Snapshot)
	}
	for i, h := range []int{1001, 990, 340} {
		row := caughtUp.Snapshot.History[i]
		if row.Hash != hash(h) || row.From != sender || row.To != owner || row.Height != int64(h) || row.State != "confirmed" || row.Amount != "1" || row.Asset != "native" {
			t.Errorf("unexpected activity at %d: %+v", i, row)
		}
	}
	explore := older
	explore.Action, explore.Hash = "explore-transaction", hash(340)
	if link, err := svc.Execute(t.Context(), explore); err != nil || link != "https://etherscan.io/tx/"+explore.Hash {
		t.Fatal("cannot explore backfilled transaction", link, err)
	}
	complete := view(older)
	if !complete.Snapshot.HistoryComplete || complete.OlderAdded != 1 || len(complete.Snapshot.History) != 4 || complete.Snapshot.History[3].Hash != hash(5) {
		t.Fatal("earliest transfer missing", complete.Snapshot)
	}
	if historicalNotices.Load() != 0 {
		t.Fatal("retroactive transfers triggered a new-payment notification")
	}

	view(Command{Action: "add-account"})
	if _, err := svc.Execute(t.Context(), older); err == nil {
		t.Fatal("stale account selected history")
	}
	if _, err := svc.Execute(t.Context(), explore); err == nil {
		t.Fatal("stale account explored history")
	}
	older.Number = 2
	second := view(older)
	if len(second.Snapshot.History) != 0 {
		t.Fatal("second account read first account's transaction", second.Snapshot)
	}
	explore.Number = 2
	if _, err := svc.Execute(t.Context(), explore); err == nil {
		t.Fatal("second account explored another account's transaction")
	}
	view(Command{Action: "select-account", Number: 1})
	svc.Close()
	// Reopen the encrypted ledger without a Connect callback or any RPC.
	fresh := NewService(dir, nil, nil)
	defer fresh.Close()
	result, err := fresh.Execute(t.Context(), Command{Action: "unlock", ID: imported.Open.ID, Password: testPassword})
	if err != nil {
		t.Fatal(err)
	}
	offline := result.(View)
	if !slices.Equal(offline.Snapshot.History, complete.Snapshot.History) || offline.Snapshot.Through != complete.Snapshot.Through || offline.Snapshot.HistoryStart != complete.Snapshot.HistoryStart || !offline.Snapshot.HistoryComplete {
		t.Fatal("offline reopen lost synced records", offline.Snapshot)
	}
}
