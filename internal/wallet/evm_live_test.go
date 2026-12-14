package wallet

import (
	"bytes"
	"context"
	"encoding/hex"
	"fmt"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/crypto"
)

// An opt-in EVM execution test with locally funded accounts, a real token
// bytecode fixture and the production route manager, signer and broadcaster.
func TestAnvilWalletTransfers(t *testing.T) {
	exe := os.Getenv("SHANSHUI_TEST_ANVIL")

	if exe == "" {
		t.Skip("local Anvil/token fixture not configured")
	}
	for _, n := range []Network{networks[3], networks[4], networks[6], networks[7]} {
		if n.Test {
			n.Assets = append([]Asset{n.native()}, suggestions[n.ID][0])
		}
		t.Run(n.ID, func(t *testing.T) { testAnvilNetwork(t, exe, n) })
	}
}
func testAnvilNetwork(t *testing.T, exe string, n Network) {
	runtime, err := os.ReadFile("testdata/token.runtime.hex")
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	endpoint := ln.Addr().String()
	port := ln.Addr().(*net.TCPAddr).Port
	ln.Close()
	cmd := exec.Command(exe, "--host", "127.0.0.1", "--port", fmt.Sprint(port), "--chain-id", fmt.Sprint(n.ChainID), "--silent")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err = cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { cmd.Process.Kill(); cmd.Wait() }()
	n.rpc = "http://" + endpoint
	admin := node{n, &http.Client{Timeout: 3 * time.Second}}
	limit := time.Now().Add(12 * time.Second)
	for {
		if err = admin.verify(t.Context()); err == nil {
			break
		}
		if time.Now().After(limit) {
			t.Fatal(err)
		}
		time.Sleep(100 * time.Millisecond)
	}
	if n.isBase() { // Simulate the two Base fee views within the isolated EVM. The public
		// integration test separately queries both real fee oracles.
		if err := admin.rpcCall(t.Context(), "anvil_setCode", []any{"0x420000000000000000000000000000000000000F", "0x602a60005260206000f3"}, new(any)); err != nil {
			t.Fatal(err)
		}
	}
	key, _ := importSecret(publicWords, "")
	addrs, _ := key.addresses()
	a := n.Assets[1]
	if err := admin.rpcCall(t.Context(), "anvil_setCode", []any{a.Contract, "0x" + strings.TrimSpace(string(runtime))}, new(any)); err != nil {
		t.Fatal(err)
	}
	slot := crypto.Keccak256Hash(common.LeftPadBytes(common.HexToAddress(addrs.EVM).Bytes(), 32), make([]byte, 32))
	if err := admin.rpcCall(t.Context(), "anvil_setStorageAt", []any{a.Contract, slot.Hex(), fmt.Sprintf("0x%064x", new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(a.Decimals+3)), nil))}, new(any)); err != nil {
		t.Fatal(err)
	}
	if err := admin.rpcCall(t.Context(), "anvil_setBalance", []any{addrs.EVM, "0x3635c9adc5dea00000"}, new(any)); err != nil {
		t.Fatal(err)
	}
	history := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/finalized-head":
			emit(w, map[string]int{"number": 50})
		case "/stream":
			emit(w, map[string]any{"header": map[string]int{"number": 50}})
		default:
			emit(w, map[string]any{"items": []any{}})
		}
	}))
	defer history.Close()
	historyAddr := strings.TrimPrefix(history.URL, "http://")
	m, stop := testRoute(t, func(addr string) (net.Conn, error) {
		switch addr {
		case "rpc.wallet.invalid:80":
			return net.DialTimeout("tcp", endpoint, time.Second)
		case "history.wallet.invalid:80":
			return net.DialTimeout("tcp", historyAddr, time.Second)
		}
		return nil, fmt.Errorf("unexpected destination")
	})
	n.rpc = "http://rpc.wallet.invalid"
	n.indexer = "http://history.wallet.invalid"
	s := NewSession(t.TempDir(), bridge(m))
	s.catalog = []Network{n}
	defer s.Close()
	populate(t, s)
	dest := "0x" + hex.EncodeToString(bytes.Repeat([]byte{0x23}, 20))
	for _, asset := range n.Assets {
		q := run(t, s, Command{Action: "quote", Network: n.ID, Asset: asset.key(), To: dest, Amount: "1"}).(Quote)
		run(t, s, Command{Action: "send", Network: n.ID, QuoteID: q.ID, PIN: testPIN})
		var out any
		if err = admin.rpcCall(t.Context(), "anvil_mine", []any{"0x50"}, &out); err != nil {
			t.Fatal(err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		value, err := admin.evmBalance(ctx, dest, asset)
		cancel()
		if err != nil || value.Cmp(new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(asset.Decimals)), nil)) != 0 {
			t.Fatal("recipient balance mismatch", err)
		}
		run(t, s, Command{Action: "sync", Network: n.ID})
		p := s.vault.data.Payments[len(s.vault.data.Payments)-1]
		if p.State != "confirmed" {
			t.Fatal("missing finalized receipt:", p.State)
		}
		t.Logf("%s credited recipient and finalized on local chain %s", asset.Symbol, hexutil.EncodeUint64(uint64(n.ChainID)))
	}
	stop()
	rejects(t, s, Command{Action: "quote", Network: n.ID, Asset: "native", To: dest, Amount: "1"})
}
