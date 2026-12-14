package wallet

import (
	"encoding/json"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

func TestIncomingHistoryRestoresAccountsDuringIndexOutage(t *testing.T) {
	const initialHead int64 = 90_030_000
	var head, indexReads atomic.Int64
	head.Store(initialHead)
	first := common.HexToAddress("0x9858EfFD232B4033E47d90003D41EC34EcaEda94") // publicWords account 1
	sender := common.HexToAddress("0x1234")
	chainNetworks := []Network{networks[6], networks[7]}
	hash := func(n Network, h int64) string { return fmt.Sprintf("0x%032x%032x", n.ChainID, h) }
	unit := map[string]string{"bsc": "0.000000000001", "polygon": "1"}
	events := []struct{ height, index int64 }{
		{initialHead - 1, 3}, {initialHead - 1, 8}, {initialHead - 20_001, 2}, {initialHead + 1, 12},
	}
	mgr, _, endpoint := fixtureClient(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.Host, "history.wallet.invalid") {
			indexReads.Add(1)
			http.Error(w, "SQD unavailable", 529)
			return
		}
		i := slices.IndexFunc(chainNetworks, func(n Network) bool { return r.URL.Path == "/"+n.ID })
		if i < 0 {
			t.Errorf("unexpected RPC endpoint %s", r.URL.Path)
			return
		}
		n := chainNetworks[i]
		var q struct {
			Method string
			Params []json.RawMessage
		}
		if err := json.NewDecoder(r.Body).Decode(&q); err != nil {
			t.Error(err)
			return
		}
		var result any
		switch q.Method {
		case "eth_chainId":
			result = fmt.Sprintf("0x%x", n.ChainID)
		case "eth_getBalance":
			result = "0x0"
		case "eth_call":
			result = fmt.Sprintf("0x%064x", 0)
		case "eth_getBlockByNumber":
			var block string
			if err := json.Unmarshal(q.Params[0], &block); err != nil {
				t.Error(err)
				return
			}
			if block == "finalized" {
				block = fmt.Sprintf("0x%x", head.Load())
			}
			result = map[string]string{"number": block, "timestamp": block}
		case "eth_getLogs":
			var filter struct {
				FromBlock, ToBlock hexutil.Uint64
				Address            string
				Topics             []*string
			}
			if err := json.Unmarshal(q.Params[0], &filter); err != nil || len(filter.Topics) != 3 || filter.Topics[0] == nil || *filter.Topics[0] != "0x"+transferTopic || filter.Topics[1] != nil || filter.Topics[2] == nil || !strings.EqualFold(filter.Address, n.Assets[1].Contract) {
				t.Errorf("incorrect deposit filter: %s", q.Params[0])
				return
			}
			logs := []any{}
			if *filter.Topics[2] == common.BytesToHash(first.Bytes()).Hex() {
				for _, event := range events {
					if event.height < int64(filter.FromBlock) || event.height > int64(filter.ToBlock) {
						continue
					}
					logs = append(logs, map[string]any{
						"address": filter.Address, "transactionHash": hash(n, event.height), "data": fmt.Sprintf("0x%064x", 1_000_000),
						"blockNumber": fmt.Sprintf("0x%x", event.height), "logIndex": fmt.Sprintf("0x%x", event.index),
						"topics": []string{*filter.Topics[0], common.BytesToHash(sender.Bytes()).Hex(), *filter.Topics[2]},
					})
				}
			}
			result = logs
		default:
			t.Errorf("unexpected RPC method %s", q.Method)
			return
		}
		emit(w, map[string]any{"result": result})
	}))
	for i := range chainNetworks {
		n := &chainNetworks[i]
		n.rpc, n.indexer = endpoint.rpc+"/"+n.ID, endpoint.indexer
	}
	dir := t.TempDir()
	s := NewSession(dir, bridge(mgr))
	defer s.Close()
	s.catalog = chainNetworks
	v := run(t, s, Command{Action: "import", Words: publicWords, Name: "Incoming history", Password: testPassword}).(View)
	id := v.Open.ID
	run(t, s, Command{Action: "bind", RouteID: "test-route"})
	waitRoute(t, s.link)
	if v.Addresses.EVM != first.Hex() {
		t.Fatal("fixture address no longer matches the first derived account")
	}
	seed := Activity{Hash: "local", Asset: "native", To: first.Hex(), Amount: "4", State: "confirmed", At: 1000}
	if err := s.vault.change(func(d *accountState) {
		for _, n := range chainNetworks {
			a := n.Assets[1]
			legacy := Activity{Hash: hash(n, initialHead-1), From: sender.Hex(), To: first.Hex(), Amount: unit[n.ID], Asset: a.key(), At: 1, State: "confirmed"}
			d.Cache[n.ID] = Snapshot{Through: initialHead, HistoryStart: 1, HistoryComplete: true,
				History: []Activity{seed, legacy}, Quiet: map[string]int64{"native": initialHead, a.key(): initialHead}}
		}
	}); err != nil {
		t.Fatal(err)
	}
	saved := map[string]Snapshot{}
	for _, n := range chainNetworks {
		head.Store(initialHead)
		run(t, s, Command{Action: "network", Network: n.ID})
		run(t, s, Command{Action: "sync", Network: n.ID}) // shares scanWork.read and saveScan with the background monitor
		recent := run(t, s, Command{Action: "view"}).(View).Snapshot
		if recent.IncomingThrough != initialHead || len(recent.History) != 3 || !slices.Contains(recent.History, seed) {
			t.Fatalf("%s first sweep lost local history or identical logs: %+v", n.ID, recent)
		}
		head.Store(initialHead + 1)
		older := Command{Action: "older-history", ID: id, Number: 1, Network: n.ID}
		var history Snapshot
		for range 3 {
			history = run(t, s, older).(View).Snapshot
			if history.IncomingStart <= initialHead-20_001 {
				break
			}
		}
		if history.IncomingThrough != initialHead+1 || len(history.History) != 5 || !slices.Contains(history.History, seed) {
			t.Fatalf("%s reverse scan lost an old or new deposit: %+v", n.ID, history)
		}
		for _, event := range events {
			if !slices.ContainsFunc(history.History, func(r Activity) bool {
				return r.Height == event.height && r.Hash == hash(n, event.height) && r.Event == strconv.FormatInt(event.index, 10) && r.Amount == unit[n.ID] && r.Asset == n.Assets[1].key() && r.To == first.Hex()
			}) {
				t.Fatalf("%s missing event %+v: %+v", n.ID, event, history.History)
			}
		}
		replayed := run(t, s, older).(View)
		if replayed.OlderAdded != 0 || !slices.Equal(replayed.Snapshot.History, history.History) {
			t.Fatalf("%s repeated scan duplicated deposits", n.ID)
		}
		saved[n.ID] = replayed.Snapshot
	}
	if indexReads.Load() == 0 {
		t.Fatal("fixture never exercised the SQD outage")
	}
	run(t, s, Command{Action: "add-account"})
	for _, n := range chainNetworks {
		run(t, s, Command{Action: "network", Network: n.ID})
		second := run(t, s, Command{Action: "older-history", ID: id, Number: 2, Network: n.ID}).(View)
		if len(second.Snapshot.History) != 0 || second.Snapshot.IncomingThrough != head.Load() || second.Addresses.EVM == first.Hex() {
			t.Fatalf("second account did not scan independently: %+v", second.Snapshot)
		}
	}
	run(t, s, Command{Action: "lock"})
	offline := NewSession(dir, nil)
	defer offline.Close()
	run(t, offline, Command{Action: "unlock", ID: id, Password: testPassword})
	run(t, offline, Command{Action: "select-account", Number: 1})
	for _, n := range chainNetworks {
		got := run(t, offline, Command{Action: "network", Network: n.ID}).(View).Snapshot
		want := saved[n.ID]
		if !slices.Equal(got.History, want.History) || got.IncomingThrough != want.IncomingThrough || got.IncomingStart != want.IncomingStart {
			t.Fatalf("%s offline reopen lost the merged history or its scan bounds", n.ID)
		}
	}
}
