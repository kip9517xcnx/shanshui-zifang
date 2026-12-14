package wallet

import (
	"fmt"
	"testing"
)

func TestWalletViewBoundsHistoryAndServesOfflinePages(t *testing.T) {
	s := NewSession(t.TempDir(), nil)
	defer s.Close()
	created := run(t, s, Command{Action: "import", Name: "分页测试", Words: publicWords, Password: testPassword}).(View)
	rows := make([]Activity, 250)
	for i := range rows {
		rows[i] = Activity{Hash: fmt.Sprintf("%064x", len(rows)-i), Asset: "native", At: int64(len(rows) - i)}
	}
	key := s.vault.data.cacheKey(s.network.ID)
	if err := s.vault.change(func(data *accountState) {
		snapshot := data.Cache[key]
		snapshot.History = rows
		data.Cache[key] = snapshot
	}); err != nil {
		t.Fatal(err)
	}
	view := run(t, s, Command{Action: "view"}).(View)
	if len(view.Snapshot.History) != walletHistoryPageSize || view.Snapshot.HistoryTotal != len(rows) || !view.Snapshot.HistoryHasMore || view.Snapshot.History[0].At != rows[0].At {
		t.Fatal("wallet view did not return a bounded newest page", len(view.Snapshot.History), view.Snapshot.HistoryTotal)
	}
	page := run(t, s, Command{Action: "history-page", ID: created.Open.ID, Number: 1, Network: view.Network, Offset: 100, Limit: 100}).(HistoryPage)
	if len(page.History) != 100 || page.Offset != 100 || page.Total != uint32(len(rows)) || page.Open.ID != created.Open.ID || page.Number != 1 || page.Network != view.Network || page.History[0] != rows[100] {
		t.Fatal("offline archived page mismatch", page)
	}
	last := run(t, s, Command{Action: "history-page", ID: created.Open.ID, Number: 1, Network: view.Network, Offset: 200, Limit: 500}).(HistoryPage)
	if len(last.History) != 50 || last.History[0] != rows[200] || last.History[49] != rows[249] {
		t.Fatal("last history page mismatch", len(last.History))
	}
	if _, err := s.Execute(t.Context(), Command{Action: "history-page", ID: created.Open.ID, Number: 2, Network: view.Network}); err == nil {
		t.Fatal("stale account received an archived page")
	}
}
