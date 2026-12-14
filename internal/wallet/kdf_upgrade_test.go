package wallet

import (
	"bytes"
	"encoding/json"
	"math/big"
	"os"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/shanshuiapi/shanshui-zifang/internal/portablevault"
)

func TestWalletKDFUpgradeOnUnlockAndPayment(t *testing.T) {
	s := NewSession(t.TempDir(), nil)
	defer s.Close()
	sec, err := importSecret(publicWords, "test-extension")
	if err != nil {
		t.Fatal(err)
	}
	defer sec.clear()
	id := sec.id()
	weak := portablevault.Params{Time: 1, Memory: 8192, Threads: 1}
	seal := func(raw []byte, password string) []byte {
		t.Helper()
		ciphertext, err := portablevault.SealPassword(raw, password, weak)
		if err != nil {
			t.Fatal(err)
		}
		return ciphertext
	}
	params := func(ciphertext []byte) portablevault.Params {
		t.Helper()
		m, err := portablevault.MetadataOf(ciphertext)
		if err != nil {
			t.Fatal(err)
		}
		return m.Params
	}
	read := func() diskWallet {
		t.Helper()
		f, err := s.vault.read(id)
		if err != nil {
			t.Fatal(err)
		}
		return f
	}
	seed := sec.seed()
	defer clear(seed)
	oldPIN := seal(seed, testPIN)
	data := accountState{ID: id, Count: 2, Active: 1, AccountNames: map[uint32]string{2: "收款"}, PIN: paymentPIN{Box: oldPIN, Failures: 2},
		Cache: map[string]Snapshot{"1/ethereum": {Balances: map[string]Balance{"ETH": {Value: "4"}}}},
	}
	words, err := json.Marshal(sec)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(words)
	journal, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	legacy := diskWallet{Name: "测试钱包", Keys: seal(words, testPassword), State: seal(journal, journalPassword(sec))}
	unlock := Command{Action: "unlock", ID: id, Password: testPassword}
	bad := legacy
	bad.State = []byte("damaged state")
	if err := s.vault.write(id, bad); err != nil {
		t.Fatal(err)
	}
	rejects(t, s, unlock)
	if f := read(); !bytes.Equal(f.Keys, legacy.Keys) || !bytes.Equal(f.State, bad.State) {
		t.Fatal("updated an unauthenticated wallet")
	}
	if err := s.vault.write(id, legacy); err != nil {
		t.Fatal(err)
	}
	rejects(t, s, Command{Action: "unlock", ID: id, Password: "wrong"})
	if f := read(); !bytes.Equal(f.Keys, legacy.Keys) || !bytes.Equal(f.State, legacy.State) {
		t.Fatal("modified file after wrong password")
	}

	v := run(t, s, unlock).(View)
	f := read()
	if params(f.Keys) != portablevault.DefaultParams() || params(f.State) != portablevault.DefaultParams() {
		t.Fatal("wallet password envelopes were not upgraded")
	}
	if v.Number != 2 || v.AccountNames[2] != "收款" || v.Snapshot.Balances["native"].Value != "4" || s.vault.data.PIN.Failures != 2 || !bytes.Equal(s.vault.data.PIN.Box, oldPIN) {
		t.Fatal("unlock changed wallet data or the PIN")
	}
	backup := run(t, s, Command{Action: "backup", Password: testPassword}).(map[string]any)
	if backup["Words"] != publicWords || backup["HasExtension"] != true {
		t.Fatal("mnemonic backup changed")
	}
	if _, err := s.vault.paymentSeed("000000"); err == nil || s.vault.data.PIN.Failures != 3 || !bytes.Equal(s.vault.data.PIN.Box, oldPIN) {
		t.Fatal("incorrect PIN changed its envelope or failure count")
	}

	// A successful PIN must not return the signing seed if a previous failure
	// count cannot be reset on disk. Use a file where a directory is required.
	dir := s.vault.dir
	path, err := s.vault.path(id)
	if err != nil {
		t.Fatal(err)
	}
	s.vault.dir = path
	got, err := s.vault.paymentSeed(testPIN)
	s.vault.dir = dir
	if err == nil || got != nil || s.vault.data.PIN.Failures != 3 || !bytes.Equal(s.vault.data.PIN.Box, oldPIN) {
		t.Fatal("failed PIN update published a signing seed or changed the active wallet")
	}

	chainID := big.NewInt(s.network.ChainID)
	to := common.HexToAddress("0x1")
	tx := types.NewTx(&types.DynamicFeeTx{ChainID: chainID, Gas: 21000, GasTipCap: big.NewInt(1), GasFeeCap: big.NewInt(2), Value: big.NewInt(1), To: &to})
	unsigned, err := tx.MarshalBinary()
	if err != nil {
		t.Fatal(err)
	}
	d := &draft{Quote: Quote{Intent: Intent{s.network.ID, "native", v.Addresses.EVM, to.Hex(), "0.000000000000000001"}, Expires: nowMS() + 60000}, unsigned: unsigned}
	raw, _, err := s.sign(d, node{Network: s.network}, testPIN)
	if err != nil {
		t.Fatal(err)
	}
	var signed types.Transaction
	if err := signed.UnmarshalBinary(raw); err != nil {
		t.Fatal(err)
	}
	sender, err := types.Sender(types.LatestSignerForChainID(chainID), &signed)
	if err != nil || sender.Hex() != v.Addresses.EVM {
		t.Fatal("changed transaction signer", err)
	}
	if params(s.vault.data.PIN.Box) != portablevault.DefaultParams() || s.vault.data.PIN.Failures != 0 {
		t.Fatal("correct PIN did not upgrade and reset failures")
	}

	stamp := time.Unix(1700000000, 0)
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	s.Close()
	v = run(t, s, unlock).(View)
	if v.Addresses.EVM != sender.Hex() || v.AccountNames[2] != "收款" || v.Snapshot.Balances["native"].Value != "4" {
		t.Fatal("lost asset migration or account selection on reopen")
	}
	got, err = s.vault.paymentSeed(testPIN)
	if err != nil {
		t.Fatal(err)
	}
	defer clear(got)
	if !bytes.Equal(got, seed) || params(s.vault.data.PIN.Box) != portablevault.DefaultParams() {
		t.Fatal("PIN upgrade did not survive a restart")
	}
	if info, err := os.Stat(path); err != nil || !info.ModTime().Equal(stamp) {
		t.Fatal("rewrote a current wallet on credential verification", err)
	}
}
