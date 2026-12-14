package wallet

import (
	"strings"
	"testing"

	"github.com/shanshuiapi/shanshui-zifang/internal/portablevault"
)

func TestTransactionExplorerLinks(t *testing.T) {
	digits := strings.Repeat("ab", 32)
	for _, tc := range []struct{ network, url string }{
		{"ethereum", "https://etherscan.io/tx/0x" + digits},
		{"sepolia", "https://sepolia.etherscan.io/tx/0x" + digits},
		{"base", "https://basescan.org/tx/0x" + digits},
		{"base-sepolia", "https://sepolia.basescan.org/tx/0x" + digits},
		{"bsc", "https://bscscan.com/tx/0x" + digits},
		{"polygon", "https://polygonscan.com/tx/0x" + digits},
		{"tron", "https://tronscan.org/transaction/" + digits + "/overview"},
		{"nile", "https://nile.tronscan.org/transaction/" + digits + "/overview"},
	} {
		t.Run(tc.network, func(t *testing.T) {
			s := NewSession(t.TempDir(), nil)
			s.useNetwork(tc.network)
			hash := strings.ToUpper(digits)
			if !s.network.Tron {
				hash = "0X" + hash
			}
			url, err := s.network.explorerURL(hash)
			if !s.network.hasTransactionExplorer() || err != nil || url != tc.url {
				t.Fatalf("transaction link = %q, %v; want %q", url, err, tc.url)
			}
			wrongPrefix := digits
			if s.network.Tron {
				wrongPrefix = "0x" + digits
			}
			for _, bad := range []string{"", wrongPrefix, hash[:len(hash)-1], hash + "00", hash[:len(hash)-1] + "g", hash + "#injected", "https://example.invalid/"} {
				if url, err := s.network.explorerURL(bad); err == nil || url != "" {
					t.Errorf("accepted malformed hash %q", bad)
				}
			}
		})
	}
	custom := CustomNetwork{Name: "Custom", ChainID: 5812, RPC: "https://example.invalid/"}.network()
	if url, err := custom.explorerURL("0x" + digits); err == nil || url != "" || custom.hasTransactionExplorer() {
		t.Fatalf("unexpected explorer for custom network: %q, %v", url, err)
	}
}

func TestTransactionExplorerRequiresKnownActivityInCurrentAccount(t *testing.T) {
	s := NewSession(t.TempDir(), nil)
	v := s.vault
	v.journal = new(portablevault.Session)
	v.account.ID = "wallet-a"
	v.data.Active = 1
	historyHash := "0x" + strings.Repeat("11", 32)
	paymentHash := "0x" + strings.Repeat("ab", 32)
	foreignHash := "0x" + strings.Repeat("ff", 32)
	v.data.Cache = map[string]Snapshot{
		"1/ethereum": {History: []Activity{{Hash: historyHash}}},
		"ethereum":   {History: []Activity{{Hash: foreignHash}}},
	}
	v.data.Payments = []Entry{
		{Network: "ethereum", AccountIndex: 1, Activity: Activity{Hash: paymentHash}},
		{Network: "base", AccountIndex: 1, Activity: Activity{Hash: foreignHash}},
		{Network: "ethereum", AccountIndex: 0, Activity: Activity{Hash: foreignHash}},
	}
	q := Command{ID: v.account.ID, Number: 2, Network: "ethereum", Hash: historyHash}
	for _, hash := range []string{historyHash, strings.ToUpper(paymentHash)} {
		q.Hash = hash
		if url, err := s.transactionExplorerURL(q); err != nil || url != "https://etherscan.io/tx/"+strings.ToLower(hash) {
			t.Fatal(url, err)
		}
	}
	for _, change := range []func(*Command){
		func(q *Command) { q.Hash = foreignHash },
		func(q *Command) { q.ID = "wallet-b" },
		func(q *Command) { q.Number = 1 },
		func(q *Command) { q.Network = "base" },
	} {
		stale := q
		change(&stale)
		if url, err := s.transactionExplorerURL(stale); err == nil || url != "" {
			t.Fatalf("unexpected link for stale or unknown activity: %q", url)
		}
	}
	v.journal = nil
	if url, err := s.transactionExplorerURL(q); err == nil || url != "" {
		t.Fatal("opened a locked wallet's activity")
	}
}
