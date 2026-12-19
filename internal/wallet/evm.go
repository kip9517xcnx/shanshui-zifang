package wallet

import (
	"bytes"
	"context"
	"crypto/ecdsa"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/common"
	"github.com/ethereum/go-ethereum/common/hexutil"
	"github.com/ethereum/go-ethereum/core/types"
	"github.com/ethereum/go-ethereum/crypto"
)

func (c node) verify(ctx context.Context) error {
	id, err := c.quantity(ctx, "eth_chainId", []any{})
	if err != nil {
		return err
	}
	if id.Cmp(big.NewInt(c.ChainID)) != 0 {
		return errors.New("节点报告的网络编号与所选网络不同")
	}
	return nil
}
func (c node) quantity(ctx context.Context, method string, params []any) (*big.Int, error) {
	var result string
	if err := c.rpcCall(ctx, method, params, &result); err != nil {
		return nil, err
	}
	v, err := hexutil.DecodeBig(result)
	if err != nil {
		return nil, fmt.Errorf("节点返回的 %s 数值无效", method)
	}
	return v, nil
}
func (c node) callUint(ctx context.Context, contract string, data []byte) (*big.Int, error) {
	var out string
	err := c.rpcCall(ctx, "eth_call", []any{map[string]string{"to": contract, "data": hexutil.Encode(data)}, "latest"}, &out)
	if err != nil {
		return nil, err
	}
	raw, err := hexutil.Decode(out)
	if err != nil || len(raw) != 32 {
		return nil, errors.New("合约返回值不符合 uint256 格式")
	}
	return new(big.Int).SetBytes(raw), nil
}
func (c node) evmBalance(ctx context.Context, from string, a Asset) (*big.Int, error) {
	if a.Contract == "" {
		return c.quantity(ctx, "eth_getBalance", []any{from, "latest"})
	}
	return c.callUint(ctx, a.Contract, abiCall("70a08231", common.HexToAddress(from).Bytes()))
}
func (c node) nonce(ctx context.Context, from, tag string) (uint64, error) {
	v, err := c.quantity(ctx, "eth_getTransactionCount", []any{from, tag})
	if err != nil {
		return 0, err
	}
	if !v.IsUint64() {
		return 0, errors.New("账户序号无效")
	}
	return v.Uint64(), nil
}
func (c node) evmDraft(ctx context.Context, intent Intent, a Asset, amt *big.Int) (*draft, error) {
	to := common.HexToAddress(intent.To)
	value := new(big.Int).Set(amt)
	var data []byte
	if a.Contract != "" {
		data = abiCall("a9059cbb", to.Bytes(), amt.Bytes())
		to = common.HexToAddress(a.Contract)
		value.SetInt64(0)
		balance, e := c.evmBalance(ctx, intent.From, a)
		if e != nil {
			return nil, e
		}
		if balance.Cmp(amt) < 0 {
			return nil, errors.New("代币余额不足")
		}
	}
	nonce, err := c.nonce(ctx, intent.From, "pending")
	if err != nil {
		return nil, err
	}
	opts := map[string]string{"from": intent.From, "to": to.Hex(), "value": hexutil.EncodeBig(value), "data": hexutil.Encode(data)}
	limit, err := c.quantity(ctx, "eth_estimateGas", []any{opts})
	if err != nil {
		return nil, err
	}
	if !limit.IsUint64() || limit.Sign() == 0 || limit.Uint64() > 60_000_000 {
		return nil, errors.New("节点给出的 Gas 用量异常")
	}
	gas := limit.Uint64()
	if gas > 21000 {
		gas = (gas*12 + 9) / 10
	}
	tx, err := c.pricedTransfer(ctx, nonce, gas, to, value, data)
	if err != nil {
		return nil, err
	}
	raw, err := tx.MarshalBinary()
	if err != nil {
		return nil, err
	}
	execution := new(big.Int).Mul(tx.GasFeeCap(), new(big.Int).SetUint64(gas))
	total := new(big.Int).Set(execution)
	detail := fmt.Sprintf("Gas 上限 %d · 执行费上限 %s %s", gas, display(execution, 18), c.Native)
	if c.isBase() {
		const oracle = "0x420000000000000000000000000000000000000F"
		for _, item := range []struct {
			name, label string
			arg         uint64
		}{{"getL1FeeUpperBound(uint256)", "L1 数据费估算", uint64(len(raw))}, {"getOperatorFee(uint256)", "运营费估算", gas}} {
			selector := hex.EncodeToString(crypto.Keccak256([]byte(item.name))[:4])
			fee, err := c.callUint(ctx, oracle, abiCall(selector, new(big.Int).SetUint64(item.arg).Bytes()))
			if err != nil {
				return nil, err
			}
			total.Add(total, fee)
			if fee.Sign() != 0 {
				detail += " · " + item.label + " " + display(fee, 18) + " " + c.Native
			}
		}
	}
	balance, err := c.evmBalance(ctx, intent.From, c.native())
	if err != nil {
		return nil, err
	}
	if balance.Cmp(new(big.Int).Add(total, value)) < 0 {
		return nil, fmt.Errorf("%s 余额不足以支付转账和手续费", c.Native)
	}
	return &draft{Quote: Quote{Intent: intent, Fee: display(total, 18) + " " + c.Native, FeeDetail: detail, Expires: time.Now().Add(time.Minute).UnixMilli()}, unsigned: raw, nonce: nonce}, nil
}
func (c node) pricedTransfer(ctx context.Context, nonce, gas uint64, to common.Address, value *big.Int, data []byte) (*types.Transaction, error) {
	legacy := func() (*types.Transaction, error) {
		price, err := c.quantity(ctx, "eth_gasPrice", []any{})
		if err != nil {
			return nil, err
		}
		if price.Sign() <= 0 || price.BitLen() > 256 {
			return nil, errors.New("Gas 费率无效")
		}
		return types.NewTx(&types.LegacyTx{Nonce: nonce, GasPrice: price, Gas: gas, To: &to, Value: value, Data: data}), nil
	}
	if c.ID == "bsc" {
		return legacy()
	}
	var head struct {
		BaseFee string `json:"baseFeePerGas"`
	}
	if err := c.rpcCall(ctx, "eth_getBlockByNumber", []any{"latest", false}, &head); err != nil {
		return nil, err
	}
	if head.BaseFee == "" && strings.HasPrefix(c.ID, "evm-") {
		return legacy()
	}
	base, err := hexutil.DecodeBig(head.BaseFee)
	if err != nil {
		return nil, errors.New("节点未提供有效的基础费率")
	}
	tip, err := c.quantity(ctx, "eth_maxPriorityFeePerGas", []any{})
	if err != nil {
		return nil, err
	}
	cap := new(big.Int).Lsh(base, 1)
	cap.Add(cap, tip)
	if cap.BitLen() > 256 || cap.Sign() == 0 {
		return nil, errors.New("Gas 费率无效")
	}
	return types.NewTx(&types.DynamicFeeTx{ChainID: big.NewInt(c.ChainID), Nonce: nonce, GasTipCap: tip, GasFeeCap: cap, Gas: gas, To: &to, Value: value, Data: data}), nil
}
func (c node) signEVM(d *draft, k *ecdsa.PrivateKey) ([]byte, string, error) {
	var tx types.Transaction
	err := tx.UnmarshalBinary(d.unsigned)
	if err != nil {
		return nil, "", err
	}
	a, err := c.asset(d.Asset)
	if err != nil {
		return nil, "", err
	}
	amt, err := parseAmount(d.Amount, a.Decimals)
	if err != nil {
		return nil, "", err
	}
	target := common.HexToAddress(d.To)
	value := amt
	var data []byte
	if a.Contract != "" {
		data = abiCall("a9059cbb", target.Bytes(), amt.Bytes())
		target = common.HexToAddress(a.Contract)
		value = new(big.Int)
	}
	chainID := big.NewInt(c.ChainID)
	validType := tx.Type() == types.DynamicFeeTxType && tx.ChainId().Cmp(chainID) == 0 || tx.Type() == types.LegacyTxType && !tx.Protected() && (c.ID == "bsc" || strings.HasPrefix(c.ID, "evm-"))
	if d.Network != c.ID || !validType || tx.To() == nil || *tx.To() != target || tx.Value().Cmp(value) != 0 || !bytes.Equal(tx.Data(), data) || crypto.PubkeyToAddress(k.PublicKey).Hex() != d.From {
		return nil, "", errors.New("待签交易与确认内容不一致")
	}
	signed, err := types.SignTx(&tx, types.LatestSignerForChainID(chainID), k)
	if err != nil {
		return nil, "", err
	}
	raw, err := signed.MarshalBinary()
	return raw, signed.Hash().Hex(), err
}
func (c node) evmReceipt(ctx context.Context, e Entry) (string, error) {
	var r *struct {
		Hash   string `json:"transactionHash"`
		Block  string `json:"blockNumber"`
		Status string
		Logs   []struct {
			chainLog
			TransactionHash, LogIndex string
			Removed                   bool
		}
	}
	if err := c.rpcCall(ctx, "eth_getTransactionReceipt", []any{e.Hash}, &r); err != nil {
		return "", err
	}
	if r == nil {
		n, err := c.nonce(ctx, e.From, "finalized")
		if err != nil {
			return "", err
		}
		if n > e.Nonce {
			return "replaced", nil
		}
		return "unknown", nil
	}
	if !strings.EqualFold(r.Hash, e.Hash) {
		return "", errors.New("交易回执编号不匹配")
	}
	b, err := hexutil.DecodeUint64(r.Block)
	if err != nil {
		return "", err
	}
	if b == 0 {
		return "unverified", nil
	}
	var final struct{ Number string }
	if err = c.rpcCall(ctx, "eth_getBlockByNumber", []any{"finalized", false}, &final); err != nil {
		return "", err
	}
	height, err := hexutil.DecodeUint64(final.Number)
	if err != nil {
		return "", err
	}
	if height < b {
		return "included", nil
	}
	switch r.Status {
	case "0x0":
		// A rollback cannot also emit durable logs. A contradictory result
		// must never make this payment eligible for a new signature.
		if len(r.Logs) != 0 {
			return "unverified", nil
		}
		return "failed", nil
	case "0x1":
		logs := make([]chainLog, len(r.Logs))
		var previous uint64
		for i, l := range r.Logs {
			if l.Removed || (l.TransactionHash != "" && !strings.EqualFold(l.TransactionHash, e.Hash)) {
				return "unverified", nil
			}
			// Some older single-transfer endpoints omit the event metadata.
			// Batch receipts always require ordered events from this transaction.
			if e.Distribution != nil || e.TaskID != "" {
				index, err := hexutil.DecodeUint64(l.LogIndex)
				if err != nil || i > 0 && index <= previous || l.TransactionHash == "" {
					return "unverified", nil
				}
				previous = index
			}
			logs[i] = l.chainLog
		}
		if e.Distribution != nil {
			return c.distributionPaid(e, logs), nil
		}
		return c.paid(e, logs), nil
	}
	return "unverified", nil
}
