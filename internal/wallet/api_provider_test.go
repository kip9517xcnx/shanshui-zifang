package wallet

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fbsobreira/gotron-sdk/pkg/address"
)

type testAPITransport func(*http.Request) (*http.Response, error)

func (f testAPITransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }
func apiReply(payload any, status int) *http.Response {
	b, _ := json.Marshal(payload)
	return &http.Response{StatusCode: status, Header: make(http.Header), Body: io.NopCloser(bytes.NewReader(b))}
}

func TestWalletAPISelectionAndKeys(t *testing.T) {
	// No public network traffic: the selected destination and credential header are observed before a fixture reply.
	m, _, _ := fixtureClient(t, http.NotFoundHandler())
	dir := t.TempDir()
	s := NewSession(dir, bridge(m))
	defer s.Close()
	populate(t, s)
	v := run(t, s, Command{Action: "network", Network: "tron"}).(View)
	if v.API.Selected != gridProvider || len(v.API.Choices) != 3 || v.API.HasKey {
		t.Fatal("wrong default API")
	}
	credential := rand.Text()
	gridStatus := http.StatusForbidden
	badChain := false
	badFullNode := false
	hits := map[string]int{}
	tr := testAPITransport(func(r *http.Request) (*http.Response, error) {
		host, path := r.URL.Host, r.URL.Path
		hits[host]++
		if strings.Contains(path, s.vault.addresses.TRON) || strings.Contains(r.URL.String(), credential) {
			t.Fatal("validation exposed wallet address or key in URL")
		}
		gridHeader, tatumHeader := r.Header.Get("TRON-PRO-API-KEY"), r.Header.Get("x-api-key")
		if gridHeader != "" && (host != "api.trongrid.io" || gridHeader != credential) || tatumHeader != "" && (host != "api.tatum.io" && host != "tron-mainnet.gateway.tatum.io" || tatumHeader != credential) {
			t.Fatal("key sent to incorrect host")
		}
		switch {
		case strings.HasSuffix(path, "/jsonrpc") || host == "tron-evm-rpc.publicnode.com":
			id := "0x2b6653dc"
			if badChain {
				id = "0x1"
			}
			return apiReply(map[string]string{"result": id}, 200), nil
		case path == "/walletsolidity/getnowblock":
			return apiReply(map[string]any{"blockID": strings.Repeat("a", 64), "block_header": map[string]any{"raw_data": map[string]int64{"number": 50, "timestamp": 1000000}}}, 200), nil
		case path == "/wallet/getchainparameters":
			if badFullNode {
				return apiReply(map[string]string{}, 403), nil
			}
			keys := []map[string]any{}
			for _, k := range []string{"getEnergyFee", "getTransactionFee", "getCreateAccountFee", "getCreateNewAccountFeeInSystemContract", "getCreateNewAccountBandwidthRate", "getMaxFeeLimit"} {
				keys = append(keys, map[string]any{"Key": k, "Value": 1})
			}
			return apiReply(map[string]any{"ChainParameter": keys}, 200), nil
		case host == "api.tatum.io":
			if tatumHeader != credential {
				return apiReply(nil, 401), nil
			}
			return apiReply(map[string]any{"transactions": []any{}}, 200), nil
		case host == "api.trongrid.io":
			if gridStatus != 200 && gridHeader == "" {
				return apiReply(nil, gridStatus), nil
			}
			return apiReply(map[string]any{"success": true, "data": []any{}}, 200), nil
		default:
			return nil, fmt.Errorf("test unexpectedly requested %s %s", host, path)
		}
	})
	s.client.Transport = tr
	id := s.vault.account.ID
	q := Command{Action: "set-api", ID: id, Network: "tron", Provider: publicNodeProvider}
	s.draft = &draft{}
	s.preview = &Asset{}
	v = run(t, s, q).(View)
	if hits["tron-rpc.publicnode.com"] != 1 || hits["tron-solidity-rpc.publicnode.com"] != 1 || hits["tron-evm-rpc.publicnode.com"] != 1 || hits["api.trongrid.io"] != 0 || s.draft != nil || s.preview != nil || v.API.Selected != publicNodeProvider {
		t.Fatal("independent PublicNode validation or draft invalidation failed", hits)
	}
	// The shared history index still identifies its own 403 without rerouting or changing the chosen endpoint.
	if _, err := (node{s.network, s.client}).tronRange(t.Context(), tronUSDT.Contract, 1, 2); err == nil || !strings.Contains(err.Error(), "api.trongrid.io") || !strings.Contains(err.Error(), "403") {
		t.Fatalf("history refusal not reported: %v", err)
	}
	q.Provider = tatumProvider
	rejects(t, s, q)
	q.APIKey = credential
	badChain = true
	rejects(t, s, q)
	badChain = false
	badFullNode = true
	rejects(t, s, q)
	badFullNode = false
	if s.network.api.provider != publicNodeProvider {
		t.Fatal("failed validation replaced a working configuration")
	}
	v = run(t, s, q).(View)
	if v.API.Selected != tatumProvider || !v.API.HasKey || hits["api.tatum.io"] != 2 {
		t.Fatal("Tatum index was not checked with the credential")
	}
	wire, _ := json.Marshal(v)
	if bytes.Contains(wire, []byte(credential)) {
		t.Fatal("wallet view exposed key")
	}
	files, _ := filepath.Glob(filepath.Join(dir, "*"))
	for _, path := range files {
		b, _ := os.ReadFile(path)
		if bytes.Contains(b, []byte(credential)) {
			t.Fatal("unprotected API key on disk")
		}
	}
	s.Close()
	v = run(t, s, Command{Action: "unlock", ID: id, Password: testPassword}).(View)
	waitRoute(t, s.link)
	s.client.Transport = tr
	if v.API.Selected != tatumProvider || !v.API.HasKey || s.network.api.key != credential {
		t.Fatal("provider or credential not restored")
	}
	run(t, s, Command{Action: "add-account"})
	q.APIKey = ""
	run(t, s, q) // retained across child accounts
	q.Provider = gridProvider
	rejects(t, s, q) // switching providers never reuses a Tatum credential for TronGrid
	q.APIKey = credential
	run(t, s, q)
	q.Provider = publicNodeProvider
	q.APIKey = ""
	v = run(t, s, q).(View)
	if !v.API.HasKey {
		t.Fatal("same index credential was discarded")
	}
	q.ClearKey = true
	v = run(t, s, q).(View)
	if v.API.HasKey || s.network.api.key != "" {
		t.Fatal("key was not removed")
	}
	wrong := q
	wrong.ID = "other-wallet"
	rejects(t, s, wrong)
	wrong = q
	wrong.Network = "nile"
	rejects(t, s, wrong)
	wrong = q
	wrong.Provider = "https://arbitrary.invalid"
	rejects(t, s, wrong)
	v = run(t, s, Command{Action: "network", Network: "ethereum"}).(View)
	if v.API.Selected != "default" || s.network.api.key != "" {
		t.Fatal("config leaked between networks")
	}
}

func TestAPIKeyOrigin(t *testing.T) {
	n := networks[2]
	n.useAPI(apiPresets(n)[2], rand.Text())
	for _, u := range []string{"http://api.tatum.io/v3/tron", "https://api.tatum.io.evil.invalid/", "https://api.tatum.io:444/", "https://api.trongrid.io/", "https://coins.llama.fi/"} {
		r, _ := http.NewRequest(http.MethodGet, u, nil)
		n.authorizeAPI(r)
		if len(r.Header) != 0 {
			t.Fatal("credential leaked across origins", u)
		}
	}
}

func TestTatumTronConfirmedHistory(t *testing.T) {
	ownerRaw := append([]byte{0x41}, bytes.Repeat([]byte{0x11}, 20)...)
	payeeRaw := append([]byte{0x41}, bytes.Repeat([]byte{0x22}, 20)...)
	owner, other := address.Address(ownerRaw).String(), address.Address(payeeRaw).String()
	contract, _ := address.Base58ToAddress(tronUSDT.Contract)
	n := networks[2]
	n.useAPI(apiPresets(n)[2], rand.Text())
	nativeHash, tokenHash := strings.Repeat("1", 64), strings.Repeat("2", 64)
	pages := 0
	badPage := false
	badReceipt := false
	c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
		if r.Header.Get("x-api-key") != n.api.key {
			t.Fatal("missing scoped key")
		}
		q := r.URL.Query()
		switch {
		case r.URL.Host == "api.tatum.io":
			pages++
			if q.Get("minTimestamp") != "1000" || q.Get("maxTimestamp") != "2000" || q.Get("onlyConfirmed") != "true" || q.Get("orderBy") != "block_timestamp,asc" {
				t.Fatal("invalid history range")
			}
			if badPage {
				return apiReply(map[string]string{"next": "opaque"}, 200), nil
			}
			if strings.HasSuffix(r.URL.Path, "/trc20") {
				if q.Get("contractAddress") != tronUSDT.Contract || q.Has("next") || q.Has("tokenAddress") {
					t.Fatal("bad token page")
				}
				return apiReply(map[string]any{"transactions": []any{map[string]any{"txID": tokenHash, "tokenInfo": map[string]string{"address": tronUSDT.Contract}, "value": "999999"}}}, 200), nil
			}
			if q.Has("next") {
				if q.Get("next") != "cursor/2" {
					t.Fatal("lost page cursor")
				}
				return apiReply(map[string]any{"transactions": []any{}}, 200), nil
			}
			return apiReply(map[string]any{"next": "cursor/2", "transactions": []any{map[string]any{"txID": nativeHash, "ret": []any{map[string]string{"contractRet": "SUCCESS"}}, "blockNumber": 33, "rawData": map[string]any{"timestamp": 1, "contract": []any{map[string]any{"type": "TransferContract", "parameter": map[string]any{"value": map[string]any{"owner_address": hex.EncodeToString(ownerRaw), "toAddressBase58": other, "amount": 1000000}}}}}}}}, 200), nil
		case r.URL.Path == "/walletsolidity/getblockbynum":
			return apiReply(map[string]any{"block_header": map[string]any{"raw_data": map[string]int64{"number": 33, "timestamp": 1234}}}, 200), nil
		case r.URL.Path == "/walletsolidity/gettransactioninfobyid":
			id := tokenHash
			if badReceipt {
				id = nativeHash
			}
			return apiReply(map[string]any{"id": id, "blockTimeStamp": 1500, "receipt": map[string]string{"result": "SUCCESS"}, "log": []any{map[string]any{"address": hex.EncodeToString(contract[1:]), "topics": []string{transferTopic, fmt.Sprintf("%064x", payeeRaw[1:]), fmt.Sprintf("%064x", ownerRaw[1:])}, "data": fmt.Sprintf("%064x", 2000000)}}}, 200), nil
		default:
			return nil, fmt.Errorf("unexpected endpoint %s", r.URL.Host)
		}
	})}}
	rows, err := c.tronRange(t.Context(), owner, 1000, 2000)
	if err != nil || pages != 3 || len(rows) != 2 || rows[0].Amount != "1" || rows[0].At != 1234 || rows[0].To != other || rows[1].To != owner || rows[1].Amount != "2" || rows[1].Asset != tronUSDT.key() || rows[1].Height != 1500 {
		t.Fatalf("wrong indexed events %+v, pages=%d, err=%v", rows, pages, err)
	}
	badReceipt = true
	if _, err = c.tronRange(t.Context(), owner, 1000, 2000); err == nil {
		t.Fatal("wrong receipt trusted")
	}
	badReceipt = false
	badPage = true
	if _, err = c.tronRange(t.Context(), owner, 1000, 2000); err == nil {
		t.Fatal("malformed page treated as empty history")
	}
}
