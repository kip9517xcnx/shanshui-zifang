package wallet

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"math"
	"math/big"
	"strings"

	"github.com/ethereum/go-ethereum/common"
)

// The public SQD feed serves filtered NDJSON up to a finalized block.
// Check its watermark so an interrupted stream never replaces cached history.
func (c node) sqdHead(ctx context.Context) (int64, error) {
	var head struct{ Number int64 }
	if err := c.json(ctx, "GET", c.indexer+"/finalized-head", nil, &head); err != nil {
		return 0, err
	}
	if head.Number <= 0 {
		return 0, errors.New("索引高度无效")
	}
	return head.Number, nil
}
func (c node) sqdRange(ctx context.Context, owner string, start, end int64) ([]Activity, error) {
	return c.sqdActivities(ctx, owner, start, end, nil)
}

// The caller caps end at the finalized head. A single response may cover
// only part of this range; its last decoded block is the inclusive watermark.
func (c node) incomingArchivePage(ctx context.Context, owner string, asset Asset, from, end int64) ([]Activity, int64, error) {
	if c.indexer == "" || c.historyWindow() == 0 || !common.IsHexAddress(owner) || !common.IsHexAddress(asset.Contract) || from < 1 || end < from {
		return nil, 0, errors.New("稳定币历史入账查询的网络、地址或区块范围无效")
	}
	return c.sqdPage(ctx, owner, from, end, &asset)
}

type incomingRangeMode int

const (
	incomingBaseline incomingRangeMode = iota // The reverse scan will verify an empty first window.
	incomingForward                           // Commit a contiguous prefix when the archive lags.
	incomingReverse                           // A reverse step needs the entire requested range.
	incomingPrefix                            // A single archive page can stop at its own watermark.
)

// Some RPCs restrict historical eth_getLogs even for one exact contract.
// Only use a fallback range once SQD has finalized its last requested block.
func (c node) historicalIncomingRange(ctx context.Context, owner string, asset Asset, start, end int64) ([]Activity, error) {
	rows, _, err := c.readIncomingRange(ctx, owner, asset, start, end, incomingReverse)
	return rows, err
}

// PublicNode on BSC can return HTTP 200 with an empty log list for archived
// blocks that contain transfers. Treat that answer as provisional until the
// finalized index covers the whole range, including the last block.
func (c node) verifyEmptyDeposits(asset Asset) bool {
	return c.rpc == bscPublicRPC && c.canReadBSCReceipts(asset)
}

func (c node) canReadBSCReceipts(asset Asset) bool {
	return c.ID == "bsc" && c.ChainID == 56 && !c.Tron && asset.key() == bscUSDT.key()
}

func (c node) readIncomingRange(ctx context.Context, owner string, asset Asset, start, end int64, mode incomingRangeMode) ([]Activity, int64, error) {
	rows, rpcErr := c.incomingTokenRange(ctx, owner, asset, start, end)
	if rpcErr == nil {
		if len(rows) != 0 || mode == incomingBaseline || !c.verifyEmptyDeposits(asset) {
			return rows, end, nil
		}
		rpcErr = errors.New("BSC 入账日志为空，正在等待归档确认")
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if c.indexer == "" || c.historyWindow() == 0 || c.Tron || !common.IsHexAddress(owner) || !common.IsHexAddress(asset.Contract) || start < 0 || end < start {
		return nil, 0, rpcErr
	}
	rows, last, err := c.indexedDepositRange(ctx, owner, asset, start, end, mode)
	if err != nil {
		return nil, 0, errors.Join(rpcErr, err)
	}
	return rows, last, nil
}

func (c node) indexedDepositRange(ctx context.Context, owner string, asset Asset, start, end int64, mode incomingRangeMode) ([]Activity, int64, error) {
	head, err := c.sqdHead(ctx)
	var rows []Activity
	last := end
	if err == nil {
		if mode == incomingForward || mode == incomingPrefix {
			last = min(head, end)
		}
		if last < start || head < last {
			return nil, 0, errors.New("交易索引尚未确认此入账区间")
		}
		if mode == incomingPrefix {
			rows, last, err = c.incomingArchivePage(ctx, owner, asset, start, last)
		} else {
			rows, err = c.sqdActivities(ctx, owner, start, last, &asset)
		}
	}
	// Limit full-block reads to a single outstanding block. A long history
	// must never fan out into one archive request per block.
	if start == end && errors.Is(err, errServiceOverloaded) && c.canReadBSCReceipts(asset) && ctx.Err() == nil {
		rows, err = c.bscBlockDeposits(ctx, owner, asset, start)
		last = start
	}
	if err != nil {
		return nil, 0, err
	}
	return rows, last, nil
}

func (c node) sqdActivities(ctx context.Context, owner string, start, end int64, incoming *Asset) ([]Activity, error) {
	var rows []Activity
	for from := start; from <= end; {
		to := end
		if incoming == nil && end-from >= 5000 {
			to = from + 4999
		}
		page, last, err := c.sqdPage(ctx, owner, from, to, incoming)
		if err != nil {
			return nil, err
		}
		rows = append(rows, page...)
		if last == end {
			break
		}
		from = last + 1
	}
	return rows, nil
}

func (c node) sqdPage(ctx context.Context, owner string, from, to int64, incoming *Asset) ([]Activity, int64, error) {
	return c.sqdAccountPage(ctx, owner, from, to, incoming, incoming == nil)
}

func (c node) sqdAccountPage(ctx context.Context, owner string, from, to int64, incoming *Asset, includeNative bool) ([]Activity, int64, error) {
	account := strings.ToLower(common.HexToAddress(owner).Hex())
	topicOwner := "0x" + strings.Repeat("0", 24) + account[2:]
	const transfer = "0x" + transferTopic
	assets := map[string]Asset{}
	var contracts []string
	tracked := c.Assets[1:]
	if incoming != nil {
		tracked = []Asset{*incoming}
	}
	for _, a := range tracked {
		key := strings.ToLower(a.Contract)
		assets[key] = a
		contracts = append(contracts, key)
	}
	fields := map[string]any{
		"block": map[string]bool{"number": true, "timestamp": true},
		"log":   map[string]bool{"logIndex": true, "transactionHash": true, "address": true, "topics": true, "data": true},
	}
	filter := map[string]any{"type": "evm", "fields": fields, "fromBlock": from, "toBlock": to}
	if includeNative {
		fields["transaction"] = map[string]bool{"hash": true, "from": true, "to": true, "value": true, "status": true}
		filter["transactions"] = []any{map[string]any{"from": []string{account}}, map[string]any{"to": []string{account}}}
	}
	if len(contracts) > 0 {
		logs := []any{map[string]any{"address": contracts, "topic0": []string{transfer}, "topic2": []string{topicOwner}}}
		if incoming == nil {
			logs = append(logs, map[string]any{"address": contracts, "topic0": []string{transfer, "0x" + approvalTopic}, "topic1": []string{topicOwner}})
		}
		filter["logs"] = logs
	}
	var rows []Activity
	last := from - 1
	err := c.read(ctx, "POST", c.indexer+"/stream", filter, func(r io.Reader) error {
		dec := json.NewDecoder(r)
		for {
			var block struct {
				Header       struct{ Number, Timestamp int64 }
				Transactions []struct {
					Hash, From, To, Value string
					Status                *int
				}
				Logs []struct {
					LogIndex                       *int
					TransactionHash, Address, Data string
					Topics                         []string
				}
			}
			err := dec.Decode(&block)
			if err == io.EOF {
				return nil
			}
			if err != nil {
				return err
			}
			if block.Header.Number <= last || block.Header.Number > to {
				return errors.New("区块序号异常")
			}
			last = block.Header.Number
			if len(block.Logs)+len(block.Transactions) > 0 && (block.Header.Timestamp <= 0 || block.Header.Timestamp > math.MaxInt64/1000) {
				return errors.New("交易索引缺少有效的区块时间")
			}
			at := block.Header.Timestamp * 1000
			if !includeNative && len(block.Transactions) > 0 {
				return errors.New("入账索引返回了未请求的交易")
			}
			for _, tx := range block.Transactions {
				if !strings.EqualFold(tx.From, owner) && !strings.EqualFold(tx.To, owner) {
					continue
				}
				v, ok := new(big.Int).SetString(tx.Value, 0)
				if !ok || v.Sign() < 0 || v.BitLen() > 256 || !validBlockHash(tx.Hash) {
					return errors.New("交易索引返回了无效金额或交易哈希")
				}
				if v.Sign() == 0 {
					continue
				}
				state := "confirmed"
				if tx.Status == nil || *tx.Status != 0 && *tx.Status != 1 {
					return errors.New("交易索引缺少交易状态")
				}
				if *tx.Status == 0 {
					state = "failed"
				}
				rows = append(rows, Activity{tx.Hash, tx.From, tx.To, display(v, c.native().Decimals), c.native().key(), state, at, block.Header.Number, "", ""})
			}
			for _, log := range block.Logs {
				if incoming == nil {
					match, err := c.trackedEVMEvent(owner, log.Address, log.Topics, log.Data)
					if err != nil {
						return err
					}
					if !match {
						continue
					}
				}
				a, ok := assets[strings.ToLower(log.Address)]
				if incoming != nil {
					var hash common.Hash
					if !ok || log.LogIndex == nil || *log.LogIndex < 0 || hash.UnmarshalText([]byte(log.TransactionHash)) != nil ||
						block.Header.Timestamp <= 0 || block.Header.Timestamp > math.MaxInt64/1000 || len(log.Topics) != 3 ||
						!strings.EqualFold(log.Topics[0], transfer) || !strings.EqualFold(log.Topics[2], topicOwner) ||
						!strings.HasPrefix(strings.ToLower(log.Topics[1]), "0x000000000000000000000000") {
						return errors.New("入账索引返回了无效日志")
					}
				}
				if !ok {
					continue
				}
				if log.LogIndex == nil || *log.LogIndex < 0 || !validBlockHash(log.TransactionHash) {
					return errors.New("交易索引缺少有效的日志位置")
				}
				if row, valid := decodedEvent(c.Network, account, log.TransactionHash, at, block.Header.Number, *log.LogIndex, a.Contract, log.Topics, log.Data); valid {
					rows = append(rows, row)
				} else {
					return errors.New("入账索引返回了无效转账数据")
				}
			}
		}
	})
	if err != nil {
		return nil, 0, err
	}
	if err := ctx.Err(); err != nil {
		return nil, 0, err
	}
	if last < from {
		return nil, 0, errors.New("交易记录读取中断，请刷新")
	}
	return rows, last, nil
}
