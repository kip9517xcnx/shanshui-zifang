package wallet

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

// Blockscout accepts these two position fields for the next ERC-20 page.
type polygonIndexCursor struct {
	Block *int64 `json:"block_number,omitempty"`
	Index *int64 `json:"index,omitempty"`
}

type incomingIndexCursor struct {
	Page    string        `json:"page,omitempty"`
	Pending []common.Hash `json:"pending,omitempty"`
}

func (p polygonIndexCursor) valid() bool {
	return p.Block == nil && p.Index == nil || p.Block != nil && *p.Block > 0 && p.Index != nil && *p.Index >= 0
}

// Each step discovers one address page or verifies one queued receipt. Save
// the cursor with the verified rows so a retry can resume the same hash.
func (c node) indexedIncoming(ctx context.Context, owner string, asset Asset, head int64, cursor string) ([]Activity, string, error) {
	if c.Tron || head <= 0 || !common.IsHexAddress(owner) || !common.IsHexAddress(asset.Contract) {
		return nil, "", errors.New("代币入账索引的网络、地址或确认高度无效")
	}
	var pos incomingIndexCursor
	if cursor != "" && (json.Unmarshal([]byte(cursor), &pos) != nil || len(pos.Pending) > 50 || pos.Page == "" && len(pos.Pending) == 0) {
		return nil, "", errors.New("代币入账索引分页位置无效")
	}
	if len(pos.Pending) == 0 {
		var err error
		switch c.ID {
		case "bsc":
			pos.Pending, pos.Page, err = c.bscIncomingHints(ctx, owner, asset.Contract, pos.Page)
		case "polygon":
			pos.Pending, pos.Page, err = c.polygonIncomingHints(ctx, owner, asset.Contract, pos.Page)
		default:
			return nil, "", errors.New("当前网络缺少代币入账地址索引")
		}
		if err != nil {
			return nil, cursor, err
		}
		return nil, pos.encode(), nil
	}
	rows, err := c.confirmIncomingHint(ctx, owner, asset, head, pos.Pending[0])
	if err != nil {
		return nil, cursor, err
	}
	pos.Pending = pos.Pending[1:]
	return rows, pos.encode(), nil
}

func (p incomingIndexCursor) encode() string {
	if len(p.Pending) == 0 && p.Page == "" {
		return ""
	}
	// Both fields have infallible JSON representations.
	next, _ := json.Marshal(p)
	return string(next)
}

func (c node) confirmIncomingHint(ctx context.Context, owner string, asset Asset, head int64, hash common.Hash) ([]Activity, error) {
	// A selected RPC may serve recent blocks only. For historical hints,
	// retry a rejected read once on the chain's public archive, using the
	// same bound route. No selected-provider credentials follow that change.
	source := c
	archiveActive := false
	read := func(method string, params []any, out any) error {
		var raw json.RawMessage
		err := source.rpcCall(ctx, method, params, &raw)
		if err == nil && string(raw) != "null" {
			return json.Unmarshal(raw, out)
		}
		if err == nil {
			err = errors.New("节点未保存该历史区块或交易回执")
		}
		if archiveActive || ctx.Err() != nil {
			return err
		}
		archive, ok := source.publicArchive()
		if !ok {
			return err
		}
		if err := archive.verify(ctx); err != nil {
			return err
		}
		source, archiveActive = archive, true
		return source.rpcCall(ctx, method, params, out)
	}
	var receipt incomingReceipt
	if err := read("eth_getTransactionReceipt", []any{hash.Hex()}, &receipt); err != nil {
		return nil, err
	}
	rows, err := c.Network.receiptDeposits(owner, asset, head, hash, &receipt)
	if err != nil {
		return nil, err
	}
	if len(rows) == 0 {
		return nil, nil
	}
	var block struct {
		Number, Timestamp *hexutil.Uint64
		Hash              *common.Hash
	}
	if err := read("eth_getBlockByNumber", []any{receipt.BlockNumber.String(), false}, &block); err != nil {
		return nil, err
	}
	if block.Number == nil || *block.Number != *receipt.BlockNumber || block.Hash == nil || *block.Hash != *receipt.BlockHash || block.Timestamp == nil || *block.Timestamp == 0 || *block.Timestamp > math.MaxInt64/1000 {
		return nil, errors.New("代币入账回执与链上区块不符")
	}
	for i := range rows {
		rows[i].At = int64(*block.Timestamp) * 1000
	}
	return rows, nil
}

type incomingReceipt struct {
	TransactionHash  *common.Hash
	TransactionIndex *hexutil.Uint64
	BlockHash        *common.Hash
	BlockNumber      *hexutil.Uint64
	Status           *hexutil.Uint64
	Logs             []struct {
		Address          *common.Address
		Topics           []common.Hash
		Data             string
		TransactionHash  *common.Hash
		TransactionIndex *hexutil.Uint64
		BlockHash        *common.Hash
		BlockNumber      *hexutil.Uint64
		LogIndex         *hexutil.Uint64
		Removed          bool
	}
}

func (n Network) receiptDeposits(owner string, asset Asset, head int64, hash common.Hash, receipt *incomingReceipt) ([]Activity, error) {
	account := common.HexToAddress(owner)
	recipient := common.BytesToHash(account.Bytes())
	transfer := common.HexToHash(transferTopic)
	var rows []Activity
	if receipt.TransactionHash == nil || *receipt.TransactionHash != hash || receipt.BlockNumber == nil || receipt.BlockHash == nil || receipt.Status == nil || *receipt.Status > 1 {
		return nil, errors.New("节点未返回代币入账交易的有效回执")
	}
	if *receipt.Status == 0 || uint64(*receipt.BlockNumber) > uint64(head) {
		return nil, nil
	}
	height := int64(*receipt.BlockNumber)
	if receipt.Logs == nil {
		return nil, errors.New("代币入账交易回执缺少日志列表")
	}
	for _, log := range receipt.Logs {
		if log.Address == nil || log.Topics == nil {
			return nil, errors.New("交易回执含无效日志")
		}
		if *log.Address != common.HexToAddress(asset.Contract) || len(log.Topics) == 0 || log.Topics[0] != transfer {
			continue
		}
		if len(log.Topics) != 3 {
			return nil, errors.New("代币入账回执缺少完整的转账地址")
		}
		if log.Topics[2] != recipient {
			continue
		}
		if log.Removed || log.TransactionHash == nil || *log.TransactionHash != hash || log.BlockNumber == nil || *log.BlockNumber != *receipt.BlockNumber ||
			log.BlockHash == nil || *log.BlockHash != *receipt.BlockHash || log.LogIndex == nil || *log.LogIndex > math.MaxInt ||
			!strings.HasPrefix(log.Topics[1].Hex(), "0x000000000000000000000000") {
			return nil, errors.New("交易回执的代币入账日志位置无效")
		}
		topics := []string{log.Topics[0].Hex(), log.Topics[1].Hex(), log.Topics[2].Hex()}
		row, ok := decodedEvent(n, account.Hex(), hash.Hex(), 0, height, int(*log.LogIndex), asset.Contract, topics, log.Data)
		if !ok {
			return nil, errors.New("无法解码交易回执的代币入账日志")
		}
		rows = append(rows, row)
	}
	return rows, nil
}

type incomingHints struct {
	seen   map[common.Hash]bool
	hashes []common.Hash
}

func (h *incomingHints) add(owner, asset string, hash *common.Hash, to, contract string) error {
	if hash == nil || !common.IsHexAddress(to) || !common.IsHexAddress(contract) {
		return errors.New("代币入账索引缺少有效交易或地址")
	}
	if strings.EqualFold(to, owner) && strings.EqualFold(contract, asset) && !h.seen[*hash] {
		h.hashes = append(h.hashes, *hash)
		h.seen[*hash] = true
	}
	return nil
}

func (c node) bscIncomingHints(ctx context.Context, owner, contract, cursor string) ([]common.Hash, string, error) {
	const pageSize = 10
	query := url.Values{"token": {contract}, "apiKey": {"freekey"}, "type": {"transfer"}, "limit": {strconv.Itoa(pageSize)}}
	var before int64
	if cursor != "" {
		var err error
		before, err = strconv.ParseInt(cursor, 10, 64)
		if err != nil || before <= 0 {
			return nil, "", errors.New("BNB Chain 地址索引分页位置无效")
		}
		// The public key cannot seek to timestamps older than 30 days.
		if before < time.Now().Add(-30*24*time.Hour).Unix() {
			return nil, "", nil
		}
		query.Set("timestamp", strconv.FormatInt(before, 10))
	}
	var page struct {
		Operations []struct {
			TransactionHash *common.Hash
			Type, To        string
			Timestamp       int64
			TokenInfo       struct{ Address string }
		}
	}
	base := "https://api.binplorer.com/getAddressHistory/" + url.PathEscape(owner)
	for attempt := 0; ; attempt++ {
		page.Operations = nil
		if err := c.json(ctx, http.MethodGet, base+"?"+query.Encode(), nil, &page); err != nil {
			return nil, "", err
		}
		if page.Operations == nil || len(page.Operations) > pageSize {
			return nil, "", errors.New("BNB Chain 地址索引未返回有效流水页")
		}
		replayed := false
		for _, op := range page.Operations {
			if before != 0 && op.Timestamp > before {
				replayed = true
				break
			}
		}
		if !replayed {
			break
		}
		// Binplorer occasionally repeats the first page despite a valid time
		// bound. Try the preceding second once, leaving older blocks to the
		// exact scan if the service ignores that boundary too.
		if attempt > 0 {
			return nil, "", nil
		}
		before--
		query.Set("timestamp", strconv.FormatInt(before, 10))
	}
	hints := incomingHints{seen: map[common.Hash]bool{}}
	var oldest int64
	for _, op := range page.Operations {
		if op.Timestamp <= 0 {
			return nil, "", errors.New("BNB Chain 地址索引的流水时间无效")
		}
		if oldest == 0 || op.Timestamp < oldest {
			oldest = op.Timestamp
		}
		if op.Type == "transfer" {
			if err := hints.add(owner, contract, op.TransactionHash, op.To, op.TokenInfo.Address); err != nil {
				return nil, "", err
			}
		}
	}
	next := ""
	if len(page.Operations) == pageSize {
		// With an inclusive timestamp a full second can repeat forever. The
		// exact block scan covers any transfers hidden by this coarse boundary.
		if oldest == before {
			oldest--
		}
		if oldest > 0 {
			next = strconv.FormatInt(oldest, 10)
		}
	}
	return hints.hashes, next, nil
}

func (c node) polygonIncomingHints(ctx context.Context, owner, contract, cursor string) ([]common.Hash, string, error) {
	var position polygonIndexCursor
	if cursor != "" && (json.Unmarshal([]byte(cursor), &position) != nil || !position.valid() || position.Block == nil) {
		return nil, "", errors.New("Polygon 地址索引分页位置无效")
	}
	query := url.Values{"token": {contract}}
	if position.Block != nil {
		query.Set("block_number", strconv.FormatInt(*position.Block, 10))
		query.Set("index", strconv.FormatInt(*position.Index, 10))
	}
	var page struct {
		Items []struct {
			Hash  *common.Hash `json:"transaction_hash"`
			To    struct{ Hash string }
			Token struct {
				Contract string `json:"address_hash"`
			}
		}
		Next *struct {
			Block *int64 `json:"block_number"`
			Index *int64 `json:"index"`
		} `json:"next_page_params"`
	}
	endpoint := "https://polygon.blockscout.com/api/v2/addresses/" + url.PathEscape(owner) + "/token-transfers?" + query.Encode()
	if err := c.json(ctx, http.MethodGet, endpoint, nil, &page); err != nil {
		return nil, "", err
	}
	if page.Items == nil || len(page.Items) > 50 {
		return nil, "", errors.New("Polygon 地址索引未返回有效流水页")
	}
	current := position
	position = polygonIndexCursor{}
	if page.Next != nil {
		position.Block, position.Index = page.Next.Block, page.Next.Index
		if position.Block == nil || !position.valid() || current.Block != nil && (*position.Block > *current.Block || *position.Block == *current.Block && *position.Index >= *current.Index) {
			return nil, "", errors.New("Polygon 地址索引分页未推进")
		}
	}
	hints := incomingHints{seen: map[common.Hash]bool{}}
	for _, item := range page.Items {
		if err := hints.add(owner, contract, item.Hash, item.To.Hash, item.Token.Contract); err != nil {
			return nil, "", err
		}
	}
	if position.Block == nil {
		return hints.hashes, "", nil
	}
	next, err := json.Marshal(position)
	return hints.hashes, string(next), err
}
