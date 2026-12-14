package wallet

import (
	"encoding/hex"
	"fmt"
	"math/big"
	"strings"
)

const transferTopic = "ddf252ad1be2c89b69c2b068fc378daa952ba7f163c4a11628f55a4df523b3ef"

type chainLog struct {
	Address, Data string
	Topics        []string
}

// A successful contract execution can still return false. Mark the payment
// confirmed only when the pinned token emitted the reviewed transfer.
func (n Network) paid(e Entry, logs []chainLog) string {
	a, err := n.asset(e.Asset)
	if err != nil {
		return "unverified"
	}
	if a.Contract == "" {
		return "confirmed"
	}
	amount, err := parseAmount(e.Amount, a.Decimals)
	if err == nil && n.hasTransferLog(a.Contract, e.From, e.To, amount, logs) {
		return "confirmed"
	}
	return "unverified"
}

func (n Network) hasTransferLog(contractAddress, sender, recipientAddress string, amount *big.Int, logs []chainLog) bool {
	_, contract, err := recipient(contractAddress, n.Tron)
	if err != nil {
		return false
	}
	_, from, err := recipient(sender, n.Tron)
	if err != nil {
		return false
	}
	_, to, err := recipient(recipientAddress, n.Tron)
	if err != nil {
		return false
	}
	clean := func(s string) string { return strings.ToLower(strings.TrimPrefix(s, "0x")) }
	for _, l := range logs {
		addr := clean(l.Address)
		if n.Tron && len(addr) == 42 {
			addr = strings.TrimPrefix(addr, "41")
		}
		if addr != hex.EncodeToString(contract) || len(l.Topics) != 3 {
			continue
		}
		if clean(l.Topics[0]) == transferTopic && clean(l.Topics[1]) == fmt.Sprintf("%064x", from) && clean(l.Topics[2]) == fmt.Sprintf("%064x", to) && clean(l.Data) == fmt.Sprintf("%064x", amount) {
			return true
		}
	}
	return false
}
