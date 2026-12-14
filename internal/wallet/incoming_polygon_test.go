package wallet

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"
)

func TestPolygonArchiveRange(t *testing.T) {
	for _, mode := range []string{"deposit", "custom network", "wrong catalog chain", "RPC chain mismatch", "finalized unsupported", "finalized absent", "index lag", "invalid log", "wrong block"} {
		t.Run(mode, func(t *testing.T) {
			n := networks[7]
			n.rpc = "https://configured.wallet.invalid"
			n.api = apiEndpoints{provider: tatumProvider, jsonRPC: "https://other.wallet.invalid", key: "fixture"}
			if mode == "custom network" {
				n.ID = "evm-137"
			}
			if mode == "wrong catalog chain" {
				n.ChainID = 56
			}
			var methods []string
			c := node{n, &http.Client{Transport: testAPITransport(func(r *http.Request) (*http.Response, error) {
				if r.URL.String() != "https://polygon.gateway.tenderly.co" || r.Header.Get("x-api-key") != "" || r.Header.Get("Authorization") != "" {
					t.Fatal("wrong archive destination or credentials", r.URL)
				}
				var q struct {
					Method string
					Params []any
				}
				if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
					return nil, err
				}
				methods = append(methods, q.Method)
				var result any
				switch q.Method {
				case "eth_chainId":
					result = "0x89"
					if mode == "RPC chain mismatch" {
						result = "0x38"
					}
				case "eth_getBlockByNumber":
					switch {
					case reflect.DeepEqual(q.Params, []any{"finalized", false}):
						result = map[string]string{"number": "0x11"}
						switch mode {
						case "finalized unsupported":
							return apiReply(map[string]any{"error": map[string]int{"code": -32602}}, 200), nil
						case "finalized absent":
							result = nil
						case "index lag":
							result = map[string]string{"number": "0x10"}
						}
					case reflect.DeepEqual(q.Params, []any{"0x10", false}):
						result = map[string]string{"number": "0x10", "timestamp": "0x40"}
						if mode == "wrong block" {
							result = map[string]string{"number": "0x11", "timestamp": "0x40"}
						}
					default:
						t.Fatal("unexpected block request", q.Params)
					}
				case "eth_getLogs":
					log := incomingTestLog(polygonUSDT0)
					if mode == "invalid log" {
						log["address"] = bscUSDT.Contract
					}
					result = []any{log}
				default:
					t.Fatal("unexpected method", q.Method)
				}
				return apiReply(map[string]any{"result": result}, 200), nil
			})}}
			rows, err := c.polygonArchiveRange(t.Context(), incomingTestOwner, polygonUSDT0, 1, 17)
			if mode == "deposit" {
				if err != nil || len(rows) != 1 || rows[0].Height != 16 || rows[0].At != 64000 || rows[0].Amount != "1" || rows[0].State != "confirmed" {
					t.Fatalf("unexpected Polygon archive result %+v, %v", rows, err)
				}
			} else if err == nil || len(rows) != 0 {
				t.Fatalf("accepted invalid archive result %+v, %v", rows, err)
			}
			want := []string{"eth_chainId", "eth_getBlockByNumber", "eth_getLogs", "eth_getBlockByNumber"}
			switch mode {
			case "custom network", "wrong catalog chain":
				want = nil
			case "RPC chain mismatch":
				want = want[:1]
			case "finalized unsupported", "finalized absent", "index lag":
				want = want[:2]
			case "invalid log":
				want = want[:3]
			}
			if !reflect.DeepEqual(methods, want) {
				t.Fatalf("calls=%v want=%v", methods, want)
			}
		})
	}
}
