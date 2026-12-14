package wallet

import (
	"encoding/hex"
	"errors"
	"strings"
)

// Explorer hosts are independent of the wallet's RPC API and credentials.
var transactionExplorerHosts = map[string]string{
	"ethereum":     "etherscan.io",
	"sepolia":      "sepolia.etherscan.io",
	"base":         "basescan.org",
	"base-sepolia": "sepolia.basescan.org",
	"bsc":          "bscscan.com",
	"polygon":      "polygonscan.com",
	"tron":         "tronscan.org",
	"nile":         "nile.tronscan.org",
}

func (n Network) hasTransactionExplorer() bool { return transactionExplorerHosts[n.ID] != "" }

func (n Network) explorerURL(hash string) (string, error) {
	host := transactionExplorerHosts[n.ID]
	if host == "" {
		return "", errors.New("此网络尚未配置区块浏览器")
	}
	digits := hash
	if !n.Tron {
		if len(hash) != 66 || !strings.EqualFold(hash[:2], "0x") {
			return "", errors.New("EVM 交易哈希格式无效")
		}
		digits = hash[2:]
	}
	if len(digits) != 64 {
		return "", errors.New("交易哈希长度无效")
	}
	if _, err := hex.DecodeString(digits); err != nil {
		return "", errors.New("交易哈希包含无效字符")
	}
	digits = strings.ToLower(digits)
	if n.Tron {
		return "https://" + host + "/transaction/" + digits + "/overview", nil
	}
	return "https://" + host + "/tx/0x" + digits, nil
}

// Called with s.mu held. Reject detail clicks queued before an account or
// network switch and permit only records in this account's scoped ledger.
func (s *Session) transactionExplorerURL(q Command) (string, error) {
	v := s.vault
	if v.journal == nil || v.account.ID != q.ID || v.data.Active+1 != q.Number || s.network.ID != q.Network {
		return "", errors.New("钱包、账户或网络已切换，请重新选择交易")
	}
	url, err := s.network.explorerURL(q.Hash)
	if err != nil {
		return "", err
	}
	for _, row := range v.data.Cache[v.data.cacheKey(q.Network)].History {
		if strings.EqualFold(row.Hash, q.Hash) {
			return url, nil
		}
	}
	for _, p := range v.data.Payments {
		if p.Network == q.Network && p.AccountIndex == v.data.Active && strings.EqualFold(p.Hash, q.Hash) {
			return url, nil
		}
	}
	return "", errors.New("当前账户的交易记录中没有这笔交易")
}
