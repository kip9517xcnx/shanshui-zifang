package wallet

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strings"

	"github.com/ethereum/go-ethereum/common/hexutil"
)

// Endpoints and authentication belong to the selected network, not to the route's HTTP client.
// The monitor also uses this resolved value; exported wallet views never include credentials.
type apiEndpoints struct{ provider, jsonRPC, solidity, key string }
type walletAPIConfig struct {
	Provider string
	Key      string `json:",omitempty"`
}
type APIChoice struct {
	ID, Name, URL, Indexer, KeyService string
	RequireKey                         bool
}
type APISettings struct {
	Selected string
	HasKey   bool
	Choices  []APIChoice
}

type apiPreset struct {
	id, name, rpc, jsonRPC, solidity, indexer, indexName, keyService string
	requireKey                                                       bool
}

const (
	gridProvider       = "trongrid"
	publicNodeProvider = "publicnode"
	tatumProvider      = "tatum"
	tatumHistory       = "https://api.tatum.io/v3/tron"
)

func apiPresets(n Network) []apiPreset {
	first := apiPreset{id: "default", rpc: n.rpc, indexer: n.indexer}
	var alternatives []apiPreset
	switch n.ID {
	case "tron":
		first.id, first.name, first.indexName, first.keyService = gridProvider, "TronGrid", "TronGrid", "TronGrid"
		alternatives = []apiPreset{
			{id: publicNodeProvider, name: "PublicNode", rpc: "https://tron-rpc.publicnode.com", jsonRPC: "https://tron-evm-rpc.publicnode.com", solidity: "https://tron-solidity-rpc.publicnode.com", indexer: n.indexer, indexName: "TronGrid", keyService: "TronGrid"},
			{id: tatumProvider, name: "Tatum", rpc: "https://tron-mainnet.gateway.tatum.io", indexer: tatumHistory, indexName: "Tatum", keyService: "Tatum", requireKey: true},
		}
	case "ethereum", "sepolia", "polygon":
		first.name = "PublicNode"
		slug := map[string]string{"ethereum": "ethereum-mainnet", "sepolia": "ethereum-sepolia", "polygon": "polygon-mainnet"}[n.ID]
		alternatives = []apiPreset{{id: tatumProvider, name: "Tatum", rpc: "https://" + slug + ".gateway.tatum.io", keyService: "Tatum"}}
	case "base", "base-sepolia":
		first.name = "Base 官方"
		alternatives = []apiPreset{{id: publicNodeProvider, name: "PublicNode", rpc: "https://" + n.ID + "-rpc.publicnode.com"}}
	case "bsc":
		first.name = "PublicNode"
		alternatives = []apiPreset{{id: "bnbchain", name: "BNB Chain 官方", rpc: "https://bsc-dataseed.bnbchain.org"}}
	default:
		return nil
	}
	if !n.Tron {
		first.indexName = "Blockscout"
		if n.historyWindow() > 0 {
			first.indexName = "SQD"
		}
		for i := range alternatives {
			alternatives[i].indexer = n.indexer
			alternatives[i].indexName = first.indexName
		}
	}
	return append([]apiPreset{first}, alternatives...)
}

func (n *Network) useAPI(p apiPreset, key string) {
	n.rpc, n.indexer = p.rpc, p.indexer
	n.api = apiEndpoints{provider: p.id, jsonRPC: p.jsonRPC, solidity: p.solidity, key: key}
}
func (n Network) authorizeAPI(r *http.Request) {
	if n.api.key == "" || r.URL.Scheme != "https" {
		return
	}
	switch n.api.provider {
	case gridProvider, publicNodeProvider:
		if r.URL.Host == "api.trongrid.io" {
			r.Header.Set("TRON-PRO-API-KEY", n.api.key)
		}
	case tatumProvider:
		endpoint, _ := url.Parse(n.rpc)
		if r.URL.Host == endpoint.Host || (n.Tron && r.URL.Host == "api.tatum.io") {
			r.Header.Set("x-api-key", n.api.key)
		}
	}
}
func (s *Session) apiSettings() *APISettings {
	for _, base := range s.catalog {
		if base.ID != s.network.ID {
			continue
		}
		ps := apiPresets(base)
		if len(ps) == 0 {
			return nil
		}
		cfg := s.vault.data.APISettings[base.ID]
		v := &APISettings{Selected: ps[0].id}
		for _, p := range ps {
			if cfg.Provider == p.id {
				v.Selected = p.id
				v.HasKey = cfg.Key != ""
			}
			v.Choices = append(v.Choices, APIChoice{p.id, p.name, p.rpc, p.indexName, p.keyService, p.requireKey})
		}
		return v
	}
	return nil
}
func (s *Session) setAPI(ctx context.Context, q Command) (View, error) {
	if q.ID != s.vault.account.ID || q.Network != s.network.ID {
		return View{}, errors.New("钱包或网络已切换，请重新打开 API 设置")
	}
	for _, base := range s.catalog {
		if base.ID != q.Network {
			continue
		}
		cfg := s.vault.data.APISettings[q.Network]
		choices := apiPresets(base)
		previousKeyService := ""
		for _, current := range choices {
			if current.id == cfg.Provider {
				previousKeyService = current.keyService
			}
		}
		for _, p := range choices {
			if p.id != q.Provider {
				continue
			}
			key := strings.TrimSpace(q.APIKey)
			if key == "" && previousKeyService == p.keyService && !q.ClearKey {
				key = cfg.Key
			}
			if p.keyService == "" {
				key = ""
			}
			if p.requireKey && key == "" {
				return View{}, errors.New("Tatum 的 TRON 交易记录接口需要个人 API Key")
			}
			if len(key) > 512 || strings.IndexFunc(key, func(r rune) bool { return r < 0x21 || r > 0x7e }) >= 0 {
				return View{}, errors.New("API Key 格式无效")
			}
			base.useAPI(p, key)
			if err := (node{base, s.client}).checkAPI(ctx); err != nil {
				return View{}, err
			}
			if err := s.vault.change(func(d *accountState) {
				if d.APISettings == nil {
					d.APISettings = map[string]walletAPIConfig{}
				}
				d.APISettings[base.ID] = walletAPIConfig{p.id, key}
			}); err != nil {
				return View{}, err
			}
			for index := range s.vault.data.Count {
				delete(s.scanIssues, accountState{Active: index}.cacheKey(q.Network))
			}
			s.useNetwork(q.Network)
			return s.view()
		}
	}
	return View{}, errors.New("请选择当前网络支持的 API 节点")
}

func (c node) checkAPI(ctx context.Context) error {
	if err := c.verify(ctx); err != nil {
		return err
	}
	if !c.Tron {
		var b struct{ Number string }
		if err := c.rpcCall(ctx, "eth_getBlockByNumber", []any{"finalized", false}, &b); err != nil {
			return err
		}
		if _, err := hexutil.DecodeUint64(b.Number); err != nil {
			return errors.New("API 节点无法提供确认区块")
		}
		return nil
	}
	head, err := c.head(ctx, true)
	if err != nil {
		return err
	}
	if _, err = c.feeParams(ctx); err != nil {
		return err
	}
	// A rejected shared TronGrid index must not prevent using a working PublicNode RPC.
	if c.api.provider == publicNodeProvider && c.api.key == "" {
		return nil
	}
	// Validate the index without disclosing the wallet address (public USDT contract, one short interval).
	_, err = c.tronRange(ctx, tronUSDT.Contract, head.Header.Raw.Timestamp, head.Header.Raw.Timestamp)
	return err
}
