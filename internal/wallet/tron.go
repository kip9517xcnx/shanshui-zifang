package wallet

import (
	"context"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"math/big"
	"strings"
	"time"

	"github.com/ethereum/go-ethereum/crypto"
	"github.com/fbsobreira/gotron-sdk/pkg/address"
	"github.com/fbsobreira/gotron-sdk/pkg/proto/core"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/anypb"
)

type tronAccount struct {
	Address  string
	Balance  int64
	Resource struct {
		Delegated   int64 `json:"acquired_delegated_frozen_balance_for_energy"`
		DelegatedV2 int64 `json:"acquired_delegated_frozenV2_balance_for_energy"`
	} `json:"account_resource"`
}

func (a tronAccount) receivedEnergyStake() int64 {
	return a.Resource.Delegated + a.Resource.DelegatedV2
}

func (c node) account(ctx context.Context, addr string) (tronAccount, error) {
	var out tronAccount
	err := c.post(ctx, "/wallet/getaccount", map[string]any{"address": addr, "visible": true}, &out)
	if err == nil && (out.Address != "" && out.Address != addr || out.Balance < 0) {
		err = errors.New("节点返回了不匹配的账户")
	}
	return out, err
}

type simulation struct {
	Result      struct{ Result bool }
	Constant    []string `json:"constant_result"`
	Energy      int64    `json:"energy_used"`
	Logs        []chainLog
	Transaction struct {
		Ret []struct{ Ret, ContractRet string }
	}
}

func (c node) simulate(ctx context.Context, owner, contract, method string, params []byte) (simulation, error) {
	var r simulation
	from, err := address.Base58ToAddress(owner)
	if err != nil {
		return r, err
	}
	token, err := address.Base58ToAddress(contract)
	if err != nil {
		return r, err
	}
	// Request hex addresses so TVM event emitters use the same encoding as receipts.
	err = c.post(ctx, "/wallet/triggerconstantcontract", map[string]any{"owner_address": hex.EncodeToString(from), "contract_address": hex.EncodeToString(token), "function_selector": method, "parameter": hex.EncodeToString(params), "visible": false}, &r)
	if err != nil {
		return r, err
	}
	if !r.Result.Result {
		return r, errors.New("代币合约模拟执行失败")
	}
	// A successful RPC can still report a failed TVM execution.
	for _, result := range r.Transaction.Ret {
		if result.Ret == "FAILED" || (result.ContractRet != "" && result.ContractRet != "DEFAULT" && result.ContractRet != "SUCCESS") {
			return r, errors.New("代币合约模拟执行失败")
		}
	}
	return r, nil
}
func (c node) tokenBalance(ctx context.Context, from string, a Asset) (*big.Int, error) {
	owner, _ := address.Base58ToAddress(from)
	// An address can receive tokens before activation. Use the deployed contract
	// as the simulated caller; the balance argument remains the wallet address.
	r, err := c.simulate(ctx, a.Contract, a.Contract, "balanceOf(address)", abiCall("", owner[1:]))
	if err != nil {
		return nil, err
	}
	if len(r.Constant) != 1 || len(r.Constant[0]) != 64 {
		return nil, errors.New("TRC-20 余额返回格式错误")
	}
	v, ok := new(big.Int).SetString(r.Constant[0], 16)
	if !ok {
		return nil, errors.New("TRC-20 余额无效")
	}
	return v, nil
}

type tronBlock struct {
	ID     string `json:"blockID"`
	Header struct {
		Raw struct{ Number, Timestamp int64 } `json:"raw_data"`
	} `json:"block_header"`
}

func (c node) head(ctx context.Context, confirmed bool) (tronBlock, error) {
	var b tronBlock
	p := "/wallet/getnowblock"
	if confirmed {
		p = "/walletsolidity/getnowblock"
	}
	err := c.post(ctx, p, struct{}{}, &b)
	if err == nil && (b.Header.Raw.Timestamp <= 0 || b.Header.Raw.Number <= 0 || len(b.ID) != 64) {
		err = errors.New("无法读取 TRON 区块头")
	}
	return b, err
}

func (c node) feeParams(ctx context.Context) (map[string]int64, error) {
	var v struct {
		ChainParameter []struct {
			Key   string
			Value int64
		}
	}
	if err := c.post(ctx, "/wallet/getchainparameters", struct{}{}, &v); err != nil {
		return nil, err
	}
	m := map[string]int64{}
	for _, p := range v.ChainParameter {
		m[p.Key] = p.Value
	}
	for _, k := range []string{"getEnergyFee", "getTransactionFee", "getCreateAccountFee", "getCreateNewAccountFeeInSystemContract", "getCreateNewAccountBandwidthRate", "getMaxFeeLimit"} {
		if v, present := m[k]; !present || v < 0 {
			return nil, fmt.Errorf("节点缺少有效的费用参数 %s", k)
		}
	}
	return m, nil
}
func tronContract(a Asset, from, to string, amt *big.Int) (*core.Transaction_Contract, error) {
	owner, err := address.Base58ToAddress(from)
	if err != nil {
		return nil, err
	}
	dest, err := address.Base58ToAddress(to)
	if err != nil || len(dest) != 21 {
		return nil, errors.New("TRON 收款地址无效")
	}
	var message proto.Message
	kind := core.Transaction_Contract_TransferContract
	if a.Contract == "" {
		if !amt.IsInt64() {
			return nil, errors.New("TRX 金额超出范围")
		}
		message = &core.TransferContract{OwnerAddress: owner, ToAddress: dest, Amount: amt.Int64()}
	} else {
		contract, err := address.Base58ToAddress(a.Contract)
		if err != nil {
			return nil, err
		}
		kind = core.Transaction_Contract_TriggerSmartContract
		message = &core.TriggerSmartContract{OwnerAddress: owner, ContractAddress: contract, Data: abiCall("a9059cbb", dest[1:], amt.Bytes())}
	}
	param, err := anypb.New(message)
	if err != nil {
		return nil, err
	}
	return &core.Transaction_Contract{Type: kind, Parameter: param}, nil
}
func (c node) tronDraft(ctx context.Context, intent Intent, a Asset, amount *big.Int, allowRental bool) (*draft, error) {
	owner, err := c.account(ctx, intent.From)
	if err != nil {
		return nil, err
	}
	if owner.Address == "" {
		return nil, errors.New("TRON 账户尚未激活，请先接收 TRX")
	}
	block, err := c.head(ctx, false)
	if err != nil {
		return nil, err
	}
	now := nowMS()
	timestamp := block.Header.Raw.Timestamp
	if timestamp < now-90000 || timestamp > now+30000 {
		return nil, errors.New("TRON 节点区块或本机时间过旧，请刷新")
	}
	blockID, err := hex.DecodeString(block.ID)
	if err != nil || int64(binary.BigEndian.Uint64(blockID[:8])) != block.Header.Raw.Number {
		return nil, errors.New("TRON 引用区块无效")
	}
	contract, err := tronContract(a, intent.From, intent.To, amount)
	if err != nil {
		return nil, err
	}
	raw := &core.TransactionRaw{RefBlockBytes: blockID[6:8], RefBlockHash: blockID[8:16], Timestamp: now, Expiration: now + 120000, Contract: []*core.Transaction_Contract{contract}}
	res, err := c.tronResources(ctx, intent.From)
	if err != nil {
		return nil, err
	}
	params, err := c.feeParams(ctx)
	if err != nil {
		return nil, err
	}
	energy := int64(0)
	newAccount := false
	need := new(big.Int)
	if a.Contract == "" {
		need.Set(amount)
		dest, err := c.account(ctx, intent.To)
		if err != nil {
			return nil, err
		}
		newAccount = dest.Address == ""
	} else {
		balance, err := c.tokenBalance(ctx, intent.From, a)
		if err != nil {
			return nil, err
		}
		if balance.Cmp(amount) < 0 {
			return nil, errors.New("代币余额不足")
		}
		dest, _ := address.Base58ToAddress(intent.To)
		sim, err := c.simulate(ctx, intent.From, a.Contract, "transfer(address,uint256)", abiCall("", dest[1:], amount.Bytes()))
		if err != nil {
			return nil, err
		}
		if sim.Energy <= 0 || sim.Energy > 1_000_000_000 {
			return nil, errors.New("无法估算此次转账能量")
		}
		// Mainnet USD₮ returns false even on success. Its Transfer event identifies the actual movement.
		if c.ID == "tron" && a.Contract == tronUSDT.Contract {
			if !c.hasTransferLog(a.Contract, intent.From, intent.To, amount, sim.Logs) {
				return nil, errors.New("USDT 模拟未返回与本次转账匹配的 Transfer 事件")
			}
		} else if len(sim.Constant) > 0 && len(sim.Constant[0]) == 64 && strings.Trim(sim.Constant[0], "0") == "" {
			return nil, errors.New("代币合约拒绝转账")
		}
		energy = sim.Energy
		limit := new(big.Int).Mul(big.NewInt((energy*12+9)/10), big.NewInt(params["getEnergyFee"]))
		if !limit.IsInt64() || limit.Int64() > params["getMaxFeeLimit"] {
			return nil, errors.New("所需能量超过网络费用限制")
		}
		raw.FeeLimit = limit.Int64()
	}
	// java-tron charges the signed wire size plus its transaction result allowance.
	bandwidth := int64(proto.Size(&core.Transaction{RawData: raw, Signature: [][]byte{make([]byte, 65)}}) + 64)
	bandFee := new(big.Int)
	if newAccount {
		bandFee.SetInt64(params["getCreateNewAccountFeeInSystemContract"])
		if new(big.Int).Mul(big.NewInt(bandwidth), big.NewInt(params["getCreateNewAccountBandwidthRate"])).Cmp(big.NewInt(res.StakedBandwidth)) > 0 {
			bandFee.Add(bandFee, big.NewInt(params["getCreateAccountFee"]))
		}
	} else if res.StakedBandwidth < bandwidth && res.FreeBandwidth < bandwidth {
		bandFee.Mul(big.NewInt(bandwidth), big.NewInt(params["getTransactionFee"]))
	}
	cost := new(big.Int).Mul(big.NewInt(max(0, energy-res.Energy)), big.NewInt(params["getEnergyFee"]))
	cost.Add(cost, bandFee)
	shortTRX := new(big.Int).Add(need, cost).Cmp(big.NewInt(owner.Balance)) > 0
	if shortTRX && (!allowRental || energy <= res.Energy) {
		return nil, errors.New("TRX 余额不足以支付金额和预计资源费")
	}
	detail := fmt.Sprintf("预计带宽 %d", bandwidth)
	if newAccount {
		detail += " · 含新账户激活费"
	}
	if energy > 0 {
		detail += fmt.Sprintf(" · 合约费用限额 %s TRX", display(big.NewInt(raw.FeeLimit), 6))
	}
	wire, err := proto.Marshal(raw)
	if err != nil {
		return nil, err
	}
	return &draft{Quote: Quote{Intent: intent, Fee: display(cost, 6) + " TRX", FeeDetail: detail, Tron: &TronEstimate{Resources: res, Energy: energy, ShortTRX: shortTRX}, Expires: now + 60000}, unsigned: wire, txExpires: raw.Expiration}, nil
}
func (c node) signTron(d *draft, key *ecdsa.PrivateKey) ([]byte, string, error) {
	var raw core.TransactionRaw
	if err := proto.Unmarshal(d.unsigned, &raw); err != nil {
		return nil, "", err
	}
	a, err := c.asset(d.Asset)
	if err != nil {
		return nil, "", err
	}
	amount, err := parseAmount(d.Amount, a.Decimals)
	if err != nil {
		return nil, "", err
	}
	contract, err := tronContract(a, d.From, d.To, amount)
	if err != nil {
		return nil, "", err
	}
	if c.ID != d.Network || address.PubkeyToAddress(key.PublicKey).String() != d.From || len(raw.Contract) != 1 || !proto.Equal(contract, raw.Contract[0]) || raw.Expiration != d.txExpires || raw.Expiration <= time.Now().UnixMilli() {
		return nil, "", errors.New("TRON 待签内容已失效或不匹配")
	}
	hash := sha256.Sum256(d.unsigned)
	sig, err := crypto.Sign(hash[:], key)
	if err != nil {
		return nil, "", err
	}
	wire, err := proto.Marshal(&core.Transaction{RawData: &raw, Signature: [][]byte{sig}})
	return wire, hex.EncodeToString(hash[:]), err
}
func (c node) tronReceipt(ctx context.Context, e Entry) (string, error) {
	var r struct {
		ID, Result  string
		BlockNumber int64
		Receipt     struct{ Result string }
		Log         []chainLog
	}
	if err := c.post(ctx, "/walletsolidity/gettransactioninfobyid", map[string]string{"value": e.Hash}, &r); err != nil {
		return "", err
	}
	if r.ID != "" {
		if !strings.EqualFold(r.ID, e.Hash) || r.BlockNumber == 0 {
			return "", errors.New("TRON 回执不匹配")
		}
		if r.Result == "FAILED" || r.Receipt.Result != "" && r.Receipt.Result != "SUCCESS" {
			return "failed", nil
		}
		return c.paid(e, r.Log), nil
	}
	if e.Expires > 0 && nowMS() > e.Expires {
		b, err := c.head(ctx, true)
		if err != nil {
			return "", err
		}
		if b.Header.Raw.Timestamp > e.Expires {
			return "expired", nil
		}
	}
	return "unknown", nil
}

func (c node) broadcast(ctx context.Context, raw []byte, id string) error {
	if c.Tron {
		var r struct {
			Result     bool
			Code, Txid string
		}
		if err := c.post(ctx, "/wallet/broadcasthex", map[string]string{"transaction": hex.EncodeToString(raw)}, &r); err != nil {
			return err
		}
		if !r.Result {
			return fmt.Errorf("TRON 节点未接受广播（%s）", r.Code)
		}
		if r.Txid != "" && !strings.EqualFold(r.Txid, id) {
			return errors.New("TRON 节点回报的交易编号不匹配")
		}
		return nil
	}
	var hash string
	if err := c.rpcCall(ctx, "eth_sendRawTransaction", []any{"0x" + hex.EncodeToString(raw)}, &hash); err != nil {
		return err
	}
	if !strings.EqualFold(hash, id) {
		return errors.New("节点回报的交易编号不匹配")
	}
	return nil
}
