package wallet

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strings"

	"github.com/ethereum/go-ethereum/common/hexutil"
)

// Through is a block height on EVM and a millisecond range boundary on TRON.
// A confirmed block ID is stored separately, never in place of either unit.
type BlockCheckpoint struct {
	Height int64
	Hash   string
	Time   int64 `json:",omitempty"` // TRON confirmed block time in milliseconds
}

type verifyCursorKey struct{}

func withCursorVerification(ctx context.Context) context.Context {
	return context.WithValue(ctx, verifyCursorKey{}, true)
}

func validBlockHash(hash string) bool {
	raw, err := hex.DecodeString(strings.TrimPrefix(hash, "0x"))
	return err == nil && len(raw) == 32
}

func (c node) evmCheckpoint(ctx context.Context, tag string) (*BlockCheckpoint, error) {
	var h *struct{ Number, Hash string }
	if err := c.rpcCall(ctx, "eth_getBlockByNumber", []any{tag, false}, &h); err != nil {
		return nil, err
	}
	if h == nil {
		return nil, archiveUnavailable{errors.New("节点未保存所请求的确认区块")}
	}
	height, err := hexutil.DecodeUint64(h.Number)
	if err != nil || int64(height) <= 0 || h.Hash != "" && !validBlockHash(h.Hash) {
		return nil, errors.New("节点未返回有效的确认区块头")
	}
	return &BlockCheckpoint{Height: int64(height), Hash: h.Hash}, nil
}

func (c node) finalizedEVMTip(ctx context.Context) (*BlockCheckpoint, error) {
	return c.evmCheckpoint(ctx, "finalized")
}

func (c node) historyTip(ctx context.Context) (int64, *BlockCheckpoint, error) {
	if c.Tron {
		b, err := c.head(ctx, true)
		if err != nil {
			return 0, nil, err
		}
		if !validBlockHash(b.ID) {
			return 0, nil, errors.New("确认节点返回了无效的 TRON 区块 ID")
		}
		tip := &BlockCheckpoint{Height: b.Header.Raw.Number, Time: b.Header.Raw.Timestamp, Hash: b.ID}
		return tip.Time, tip, nil
	}
	if c.historyWindow() > 0 {
		var h struct {
			Number int64
			Hash   string
		}
		if err := c.json(ctx, "GET", c.indexer+"/finalized-head", nil, &h); err != nil {
			return 0, nil, err
		}
		if h.Number <= 0 || h.Hash != "" && !validBlockHash(h.Hash) {
			return 0, nil, errors.New("交易索引未提供有效的确认区块头")
		}
		return h.Number, &BlockCheckpoint{Height: h.Number, Hash: h.Hash}, nil
	}
	tip, err := c.finalizedEVMTip(ctx)
	if err != nil {
		return 0, nil, err
	}
	head := tip.Height
	if c.indexer != "" {
		var index []struct{ Height int64 }
		if err := c.json(ctx, "GET", c.indexer+"/api/v2/main-page/blocks", nil, &index); err != nil {
			return 0, nil, err
		}
		if len(index) == 0 || index[0].Height <= 0 {
			return 0, nil, errors.New("交易索引尚未提供区块高度")
		}
		head = min(head, index[0].Height)
	}
	return head, tip, nil
}

func (c node) verifyMonitorCursor(ctx context.Context, saved *BlockCheckpoint) error {
	if saved == nil || ctx.Value(verifyCursorKey{}) != true {
		return nil
	}
	if saved.Height <= 0 || !validBlockHash(saved.Hash) {
		return errors.New("已保存的监控区块无效")
	}
	var hash string
	if c.Tron {
		var b tronBlock
		if err := c.post(ctx, "/walletsolidity/getblockbynum", map[string]int64{"num": saved.Height}, &b); err != nil {
			return err
		}
		if b.Header.Raw.Number == saved.Height && b.Header.Raw.Timestamp == saved.Time {
			hash = b.ID
		}
	} else {
		b, err := c.resumeEVMCheckpoint(ctx, saved, saved.Height)
		if err != nil {
			return err
		}
		if b.Height == saved.Height {
			hash = b.Hash
		}
	}
	if !strings.EqualFold(hash, saved.Hash) {
		return fmt.Errorf("节点无法核实已保存的确认区块 %d，等待重新核对", saved.Height)
	}
	return nil
}

func (c node) monitorCheckpoint(ctx context.Context, saved *BlockCheckpoint, end int64, tip *BlockCheckpoint) (*BlockCheckpoint, error) {
	if c.Tron {
		// An intermediate millisecond boundary need not be a block. Keep a
		// verified solid block as the chain identity while catching up to the tip.
		if tip.Time > end {
			return saved, nil
		}
		if saved != nil && saved.Height == tip.Height && !strings.EqualFold(saved.Hash, tip.Hash) {
			return nil, errors.New("确认区块 ID 与波场监控记录不一致")
		}
		return tip, nil
	}
	if saved != nil && saved.Height == end {
		if tip.Height == end && tip.Hash != "" && !strings.EqualFold(saved.Hash, tip.Hash) {
			return nil, errors.New("确认区块哈希与监控记录不一致")
		}
		return saved, nil
	}
	if tip.Hash == "" && saved == nil {
		return nil, nil
	} // height-only legacy index
	if end != tip.Height {
		var err error
		tip, err = c.resumeEVMCheckpoint(ctx, saved, end)
		if err != nil {
			return nil, err
		}
	}
	if tip.Height != end || !validBlockHash(tip.Hash) {
		return nil, errors.New("节点未提供监控位置对应的区块哈希")
	}
	return tip, nil
}
