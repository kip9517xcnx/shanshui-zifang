package wallet

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/hex"
	"io"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/fbsobreira/gotron-sdk/pkg/address"
	"github.com/fbsobreira/gotron-sdk/pkg/proto/core"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
)

// Optional integration against an isolated, locally funded java-tron private
// chain. Only numeric loopback services are used, including the test indexer.
func TestJavaTronWalletTransfers(t *testing.T) {
	if os.Getenv("SHANSHUI_TEST_JAVATRON") != "1" {
		t.Skip("local java-tron fixture not configured")
	}
	ctx := t.Context()
	idx := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		emit(w, map[string]any{"success": true, "data": []any{}})
	}))
	defer idx.Close()
	rest := node{Network{rpc: "http://127.0.0.1:39872"}, &http.Client{Timeout: 5 * time.Second}}
	rpc := node{Network{rpc: "http://127.0.0.1:39874/jsonrpc"}, rest.http}
	id, err := rpc.quantity(ctx, "eth_chainId", []any{})
	if err != nil {
		t.Fatal(err)
	}
	skeys, _ := importSecret(publicWords, "")
	owner, err := skeys.addresses()
	if err != nil {
		t.Fatal(err)
	}
	acc, err := rest.account(ctx, owner.TRON)
	if err != nil || acc.Balance <= 0 {
		t.Fatalf("private chain genesis funding missing: %s %v", owner.TRON, err)
	}
	pubAddr, _ := address.Base58ToAddress(owner.TRON)
	codePath := os.Getenv("SHANSHUI_TEST_TOKEN_INIT")
	if codePath == "" {
		codePath = "testdata/token.init.hex"
	}
	code, err := os.ReadFile(codePath)
	if err != nil {
		t.Fatal(err)
	}
	bytecode, err := hex.DecodeString(strings.TrimSpace(string(code)))
	if err != nil {
		t.Fatal(err)
	}
	deploy, _ := anypb.New(&core.CreateSmartContract{OwnerAddress: pubAddr, NewContract: &core.SmartContract{OriginAddress: pubAddr, Name: "WalletFixture", Bytecode: bytecode, ConsumeUserResourcePercent: 100, OriginEnergyLimit: 10000000}})
	key, err := skeys.key(true, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer wipeKey(key)
	rest.Tron = true
	txid := broadcastPrivateContract(t, rest, key, &core.Transaction_Contract{Type: core.Transaction_Contract_CreateSmartContract, Parameter: deploy}, 1000000000)
	solid := node{Network{rpc: "http://127.0.0.1:39873"}, rest.http}
	var contract string
	deadline := time.Now().Add(30 * time.Second)
	for time.Now().Before(deadline) {
		var receipt struct {
			Contract string `json:"contract_address"`
			Result   string
			Receipt  struct{ Result string }
		}
		err := solid.post(ctx, "/walletsolidity/gettransactioninfobyid", map[string]string{"value": txid}, &receipt)
		if err != nil {
			t.Fatal(err)
		}
		if receipt.Result == "FAILED" {
			t.Fatal(receipt.Receipt.Result)
		}
		if receipt.Contract != "" {
			contract = tronBase58(receipt.Contract)
			break
		}
		time.Sleep(400 * time.Millisecond)
	}
	if contract == "" {
		t.Fatal("test contract not confirmed")
	}
	n := networks[2]
	n.ChainID = id.Int64()
	n.Assets = []Asset{nativeAsset("TRX", 6), {Symbol: "TestUSD", Decimals: 6, Contract: contract}}
	n.rpc = "http://rpc.wallet.invalid"
	n.indexer = "http://history.wallet.invalid"
	// FullNode exposes Ethereum-compatible JSON-RPC and native REST on separate
	// ports. Route both through the same gateway, as TronGrid does in production.
	gateway := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		u := "http://127.0.0.1:39872"
		if strings.HasPrefix(r.URL.Path, "/walletsolidity/") {
			u = "http://127.0.0.1:39873"
		}
		if r.URL.Path == "/jsonrpc" {
			u = "http://127.0.0.1:39874"
		}
		req, _ := http.NewRequestWithContext(r.Context(), r.Method, u+r.URL.RequestURI(), r.Body)
		req.Header.Set("Content-Type", "application/json")
		resp, e := rest.http.Do(req)
		if e != nil {
			http.Error(w, "upstream error", 502)
			return
		}
		defer resp.Body.Close()
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(resp.StatusCode)
		_, _ = io.Copy(w, resp.Body)
	}))
	defer gateway.Close()
	m, stop := testRoute(t, func(dest string) (net.Conn, error) {
		target := strings.TrimPrefix(gateway.URL, "http://")
		if dest == "history.wallet.invalid:80" {
			target = strings.TrimPrefix(idx.URL, "http://")
		}
		return net.DialTimeout("tcp", target, time.Second)
	})
	s := NewSession(t.TempDir(), bridge(m))
	s.catalog = []Network{n}
	defer s.Close()
	populate(t, s)
	dest := address.Address(append([]byte{0x41}, bytes.Repeat([]byte{0x32}, 20)...)).String()
	for _, a := range n.Assets {
		var before *big.Int
		if a.Contract == "" {
			account, e := rest.account(ctx, dest)
			if e != nil {
				t.Fatal(e)
			}
			before = big.NewInt(account.Balance)
		} else {
			before, err = rest.tokenBalance(ctx, dest, a)
			if err != nil {
				t.Fatal(err)
			}
		}
		q := run(t, s, Command{Action: "quote", Network: n.ID, Asset: a.key(), To: dest, Amount: "1"}).(Quote)
		run(t, s, Command{Action: "send", Network: n.ID, QuoteID: q.ID, PIN: testPIN})
		until := time.Now().Add(25 * time.Second)
		for time.Now().Before(until) {
			run(t, s, Command{Action: "sync", Network: n.ID})
			if s.vault.data.Payments[len(s.vault.data.Payments)-1].State != "pending" {
				break
			}
			time.Sleep(700 * time.Millisecond)
		}
		if p := s.vault.data.Payments[len(s.vault.data.Payments)-1]; p.State != "confirmed" {
			t.Fatal("TRON receipt", p.State)
		}
		var after *big.Int
		if a.Contract == "" {
			account, e := rest.account(ctx, dest)
			if e != nil {
				t.Fatal(e)
			}
			after = big.NewInt(account.Balance)
		} else {
			after, err = rest.tokenBalance(ctx, dest, a)
			if err != nil {
				t.Fatal(err)
			}
		}
		if after.Sub(after, before).Cmp(big.NewInt(1000000)) != 0 {
			t.Fatal("recipient credit differs")
		}
		t.Logf("%s credited and finalized on private java-tron", a.Symbol)
	}
	if os.Getenv("SHANSHUI_TEST_TRON_RENTAL") == "1" {
		t.Run("energy-rental", func(t *testing.T) { testPrivateRental(t, s, rest, skeys, n, dest) })
	}
	stop()
	rejects(t, s, Command{Action: "quote", Network: n.ID, Asset: "native", To: dest, Amount: "1"})
}

// The fixture's provider and contract deployment use a private, pre-funded node.
func broadcastPrivateContract(t *testing.T, rest node, key *ecdsa.PrivateKey, contract *core.Transaction_Contract, feeLimit int64) string {
	t.Helper()
	head, err := rest.head(t.Context(), false)
	if err != nil {
		t.Fatal(err)
	}
	blockID, _ := hex.DecodeString(head.ID)
	now := nowMS()
	raw := &core.TransactionRaw{Contract: []*core.Transaction_Contract{contract}, RefBlockBytes: blockID[6:8], RefBlockHash: blockID[8:16], Timestamp: now, Expiration: now + 120000, FeeLimit: feeLimit}
	payload, err := proto.Marshal(raw)
	if err != nil {
		t.Fatal(err)
	}
	hash := sha256.Sum256(payload)
	sig, err := crypto.Sign(hash[:], key)
	if err != nil {
		t.Fatal(err)
	}
	wire, err := proto.Marshal(&core.Transaction{RawData: raw, Signature: [][]byte{sig}})
	if err != nil {
		t.Fatal(err)
	}
	id := hex.EncodeToString(hash[:])
	if err := rest.broadcast(t.Context(), wire, id); err != nil {
		t.Fatal(err)
	}
	return id
}

func testPrivateRental(t *testing.T, s *Session, rest node, seed secret, n Network, to string) {
	ctx := t.Context()
	vendorKey, err := seed.key(true, 1)
	if err != nil {
		t.Fatal(err)
	}
	defer wipeKey(vendorKey)
	vendor := address.PubkeyToAddress(vendorKey.PublicKey)
	cfg := Command{Action: "set-rental", Network: n.ID, ID: s.vault.account.ID, Number: 1, To: vendor.String(), Amount: "100.125", Auto: true}
	run(t, s, cfg)
	token := Command{Action: "quote", Network: n.ID, Asset: n.Assets[1].key(), To: to, Amount: "0.25"}
	original := run(t, s, token).(Quote)
	before, err := rest.account(ctx, vendor.String())
	if err != nil {
		t.Fatal(err)
	}
	order := cfg
	order.Action = "quote-rental"
	order.Energy = original.Tron.Energy
	rent := run(t, s, order).(Quote)
	send := func(q Quote) string {
		return run(t, s, Command{Action: "send", Network: n.ID, QuoteID: q.ID, PIN: testPIN}).(View).Transfer.Hash
	}
	order.Hash = send(rent)
	order.Action = "check-rental"
	wait := func(description string, ready func() bool) {
		t.Helper()
		until := time.Now().Add(35 * time.Second)
		for time.Now().Before(until) {
			if ready() {
				return
			}
			time.Sleep(600 * time.Millisecond)
		}
		t.Fatal(description)
	}
	wait("missing rental receipt", func() bool {
		v := run(t, s, order).(View)
		return v.WaitingRental != nil && v.WaitingRental.State == "confirmed"
	})
	after, err := rest.account(ctx, vendor.String())
	if err != nil || after.Balance-before.Balance != 100125000 {
		t.Fatal("incorrect rent credited", err)
	}
	owner, _ := address.Base58ToAddress(s.vault.addresses.TRON)
	freeze, err := anypb.New(&core.FreezeBalanceContract{OwnerAddress: vendor, FrozenBalance: 80000000, FrozenDuration: 3, Resource: core.ResourceCode_ENERGY, ReceiverAddress: owner})
	if err != nil {
		t.Fatal(err)
	}
	broadcastPrivateContract(t, rest, vendorKey, &core.Transaction_Contract{Type: core.Transaction_Contract_FreezeBalanceContract, Parameter: freeze}, 0)
	wait("delegated energy missing", func() bool {
		v := run(t, s, order).(View)
		return v.WaitingRental == nil && v.Snapshot.Resources != nil && v.Snapshot.Resources.Energy >= original.Tron.Energy
	})
	token.RentalHash = order.Hash
	fresh := run(t, s, token).(Quote)
	beforeToken, err := rest.tokenBalance(ctx, to, n.Assets[1])
	if err != nil {
		t.Fatal(err)
	}
	hash := send(fresh)
	wait("original token payment was not confirmed", func() bool {
		run(t, s, Command{Action: "sync", Network: n.ID})
		p := s.vault.data.Payments[len(s.vault.data.Payments)-1]
		return p.Hash == hash && p.State == "confirmed"
	})
	received, err := rest.tokenBalance(ctx, to, n.Assets[1])
	if err != nil || received.Sub(received, beforeToken).Cmp(big.NewInt(250000)) != 0 {
		t.Fatal("incorrect token amount credited", err)
	}
	t.Logf("Rent %s TRX credited once; delegation supplied %d available energy for %d required; original %s tokens credited", rent.Amount, fresh.Tron.Resources.Energy, fresh.Tron.Energy, fresh.Amount)
}
