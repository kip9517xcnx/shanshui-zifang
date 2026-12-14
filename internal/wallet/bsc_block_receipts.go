package wallet

import (
	"context"
	"errors"
	"math"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

// The BNB Chain endpoint supports block receipts even when it rejects a
// historical log filter. Filter the returned block by recipient locally.
func (c node) bscBlockDeposits(ctx context.Context, owner string, asset Asset, height int64) ([]Activity, error) {
	if height <= 0 || !common.IsHexAddress(owner) || !c.canReadBSCReceipts(asset) {
		return nil, errors.New("BSC 入账查询的网络、资产、地址或区块无效")
	}
	if archive, ok := c.publicArchive(); ok {
		c = archive
	} else {
		// The selected node is already the public BNB Chain endpoint.
		c.api = apiEndpoints{}
	}
	if err := c.verify(ctx); err != nil {
		return nil, err
	}
	tip, err := c.finalizedEVMTip(ctx)
	if err != nil {
		return nil, err
	}
	if tip.Height < height {
		return nil, errors.New("BNB Chain 节点尚未确认待查区块")
	}
	var block struct {
		Number, Timestamp *hexutil.Uint64
		Hash              *common.Hash
		Transactions      []common.Hash
	}
	if err := c.rpcCall(ctx, "eth_getBlockByNumber", []any{hexutil.EncodeUint64(uint64(height)), false}, &block); err != nil {
		return nil, err
	}
	if block.Number == nil || uint64(*block.Number) != uint64(height) || block.Hash == nil || *block.Hash == (common.Hash{}) || block.Transactions == nil ||
		block.Timestamp == nil || *block.Timestamp == 0 || *block.Timestamp > math.MaxInt64/1000 {
		return nil, errors.New("BNB Chain 区块信息缺失或高度不符")
	}
	if tip.Height == height && tip.Hash != "" && common.HexToHash(tip.Hash) != *block.Hash {
		return nil, errors.New("BNB Chain 确认区块哈希不符")
	}
	var receipts []incomingReceipt
	if err := c.rpcCall(ctx, "eth_getBlockReceipts", []any{block.Hash.Hex()}, &receipts); err != nil {
		return nil, err
	}
	if receipts == nil || len(receipts) != len(block.Transactions) {
		return nil, errors.New("BNB Chain 区块回执数量不完整")
	}
	var rows []Activity
	var nextLog hexutil.Uint64
	seen := make(map[common.Hash]bool, len(receipts))
	for i, hash := range block.Transactions {
		r := &receipts[i]
		if hash == (common.Hash{}) || seen[hash] || r.TransactionIndex == nil || uint64(*r.TransactionIndex) != uint64(i) ||
			r.BlockHash == nil || *r.BlockHash != *block.Hash || r.BlockNumber == nil || *r.BlockNumber != *block.Number ||
			r.Logs == nil || r.Status == nil || *r.Status == 0 && len(r.Logs) > 0 {
			return nil, errors.New("BNB Chain 交易回执与区块位置不符")
		}
		seen[hash] = true
		for _, log := range r.Logs {
			if log.Removed || log.LogIndex == nil || *log.LogIndex != nextLog || log.TransactionIndex == nil || *log.TransactionIndex != *r.TransactionIndex ||
				log.BlockHash == nil || *log.BlockHash != *block.Hash || log.BlockNumber == nil || *log.BlockNumber != *block.Number ||
				log.TransactionHash == nil || *log.TransactionHash != hash {
				return nil, errors.New("BNB Chain 区块日志缺失或位置不符")
			}
			nextLog++
		}
		deposits, err := c.Network.receiptDeposits(owner, asset, height, hash, r)
		if err != nil {
			return nil, err
		}
		rows = append(rows, deposits...)
	}
	for i := range rows {
		rows[i].At = int64(*block.Timestamp) * 1000
	}
	return rows, nil
}
