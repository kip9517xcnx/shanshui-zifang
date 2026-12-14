package wallet

import (
	"slices"
	"strings"
	"testing"
)

func TestMergeHistoryUpgradesLegacyDepositOnce(t *testing.T) {
	legacy := Activity{
		Hash: "0xABCD", Asset: "0x" + strings.Repeat("Ab", 20), Amount: "2",
		From: "0x" + strings.Repeat("Bc", 20), To: "0x" + strings.Repeat("Cd", 20),
		At: 100, State: "confirmed",
	}
	indexed := func(event string) Activity {
		r := legacy
		r.Hash, r.Asset = strings.ToLower(r.Hash), strings.ToLower(r.Asset)
		r.From, r.To, r.Event = strings.ToLower(r.From), strings.ToLower(r.To), event
		return r
	}
	other := legacy
	other.Amount = "3"
	previous := []Activity{legacy, indexed("1"), other}
	// The source replays a known log before returning two more identical
	// transfers in the same transaction. Exactly one upgrades the old row.
	rows := []Activity{indexed("1"), indexed("2"), indexed("3"), indexed("2")}
	merged, added := mergeHistory(previous, rows)
	if len(merged) != 4 || !slices.Equal(added, []Activity{indexed("3")}) {
		t.Fatalf("merged=%+v, additions=%+v", merged, added)
	}
	for _, replay := range [][]Activity{rows, {legacy, other}, merged} {
		again, added := mergeHistory(merged, replay)
		if !slices.Equal(again, merged) || len(added) != 0 {
			t.Fatalf("replay changed history: merged=%+v, additions=%+v", again, added)
		}
	}
	moreLegacy := other
	moreLegacy.Amount = "4"
	merged, added = mergeHistory([]Activity{other}, []Activity{moreLegacy, moreLegacy})
	if len(merged) != 2 || !slices.Equal(added, []Activity{moreLegacy}) {
		t.Fatalf("distinct unindexed records: merged=%+v, additions=%+v", merged, added)
	}
}

func TestMergeHistoryPreservesTRONCaseAndNativeEvents(t *testing.T) {
	first := Activity{Hash: "abc", Asset: "TToken", From: "TSender", To: "TOwner", Amount: "1"}
	second := first
	second.To, second.Event = "Towner", "1"
	merged, added := mergeHistory([]Activity{first}, []Activity{second})
	if len(merged) != 2 || !slices.Equal(added, []Activity{second}) {
		t.Fatalf("distinct TRON addresses merged: %+v, %+v", merged, added)
	}
	first.Asset, second.Asset, second.To = "native", "native", first.To
	merged, added = mergeHistory([]Activity{first}, []Activity{second})
	if len(merged) != 2 || !slices.Equal(added, []Activity{second}) {
		t.Fatalf("native primary transfer and indexed sibling: %+v, %+v", merged, added)
	}
}

func TestDecodedEventMatchesActiveAddress(t *testing.T) {
	from, to := strings.Repeat("ab", 20), strings.Repeat("cd", 20)
	topics := []string{transferTopic, strings.Repeat("0", 24) + from, strings.Repeat("0", 24) + to}
	data := strings.Repeat("0", 63) + "1"
	contract := "0x" + strings.Repeat("ef", 20)
	n := Network{Assets: []Asset{{Contract: contract}}}
	decode := func(owner string) bool {
		_, ok := decodedEvent(n, owner, "hash", 0, 1, 0, contract, topics, data)
		return ok
	}
	contract = strings.ToUpper(contract)
	topics[0] = "0X" + strings.ToUpper(transferTopic)
	topics[2] = "0X" + strings.ToUpper(topics[2])
	data = "0X" + data
	if !decode("0x"+to) || !decode("0x"+strings.ToUpper(from)) || decode(contract) {
		t.Fatal("EVM transfer did not match sender and recipient case-insensitively")
	}
	topics[0] = approvalTopic
	if decode("0x"+to) || !decode("0x"+from) {
		t.Fatal("approval must belong to the token owner")
	}
	topics[0] = transferTopic
	contract = tronBase58("41" + strings.Repeat("ef", 20))
	n.Tron, n.Assets[0].Contract = true, contract
	owner := tronBase58("41" + to)
	if !decode(owner) || decode(strings.ToLower(owner)) {
		t.Fatal("TRON transfer recipient must match the base58 address exactly")
	}
}
