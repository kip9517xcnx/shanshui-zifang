package wallet

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/fbsobreira/gotron-sdk/pkg/address"
)

func TestCustomContractWithSameSymbol(t *testing.T) {
	const other = "0x0000000000000000000000000000000000000011"
	const dest = "0x2222222222222222222222222222222222222222"
	var wire types.Transaction
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "GET" {
			emit(w, map[string]any{"items": []any{}})
			return
		}
		var q struct {
			Method string
			Params []json.RawMessage
		}
		_ = json.NewDecoder(r.Body).Decode(&q)
		var result any
		switch q.Method {
		case "eth_chainId":
			result = "0x1"
		case "eth_call":
			var opts struct{ To, Data string }
			_ = json.Unmarshal(q.Params[0], &opts)
			switch opts.Data[:10] {
			case "0x313ce567":
				result = fmt.Sprintf("0x%064x", 18)
			case "0x95d89b41":
				result = "0x" + hex.EncodeToString(common.RightPadBytes([]byte("USDT"), 32))
			case "0x06fdde03":
				result = fmt.Sprintf("0x%064x%064x%s", 32, 4, hex.EncodeToString(common.RightPadBytes([]byte("Demo"), 32)))
			case "0x70a08231":
				value := big.NewInt(2000000)
				if strings.EqualFold(opts.To, other) {
					value, _ = new(big.Int).SetString("7000000000000000000", 10)
				}
				result = fmt.Sprintf("0x%064x", value)
			default:
				t.Errorf("unexpected selector %s", opts.Data[:10])
			}
		case "eth_getBalance":
			result = "0x3635c9adc5dea00000"
		case "eth_getTransactionCount", "eth_maxPriorityFeePerGas":
			result = "0x1"
		case "eth_estimateGas":
			result = "0xc350"
		case "eth_getBlockByNumber":
			result = map[string]string{"baseFeePerGas": "0x2", "number": "0x3"}
		case "eth_sendRawTransaction":
			var raw string
			json.Unmarshal(q.Params[0], &raw)
			blob, _ := hexutil.Decode(raw)
			if err := wire.UnmarshalBinary(blob); err != nil {
				t.Error(err)
			}
			result = wire.Hash().Hex()
		default:
			t.Errorf("unexpected method %s", q.Method)
		}
		emit(w, map[string]any{"result": result})
	})
	m, _, n := fixtureClient(t, handler)
	s := NewSession(t.TempDir(), bridge(m))
	defer s.Close()
	s.catalog = []Network{n, networks[2]}
	populate(t, s)
	child := run(t, s, Command{Action: "add-account"}).(View)
	inspect := Command{Action: "inspect-token", Network: n.ID, Contract: other}
	a := run(t, s, inspect).(Asset)
	if a.Name != "Demo" || a.Source != "" || a.Symbol != "USDT" || a.Decimals != 18 {
		t.Fatal("unexpected metadata", a)
	}
	add := Command{Action: "add-token", Network: n.ID, Contract: other}
	run(t, s, Command{Action: "network", Network: "tron"})
	rejects(t, s, add)
	run(t, s, Command{Action: "network", Network: n.ID})
	rejects(t, s, add)
	run(t, s, inspect)
	v := run(t, s, add).(View)
	if len(v.Catalog[0].Assets) != 3 {
		t.Fatal("import missing")
	}
	rejects(t, s, inspect)
	run(t, s, Command{Action: "sync", Network: n.ID})
	b := s.vault.data.Cache[s.vault.data.cacheKey(n.ID)].Balances
	if b[ethUSDT.key()].Value != "2" || b[a.key()].Value != "7" || s.network.Assets[1].Source != "Tether" {
		t.Fatal("same-symbol balances mixed", b)
	}
	ask := Command{Action: "quote", Network: n.ID, Asset: "USDT", To: dest, Amount: "1"}
	rejects(t, s, ask)
	ask.Asset = a.key()
	quote := run(t, s, ask).(Quote)
	run(t, s, Command{Action: "send", Network: n.ID, QuoteID: quote.ID, PIN: testPIN})
	sender, err := types.Sender(types.LatestSignerForChainID(big.NewInt(1)), &wire)
	if err != nil || sender.Hex() != child.Addresses.EVM || wire.To().Hex() != other || new(big.Int).SetBytes(wire.Data()[36:]).String() != "1000000000000000000" {
		t.Fatal("incorrect signer, token or precision")
	}
	e := s.vault.data.Payments[0]
	log := chainLog{Address: ethUSDT.Contract, Topics: []string{transferTopic, fmt.Sprintf("%064x", sender.Bytes()), fmt.Sprintf("%064x", common.HexToAddress(dest).Bytes())}, Data: fmt.Sprintf("%064x", new(big.Int).SetBytes(wire.Data()[36:]))}
	if e.Asset != a.key() || s.network.paid(e, []chainLog{log}) != "unverified" {
		t.Fatal("accepted other token log")
	}
	log.Address = a.Contract
	if s.network.paid(e, []chainLog{log}) != "confirmed" {
		t.Fatal("lost correct receipt")
	}
	run(t, s, Command{Action: "select-account", Number: 1})
	if len(s.vault.data.Cache[s.vault.data.cacheKey(n.ID)].Balances) != 0 {
		t.Fatal("cross account balance")
	}
	ask.Asset = ethUSDT.key()
	run(t, s, ask)
}

func TestDefaultStablecoinsWithExistingImports(t *testing.T) {
	s := NewSession(t.TempDir(), nil)
	defer s.Close()
	opened := run(t, s, Command{Action: "import", Words: publicWords, Name: "fixture", Password: testPassword}).(View)
	defaults := map[string]Asset{"bsc": bscUSDT, "polygon": polygonUSDT0}
	const other = "0x0000000000000000000000000000000000000011"
	for network, token := range defaults {
		run(t, s, Command{Action: "network", Network: network})
		if !slices.Equal(s.network.Assets[1:], []Asset{token}) {
			t.Fatalf("%s default tokens: %+v", network, s.network.Assets)
		}
	}
	// Older journals can contain the new defaults as user imports alongside
	// an unrelated token with the same symbol. Reload the saved journal.
	if err := s.vault.change(func(d *accountState) {
		d.Tokens = map[string][]Asset{}
		for network, token := range defaults {
			old := token
			old.Contract = strings.ToLower(token.Contract)
			d.Tokens[network] = []Asset{old, {Symbol: token.Symbol, Decimals: 8, Contract: other}}
		}
	}); err != nil {
		t.Fatal(err)
	}
	run(t, s, Command{Action: "lock"})
	run(t, s, Command{Action: "unlock", ID: opened.Open.ID, Password: testPassword})
	for network, token := range defaults {
		v := run(t, s, Command{Action: "network", Network: network}).(View)
		want := []Asset{token, {Symbol: token.Symbol, Decimals: 8, Contract: other}}
		if !slices.Equal(s.network.Assets[1:], want) || len(v.Suggestions) != 0 {
			t.Fatalf("%s tokens after upgrade: assets=%+v suggestions=%+v", network, s.network.Assets, v.Suggestions)
		}
		rejects(t, s, Command{Action: "inspect-token", Network: network, Contract: token.Contract})
	}
}

func TestSuggestedTokensAndTRC20Metadata(t *testing.T) {
	for _, n := range networks {
		for _, a := range append(append([]Asset{}, n.Assets[1:]...), suggestions[n.ID]...) {
			if _, _, err := recipient(a.Contract, n.Tron); err != nil {
				t.Fatalf("invalid pinned %s %s: %v", n.ID, a.Symbol, err)
			}
		}
	}
	s := NewSession(t.TempDir(), nil)
	defer s.Close()
	v := run(t, s, Command{Action: "import", Words: publicWords, Name: "fixture", Password: testPassword}).(View)
	run(t, s, Command{Action: "network", Network: "base"})
	a := suggestions["base"][0]
	q := Command{Action: "inspect-token", Network: "base", Contract: a.Contract}
	if got := run(t, s, q).(Asset); got != a {
		t.Fatal("wrong suggested token", got)
	}
	q.Action = "add-token"
	run(t, s, q)
	run(t, s, Command{Action: "lock"})
	run(t, s, Command{Action: "unlock", ID: v.Open.ID, Password: testPassword})
	if len(s.network.Assets) != 2 || s.network.ID != "base" {
		t.Fatal("asset not persisted")
	}
	rejects(t, s, Command{Action: "inspect-token", Network: "base", Contract: "0x0000000000000000000000000000000000000011"})
	tr := networks[2]
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q map[string]any
		json.NewDecoder(r.Body).Decode(&q)
		addr, _ := address.Base58ToAddress(v.Addresses.TRON)
		if r.URL.Path != "/wallet/triggerconstantcontract" || q["visible"] != false || q["contract_address"] != hex.EncodeToString(addr) || q["owner_address"] != q["contract_address"] {
			t.Error("incorrect metadata call")
		}
		v := fmt.Sprintf("%064x", 8)
		if q["function_selector"] != "decimals()" {
			v = hex.EncodeToString(common.RightPadBytes([]byte("TST"), 32))
		}
		emit(w, map[string]any{"result": map[string]bool{"result": true}, "constant_result": []string{v}})
	}))
	defer srv.Close()
	tr.rpc = srv.URL
	c := node{tr, srv.Client()}
	got, err := c.inspectToken(t.Context(), v.Addresses.TRON)
	if err != nil || got.Decimals != 8 || got.Symbol != "TST" || got.Contract != v.Addresses.TRON {
		t.Fatal("TRC20 import", got, err)
	}
}

func TestCustomNetworkUsesBoundRouteAndChainID(t *testing.T) {
	api := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var q struct{ Method string }
		json.NewDecoder(r.Body).Decode(&q)
		var v any = "0x539"
		if q.Method == "eth_getBlockByNumber" {
			v = map[string]string{"number": "0x1"}
		}
		emit(w, map[string]any{"result": v})
	}))
	defer api.Close()
	host := strings.TrimPrefix(api.URL, "https://")
	m, _ := testRoute(t, func(dest string) (net.Conn, error) {
		if dest != "example.com:443" {
			return nil, fmt.Errorf("unexpected host")
		}
		return net.DialTimeout("tcp", host, time.Second)
	})
	s := NewSession(t.TempDir(), bridge(m))
	defer s.Close()
	populate(t, s)
	s.client.Transport.(*http.Transport).TLSClientConfig.RootCAs = api.Client().Transport.(*http.Transport).TLSClientConfig.RootCAs
	q := Command{Action: "add-network", Network: "ethereum", Name: "Dev", Native: "DEV", RPC: "https://example.com", Chain: "1338"}
	rejects(t, s, q)
	q.Chain = "1337"
	v := run(t, s, q).(View)
	if v.Network != "evm-1337" || s.network.Native != "DEV" || s.network.rpc != q.RPC {
		t.Fatal("wrong custom network")
	}
	q.Network = v.Network
	rejects(t, s, q)
	run(t, s, Command{Action: "lock"})
	v = run(t, s, Command{Action: "unlock", ID: v.Open.ID, Password: testPassword}).(View)
	if v.Network != "evm-1337" {
		t.Fatal("custom network not persisted")
	}
}
