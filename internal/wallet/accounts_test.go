package wallet

import (
	"encoding/json"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/fbsobreira/gotron-sdk/pkg/address"
	"github.com/shanshuiapi/shanshui-zifang/internal/portablevault"
	"strings"
	"testing"
)

func TestLegacyWalletAndAccountIsolation(t *testing.T) {
	dir := t.TempDir()
	s := NewSession(dir, nil)
	defer s.Close()
	q := Command{Action: "import", Name: "日常钱包", Words: publicWords, Password: testPassword}
	v := run(t, s, q).(View)
	first := v.Addresses
	id := v.Open.ID
	// Build the exact original journal shape, including a signed, unconfirmed payment.
	oldState := map[string]any{
		"ID": id, "RouteID": "original-route",
		"Cache": map[string]Snapshot{
			"ethereum": {Balances: map[string]Balance{"ETH": {Value: "4"}}},
			"base":     {Balances: map[string]Balance{"USDC": {Value: "12"}}, History: []Activity{{Asset: "USDC", Amount: "12"}}},
		},
		"Payments": []Entry{{Activity: Activity{Asset: "ETH", Hash: "old", State: "pending", From: first.EVM}, Network: "ethereum", Raw: []byte{1, 2, 3}}},
	}
	raw, _ := json.Marshal(oldState)
	sec, _ := importSecret(publicWords, "")
	defer sec.clear()
	f := s.vault.file
	var err error
	f.State, err = portablevault.SealPassword(raw, journalPassword(sec), portablevault.DefaultParams())
	if err != nil {
		t.Fatal(err)
	}
	if err = s.vault.write(id, f); err != nil {
		t.Fatal(err)
	}
	s.Close()
	v = run(t, s, Command{Action: "unlock", ID: id, Password: testPassword}).(View)
	if v.Number != 1 || v.Count != 1 || v.Addresses != first || v.RouteID != "original-route" || len(v.Payments) != 1 || !v.Payments[0].CanRetry || v.Snapshot.Balances["native"].Value != "4" || v.Payments[0].Asset != "native" {
		t.Fatal("old journal was lost")
	}
	baseView := run(t, s, Command{Action: "network", Network: "base"}).(View)
	if baseView.Snapshot.Balances[baseUSDC.key()].Value != "12" || baseView.Snapshot.History[0].Asset != baseUSDC.key() {
		t.Fatal("legacy USDC history lost")
	}
	if a, err := s.network.asset(baseUSDC.key()); err != nil || a.Source != "Circle" {
		t.Fatal("previous Base USDC missing")
	}
	run(t, s, Command{Action: "network", Network: "ethereum"})
	s.draft = &draft{}
	v = run(t, s, Command{Action: "add-account"}).(View)
	evm, _ := sec.key(false, 1)
	defer wipeKey(evm)
	tron, _ := sec.key(true, 1)
	defer wipeKey(tron)
	if v.Number != 2 || v.Addresses == first || v.Addresses.EVM != crypto.PubkeyToAddress(evm.PublicKey).Hex() || v.Addresses.TRON != address.PubkeyToAddress(tron.PublicKey).String() || s.draft != nil || len(v.Payments) != 0 || len(v.Snapshot.Balances) != 0 {
		t.Fatal("child address or account isolation failed")
	}
	run(t, s, Command{Action: "network", Network: "tron"})
	child := v.Addresses
	other := q
	other.Words = "legal winner thank year wave sausage worth useful legal winner thank yellow"
	other.Name = "备用钱包"
	other.Count = 5
	v = run(t, s, other).(View)
	if len(v.Accounts) != 2 || v.Count != 5 || v.Open.ID == id {
		t.Fatal("wallet switch failed")
	}
	rejects(t, s, Command{Action: "unlock", ID: id, Password: "wrong"})
	if s.vault.account.ID != v.Open.ID {
		t.Fatal("failed unlock displaced active wallet")
	}
	v = run(t, s, Command{Action: "unlock", ID: id, Password: testPassword}).(View)
	if v.Network != "tron" || v.Number != 2 || v.Addresses != child {
		t.Fatal("selection lost on reopen")
	}
	v = run(t, s, Command{Action: "select-account", Number: 1}).(View)
	if v.Addresses != first {
		t.Fatal("first address changed")
	}
	v = run(t, s, Command{Action: "network", Network: "ethereum"}).(View)
	if len(v.Payments) != 1 || !v.Payments[0].CanRetry {
		t.Fatal("previous pending transfer lost")
	}
	rejects(t, s, Command{Action: "select-account", Number: 3})
	other.Count = 1
	v = run(t, s, other).(View)
	if v.Count != 5 {
		t.Fatal("reimport truncated accounts")
	}
	fifth := run(t, s, Command{Action: "select-account", Number: 5}).(View).Addresses
	fresh := NewSession(t.TempDir(), nil)
	defer fresh.Close()
	other.Count = 5
	run(t, fresh, other)
	if got := run(t, fresh, Command{Action: "select-account", Number: 5}).(View).Addresses; got != fifth || !strings.HasPrefix(got.TRON, "T") {
		t.Fatal("restored account mismatch")
	}
}

func TestRenameChildAccount(t *testing.T) {
	dir := t.TempDir()
	s := NewSession(dir, nil)
	defer s.Close()
	importWallet := Command{Action: "import", Name: "钱包", Words: publicWords, Password: testPassword, Count: 2}
	first := run(t, s, importWallet).(View)
	rename := Command{Action: "rename-account", ID: first.Open.ID, Number: 2, Name: "  日常收款  "}
	v := run(t, s, rename).(View)
	if v.AccountNames[2] != "日常收款" || len(v.AccountNames) != 1 || v.Number != 1 || v.Addresses != first.Addresses {
		t.Fatal("renaming the other account changed the selection or recorded the wrong name")
	}
	for _, invalid := range []Command{
		{Action: rename.Action, ID: rename.ID, Number: 0},
		{Action: rename.Action, ID: rename.ID, Number: 3},
		{Action: rename.Action, ID: rename.ID, Number: 2, Name: strings.Repeat("字", 61)},
		{Action: rename.Action, ID: rename.ID, Number: 2, Name: "x\ny"},
	} {
		rejects(t, s, invalid)
	}
	child := run(t, s, Command{Action: "select-account", Number: 2}).(View)
	other := importWallet
	other.Extension = "second wallet"
	if got := run(t, s, other).(View); len(got.AccountNames) != 0 || got.Open.ID == rename.ID {
		t.Fatal("names leaked into another wallet")
	}
	rejects(t, s, rename)
	s.Close()
	reopened := NewSession(dir, nil)
	defer reopened.Close()
	rejects(t, reopened, rename)
	v = run(t, reopened, Command{Action: "unlock", ID: rename.ID, Password: testPassword}).(View)
	if v.Number != 2 || v.Addresses != child.Addresses || v.AccountNames[2] != "日常收款" {
		t.Fatal("account identity or name lost after reopen")
	}
	rename.Name = " "
	if reset := run(t, reopened, rename).(View); len(reset.AccountNames) != 0 || v.AccountNames[2] != "日常收款" {
		t.Fatal("clearing the name changed the previous view or kept the alias")
	}
	if got := run(t, reopened, importWallet).(View); len(got.AccountNames) != 0 || got.Addresses != child.Addresses {
		t.Fatal("default name or account changed after reimport")
	}
}
