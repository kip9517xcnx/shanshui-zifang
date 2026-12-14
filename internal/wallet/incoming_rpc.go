package wallet

import (
	"context"
	"errors"
	"math"
	"strconv"
	"strings"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

// The public archive uses the wallet's bound transport with its own RPC
// destination and authorization settings. Confirm the range on that endpoint.
func (c node) polygonArchiveRange(ctx context.Context, owner string, asset Asset, start, end int64) ([]Activity, error) {
	if c.ID != "polygon" || c.ChainID != 137 || c.Tron {
		return nil, errors.New("归档入账查询仅适用于 Polygon PoS 主网")
	}
	if !common.IsHexAddress(owner) || !common.IsHexAddress(asset.Contract) || start < 0 || end < start {
		return nil, errors.New("Polygon 归档入账查询的地址或区块范围无效")
	}
	if _, err := c.asset(asset.key()); err != nil {
		return nil, err
	}
	c.rpc = "https://polygon.gateway.tenderly.co"
	c.api = apiEndpoints{}
	if err := c.verify(ctx); err != nil {
		return nil, err
	}
	var finalized struct{ Number *hexutil.Uint64 }
	if err := c.rpcCall(ctx, "eth_getBlockByNumber", []any{"finalized", false}, &finalized); err != nil {
		return nil, err
	}
	if finalized.Number == nil || *finalized.Number == 0 || *finalized.Number > math.MaxInt64 || int64(*finalized.Number) < end {
		return nil, errors.New("Polygon 归档节点尚未提供覆盖此区间的确认高度")
	}
	return c.incomingTokenRange(ctx, owner, asset, start, end)
}

// Query finalized Transfer events by recipient, including transfers initiated
// by a contract or a third party. A malformed response leaves the range open.
func (c node) incomingTokenRange(ctx context.Context, owner string, asset Asset, start, end int64) ([]Activity, error) {
	if c.Tron || !common.IsHexAddress(owner) || !common.IsHexAddress(asset.Contract) || start < 0 || end < start {
		return nil, errors.New("代币入账查询的网络、地址或区块范围无效")
	}
	account := common.HexToAddress(owner)
	recipientTopic := common.BytesToHash(account.Bytes()).Hex()
	filter := map[string]any{
		"fromBlock": hexutil.EncodeUint64(uint64(start)), "toBlock": hexutil.EncodeUint64(uint64(end)),
		"address": asset.Contract, "topics": []any{"0x" + transferTopic, nil, recipientTopic},
	}
	var logs []struct {
		chainLog
		BlockNumber, LogIndex *hexutil.Uint64
		TransactionHash       *common.Hash
		Removed               bool
	}
	if err := c.rpcCall(ctx, "eth_getLogs", []any{filter}, &logs); err != nil {
		return nil, err
	}
	if logs == nil {
		return nil, errors.New("节点未返回代币入账日志列表")
	}
	var rows []Activity
	times := make(map[int64]int64)
	for _, log := range logs {
		if log.Removed || log.TransactionHash == nil || log.BlockNumber == nil || log.LogIndex == nil || *log.LogIndex > math.MaxInt ||
			uint64(*log.BlockNumber) < uint64(start) || uint64(*log.BlockNumber) > uint64(end) {
			return nil, errors.New("节点返回的代币入账日志缺少有效交易或区块位置")
		}
		if !strings.EqualFold(log.Address, asset.Contract) || len(log.Topics) != 3 || !strings.EqualFold(log.Topics[0], "0x"+transferTopic) ||
			!strings.EqualFold(log.Topics[2], recipientTopic) || !strings.HasPrefix(strings.ToLower(log.Topics[1]), "0x000000000000000000000000") {
			return nil, errors.New("代币入账日志与查询的合约或地址不符")
		}
		height := int64(*log.BlockNumber)
		row, ok := decodedEvent(c.Network, account.Hex(), log.TransactionHash.Hex(), 0, height, int(*log.LogIndex), asset.Contract, log.Topics, log.Data)
		if !ok {
			return nil, errors.New("无法解码代币入账日志")
		}
		at, ok := times[height]
		if !ok {
			var block struct{ Number, Timestamp *hexutil.Uint64 }
			if err := c.rpcCall(ctx, "eth_getBlockByNumber", []any{log.BlockNumber.String(), false}, &block); err != nil {
				return nil, err
			}
			if block.Number == nil || *block.Number != *log.BlockNumber || block.Timestamp == nil || *block.Timestamp == 0 || *block.Timestamp > math.MaxInt64/1000 {
				return nil, errors.New("节点返回的代币入账区块或时间无效，高度 " + strconv.FormatInt(height, 10))
			}
			at = int64(*block.Timestamp) * 1000
			times[height] = at
		}
		row.At = at
		rows = append(rows, row)
	}
	return rows, nil
}
