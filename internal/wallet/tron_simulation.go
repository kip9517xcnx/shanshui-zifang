package wallet

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/fbsobreira/gotron-sdk/pkg/address"
)

type simulation struct {
	Result struct {
		Result        *bool
		Code, Message string
	}
	Error, Message string
	Success        *bool
	Constant       []string `json:"constant_result"`
	Energy         int64    `json:"energy_used"`
	Logs           []chainLog
	Transaction    struct {
		Ret []struct{ Ret, ContractRet string }
	}
}

// Only classify remote text. A node may include addresses, request data or
// arbitrary untrusted strings in a message that would otherwise enter the journal.
func simulationMessage(raw string) string {
	if len(raw) > 2048 {
		return ""
	}
	if decoded, err := hex.DecodeString(strings.TrimPrefix(raw, "0x")); err == nil {
		raw = string(decoded)
	}
	return strings.ToLower(raw)
}

func (r simulation) check() error {
	// Check TVM failures even when the HTTP and RPC calls both succeeded.
	failed := false
	for _, result := range r.Transaction.Ret {
		switch result.ContractRet {
		case "", "DEFAULT", "SUCCESS":
		case "REVERT":
			return errors.New("合约已回滚（REVERT）")
		case "OUT_OF_ENERGY":
			return errors.New("模拟耗尽能量限额（OUT_OF_ENERGY）")
		case "OUT_OF_TIME":
			return errors.New("合约执行超时（OUT_OF_TIME）")
		case "TRANSFER_FAILED":
			return errors.New("合约内转账失败（TRANSFER_FAILED）")
		default:
			return errors.New("合约执行异常，节点未提供可识别的原因")
		}
		if result.Ret != "" && result.Ret != "SUCESS" && result.Ret != "SUCCESS" {
			failed = true
		}
	}
	text := simulationMessage(r.Result.Message) + " " + simulationMessage(r.Error) + " " + simulationMessage(r.Message)
	switch {
	case strings.Contains(text, "revert opcode") || strings.Contains(text, "execution reverted"):
		return errors.New("合约已回滚（REVERT）")
	case strings.Contains(text, "not enough energy") || strings.Contains(text, "out of energy"):
		return errors.New("模拟耗尽能量限额（OUT_OF_ENERGY）")
	case strings.Contains(text, "out of time") || strings.Contains(text, "cpu timeout"):
		return errors.New("合约执行超时（OUT_OF_TIME）")
	case failed:
		return errors.New("合约执行失败（FAILED）")
	}
	code := r.Result.Code
	if r.Result.Result != nil && *r.Result.Result && (code == "" || code == "SUCCESS") && r.Error == "" && (r.Success == nil || *r.Success) {
		return nil
	}
	switch code {
	case "CONTRACT_VALIDATE_ERROR":
		return errors.New("节点未通过合约校验（CONTRACT_VALIDATE_ERROR）")
	case "CONTRACT_EXE_ERROR":
		return errors.New("合约执行异常（CONTRACT_EXE_ERROR）")
	case "SERVER_BUSY":
		return nodeTransportError{error: errors.New("节点繁忙（SERVER_BUSY）")}
	case "NO_CONNECTION", "NOT_ENOUGH_EFFECTIVE_CONNECTION", "BLOCK_UNSOLIDIFIED":
		return nodeTransportError{error: fmt.Errorf("节点连接或区块同步异常（%s）", code)}
	}
	if strings.Contains(text, "rate limit") || strings.Contains(text, "too many requests") || strings.Contains(text, "frequency limit") {
		return nodeTransportError{error: errors.New("节点请求受限，请检查 API 配额"), throttled: true}
	}
	if r.Result.Result == nil && code == "" && r.Error == "" && r.Message == "" && r.Result.Message == "" {
		return errors.New("节点响应缺少执行结果，请检查 API 节点")
	}
	return errors.New("节点拒绝请求，未提供可识别的原因")
}

type tronSimulationError struct {
	operation string
	cause     error
}

func (e tronSimulationError) Error() string { return e.operation + "失败，" + e.cause.Error() }
func (e tronSimulationError) Unwrap() error { return e.cause }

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
	// Use the bound node and hex addresses for TVM event matching. Decode
	// HTTP 200 error envelopes before they lose their operation and cause.
	err = c.json(ctx, http.MethodPost, c.rpc+"/wallet/triggerconstantcontract", map[string]any{
		"owner_address": hex.EncodeToString(from), "contract_address": hex.EncodeToString(token),
		"function_selector": method, "parameter": hex.EncodeToString(params), "visible": false,
	}, &r)
	if err == nil {
		err = r.check()
	}
	if err == nil {
		return r, nil
	}
	operation := "代币信息查询"
	switch method {
	case "balanceOf(address)":
		operation = "代币余额查询"
	case "transfer(address,uint256)":
		operation = "代币转账模拟"
	}
	return r, tronSimulationError{operation: operation, cause: err}
}
