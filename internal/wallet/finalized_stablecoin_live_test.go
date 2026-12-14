package wallet

import (
	"net"
	"os"
	"slices"
	"strings"
	"testing"
	"time"
)

func TestPublicFinalizedStablecoinDeposits(t *testing.T) {
	if os.Getenv("SHANSHUI_WALLET_PUBLIC_TEST") != "1" {
		t.Skip("opt-in public mainnet deposit checks")
	}
	client := publicClient(t)
	for _, tc := range []struct {
		network, owner, hash, event, amount string
		asset                               Asset
		height                              int64
	}{
		{ // Binance-Peg USDT payment to the public burn address.
			"bsc", "0x000000000000000000000000000000000000dead",
			"0x5c0adf12973539db0411f4b6bea72f62ad7b6d8f4eb824b06084fc7ac9813f5b",
			"193", "0.000000804032262945", bscUSDT, 138563280,
		},
		{ // USDT0 payment to the Uniswap v3 USDC/USDT0 0.01% pool.
			"polygon", "0x31083a78e11b18e450fd139f9abea98cd53181b7",
			"0x78aea4d690cf29fb0800862a6fdc1f7cef8744016e693d8c4133692b2529c188",
			"550", "1", polygonUSDT0, 98803250,
		},
	} {
		t.Run(tc.network, func(t *testing.T) {
			n := slices.IndexFunc(networks, func(n Network) bool { return n.ID == tc.network })
			if n < 0 {
				t.Fatalf("missing built-in network %s", tc.network)
			}
			c := node{networks[n], client}
			// Exercise the same archived-block lookup as background history. BSC
			// PublicNode can return a successful empty result for this receipt.
			rows, err := c.historicalIncomingRange(t.Context(), tc.owner, tc.asset, tc.height, tc.height)
			if err != nil {
				t.Fatal(err)
			}
			for _, row := range rows {
				if !strings.EqualFold(row.To, tc.owner) || row.Asset != tc.asset.key() || row.Height != tc.height {
					t.Fatalf("unexpected deposit for the requested address, token and block: %+v", row)
				}
			}
			if !slices.ContainsFunc(rows, func(r Activity) bool {
				return strings.EqualFold(r.Hash, tc.hash) && r.Event == tc.event && r.Amount == tc.amount && r.State == "confirmed" && r.At > 0
			}) {
				t.Fatalf("missing receipt log %s/%s for %s %s", tc.hash, tc.event, tc.amount, tc.asset.Symbol)
			}
			merged, _ := mergeHistory(nil, rows)
			replayed, additions := mergeHistory(merged, rows)
			if len(additions) != 0 || !slices.Equal(merged, replayed) {
				t.Fatalf("replayed deposits changed history or reported %d new events", len(additions))
			}
		})
	}
}

// Start with an empty wallet and use the same service commands as the desktop
// transaction page. The workers alone must discover each historical receipt.
func TestPublicBackgroundDepositHistory(t *testing.T) {
	if os.Getenv("SHANSHUI_WALLET_PUBLIC_TEST") != "1" {
		t.Skip("opt-in public background history checks")
	}
	for _, tc := range []struct {
		network, hash, event, amount string
		asset                        Asset
	}{
		{"bsc", "0xddfd091dd081368bb00ce86abbe61e965e7ae2d10c3787f90bda4cc2fbec2391", "415", "48", bscUSDT},
		{"polygon", "0xc76e476e80bc30b247584595f50c100553aa15cb671353778c33225a0a1bdde9", "3627", "0.5", polygonUSDT0},
	} {
		t.Run(tc.network, func(t *testing.T) {
			t.Parallel()
			mgr, _ := testRoute(t, func(dest string) (net.Conn, error) { return net.DialTimeout("tcp", dest, 6*time.Second) })
			dir := t.TempDir()
			svc := NewService(dir, bridge(mgr), nil)
			defer svc.Close()
			execute := func(s *Service, q Command) any {
				t.Helper()
				v, err := s.Execute(t.Context(), q)
				if err != nil {
					t.Fatalf("%s: %v", q.Action, err)
				}
				return v
			}
			opened := execute(svc, Command{Action: "import", Name: "Public background test", Words: publicWords, Password: testPassword}).(View)
			// Isolate the requested mainnet without changing its real endpoints.
			svc.active.mu.Lock()
			svc.active.catalog = slices.DeleteFunc(slices.Clone(networks), func(n Network) bool { return n.ID != tc.network })
			svc.active.mu.Unlock()
			execute(svc, Command{Action: "network", Network: tc.network})
			execute(svc, Command{Action: "bind", RouteID: "test-route"})
			focus := Activity{Hash: tc.hash, Asset: tc.asset.key(), Event: tc.event}
			query := Command{Action: "transaction-page", ID: opened.Open.ID, Number: opened.Number, Network: tc.network, Asset: tc.asset.key(), Limit: 20, FocusKey: activityID(focus)}
			found := func(s *Service) bool {
				page := execute(s, query).(TransactionPage)
				return page.FocusKey == query.FocusKey && slices.ContainsFunc(page.History, func(row TransactionRow) bool {
					return activityID(row.Activity) == query.FocusKey && strings.EqualFold(row.To, opened.Addresses.EVM) && row.Amount == tc.amount && row.State == "confirmed" && row.At > 0
				})
			}
			deadline := time.Now().Add(5 * time.Minute)
			nextReport := time.Now().Add(30 * time.Second)
			for !found(svc) {
				if now := time.Now(); now.After(nextReport) {
					v := execute(svc, Command{Action: "summary-view"}).(View)
					t.Logf("%d local records, deposit range %d..%d, archive prefix %d", v.Snapshot.HistoryTotal, v.Snapshot.IncomingStart, v.Snapshot.IncomingThrough, v.Snapshot.IncomingArchiveThrough)
					nextReport = now.Add(30 * time.Second)
				}
				if time.Now().After(deadline) {
					t.Fatalf("historical receipt %s did not appear on the transaction page", tc.hash)
				}
				time.Sleep(time.Second)
			}
			execute(svc, Command{Action: "lock"})
			offline := NewService(dir, nil, nil)
			defer offline.Close()
			execute(offline, Command{Action: "unlock", ID: opened.Open.ID, Password: testPassword})
			execute(offline, Command{Action: "network", Network: tc.network})
			if !found(offline) {
				t.Fatal("historical deposit missing from offline transaction page")
			}
			t.Logf("background scan restored %s %s, receipt %s/%s is available offline", tc.amount, tc.asset.Symbol, tc.hash, tc.event)
		})
	}
}

// Restore the public BIP-39 test account in an encrypted temporary vault. The
// historical deposits predate the initial RPC window, so recovering them also
// exercises address-index discovery and archive receipt confirmation.
func TestPublicRestoreStablecoinAccountHistory(t *testing.T) {
	if os.Getenv("SHANSHUI_WALLET_PUBLIC_TEST") != "1" {
		t.Skip("opt-in public account history and archive checks")
	}
	mgr, _ := testRoute(t, func(dest string) (net.Conn, error) { return net.DialTimeout("tcp", dest, 6*time.Second) })
	dir := t.TempDir()
	s := NewSession(dir, bridge(mgr))
	defer s.Close()
	opened := run(t, s, Command{Action: "import", Name: "Public test vector", Words: publicWords, Password: testPassword}).(View)
	owner := opened.Addresses.EVM
	if owner != "0x9858EfFD232B4033E47d90003D41EC34EcaEda94" {
		t.Fatalf("unexpected derived public address %s", owner)
	}
	run(t, s, Command{Action: "bind", RouteID: "test-route"})
	waitRoute(t, s.link)
	type deposit struct {
		hash, event, amount string
		height              int64
	}
	saved := map[string][]Activity{}
	for _, tc := range []struct {
		network, firstSender string
		asset                Asset
		deposits             []deposit
	}{
		{"bsc", "0x3e62e6b1d3f22408f24f052b5451cdaee061badc", bscUSDT, []deposit{
			{"0x92c895868cf0dbf3c5c6c3104756eebfb1791a1e7333212caff6e22652abf125", "67", "0.001012943218582948", 138468131},
			{"0xddfd091dd081368bb00ce86abbe61e965e7ae2d10c3787f90bda4cc2fbec2391", "415", "48", 136373640},
			{"0x85540aa040d3c6e9c9b5a85693ef5fc0bc93f3a0c0312cc435a78aef3a5f6ca7", "185", "72", 136219031},
		}},
		{"polygon", "0x1a902b11444a9cf694a8ac07afa8a434ef360115", polygonUSDT0, []deposit{
			{"0xd2507dab7d071d0248f78702bce054b883cb87025deb2912c30ccf67aa289367", "1194", "0.02", 92892442},
			{"0x94fe2170f95a7ddfb92d04780efe509be4f92bf7ac6bb7bad1229db371564e86", "1771", "0.02", 89747993},
			{"0xc76e476e80bc30b247584595f50c100553aa15cb671353778c33225a0a1bdde9", "3627", "0.5", 83337444},
			{"0x19a5f9264bad5e576a460a6738e85963179987135fcc13a8ff8a4b1cddc95d4a", "0", "0.38", 79599197},
			{"0x788657cc6d0497d822d11593506f6e47a15aab59190eb8df4ca34593e1e5b2cb", "154", "0.008541", 35112555},
		}},
	} {
		t.Run(tc.network, func(t *testing.T) {
			run(t, s, Command{Action: "network", Network: tc.network})
			first := tc.deposits[0]
			legacy := Activity{Hash: first.hash, From: tc.firstSender, To: owner, Amount: first.amount, Asset: tc.asset.key(), State: "confirmed", Height: first.height}
			if err := s.vault.change(func(d *accountState) {
				d.Cache[tc.network] = Snapshot{Through: first.height, HistoryStart: 1, HistoryComplete: true, History: []Activity{legacy}}
			}); err != nil {
				t.Fatal(err)
			}
			older := Command{Action: "older-history", ID: opened.Open.ID, Number: opened.Number, Network: tc.network}
			matches := func(rows []Activity) int {
				count := 0
				for _, want := range tc.deposits {
					for _, r := range rows {
						if r.Hash == want.hash && r.Event == want.event && r.Height == want.height && r.Amount == want.amount && r.Asset == tc.asset.key() && strings.EqualFold(owner, r.To) && r.State == "confirmed" && r.At > 0 {
							count++
						}
					}
				}
				return count
			}
			until := time.Now().Add(5 * time.Minute)
			var v View
			for {
				v = run(t, s, older).(View)
				rows := s.vault.data.Cache[tc.network].History
				if matches(rows) == len(tc.deposits) && (tc.network != "polygon" || v.Snapshot.IncomingStart == 1) {
					break
				}
				if v.Snapshot.IncomingStart == 1 || time.Now().After(until) {
					t.Fatalf("found %d/%d known deposits among %d rows; covered %d..%d; %s", matches(rows), len(tc.deposits), len(rows), v.Snapshot.IncomingStart, v.Snapshot.IncomingThrough, v.OlderNotice)
				}
			}
			// Retain the rows but recheck their heights / address index after reset.
			if err := s.vault.change(func(d *accountState) {
				snap := d.Cache[tc.network]
				snap.IncomingIndexCursor, snap.IncomingIndexRead, snap.IncomingIndexRetryAt = "", false, 0
				if tc.network == "polygon" {
					snap.IncomingStart = tc.deposits[0].height + 1
				}
				d.Cache[tc.network] = snap
			}); err != nil {
				t.Fatal(err)
			}
			v = run(t, s, older).(View)
			replayAdded := v.OlderAdded
			until = time.Now().Add(5 * time.Minute)
			for tc.network == "polygon" && v.Snapshot.IncomingStart > 1 {
				if time.Now().After(until) {
					t.Fatalf("archive replay stopped at %d: %s", v.Snapshot.IncomingStart, v.OlderNotice)
				}
				v = run(t, s, older).(View)
				replayAdded += v.OlderAdded
			}
			rows := s.vault.data.Cache[tc.network].History
			if matches(rows) != len(tc.deposits) || tc.network == "polygon" && v.Snapshot.IncomingStart > first.height {
				t.Fatal("replaying the public address index failed or changed previously confirmed deposits")
			}
			identities := map[string]bool{}
			for _, r := range rows {
				key := activityID(r)
				if identities[key] || r.Event == "" || !strings.EqualFold(owner, r.To) || r.Asset != tc.asset.key() {
					t.Fatalf("unexpected or duplicate deposit after replay: %+v", r)
				}
				identities[key] = true
				t.Logf("%s %s received at block %d, receipt %s/%s", r.Amount, tc.asset.Symbol, r.Height, r.Hash, r.Event)
			}
			saved[tc.network] = slices.Clone(rows)
			t.Logf("address %s: %d deposits including %d pinned receipt logs, confirmed coverage %d..%d, replay added %d", owner, len(rows), len(tc.deposits), v.Snapshot.IncomingStart, v.Snapshot.IncomingThrough, replayAdded)
		})
	}
	run(t, s, Command{Action: "lock"})
	offline := NewSession(dir, nil)
	defer offline.Close()
	run(t, offline, Command{Action: "unlock", ID: opened.Open.ID, Password: testPassword})
	for network, want := range saved {
		run(t, offline, Command{Action: "network", Network: network})
		got := offline.vault.data.Cache[network]
		if !slices.Equal(got.History, want) || network == "polygon" && got.IncomingStart != 1 {
			t.Errorf("%s deposits changed after reopening offline", network)
		}
	}
}
