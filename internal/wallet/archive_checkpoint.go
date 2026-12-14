package wallet

import (
	"context"
	"errors"
	"net/http"
	"strings"

	"github.com/ethereum/go-ethereum/common/hexutil"
)

// A hard refusal or an explicitly pruned/missing historical response is
// different from a block hash, malformed block, timeout or rate limit.
type archiveUnavailable struct{ error }

func archiveReadError(status int, err error) error {
	if status == http.StatusForbidden || status == http.StatusUnauthorized {
		return archiveUnavailable{err}
	}
	return err
}

func isPrunedBlockMessage(message string) bool {
	m := strings.ToLower(message)
	for _, marker := range []string{"archive", "pruned", "historical data", "historical block", "header not found", "block not found"} {
		if strings.Contains(m, marker) {
			return true
		}
	}
	return false
}

// Archive nodes share only the bound route and public network identity.
func (c node) publicArchive() (node, bool) {
	var rpc string
	switch {
	case !c.Tron && c.ID == "bsc" && c.ChainID == 56:
		rpc = "https://bsc-dataseed.bnbchain.org"
	case !c.Tron && c.ID == "polygon" && c.ChainID == 137:
		rpc = "https://polygon.drpc.org"
	default:
		return node{}, false
	}
	if c.rpc == rpc && c.api.jsonRPC == "" {
		return node{}, false
	}
	c.rpc, c.api = rpc, apiEndpoints{}
	return c, true
}

// For a pruned RPC, the archive must agree on the previously committed hash
// before it can attest to a later checkpoint in the same catch-up batch.
func (c node) resumeEVMCheckpoint(ctx context.Context, saved *BlockCheckpoint, height int64) (*BlockCheckpoint, error) {
	tag := hexutil.EncodeUint64(uint64(height))
	block, err := c.evmCheckpoint(ctx, tag)
	var pruned archiveUnavailable
	if err == nil || saved == nil || !validBlockHash(saved.Hash) || !errors.As(err, &pruned) || ctx.Err() != nil {
		return block, err
	}
	archive, ok := c.publicArchive()
	if !ok {
		return nil, err
	}
	if err := archive.verify(ctx); err != nil {
		return nil, err
	}
	anchor, err := archive.evmCheckpoint(ctx, hexutil.EncodeUint64(uint64(saved.Height)))
	if err != nil {
		return nil, err
	}
	if anchor.Height != saved.Height || !strings.EqualFold(anchor.Hash, saved.Hash) {
		return nil, errors.New("归档节点无法核实已保存的确认区块，请稍后重试")
	}
	if height == saved.Height {
		return anchor, nil
	}
	return archive.evmCheckpoint(ctx, tag)
}
