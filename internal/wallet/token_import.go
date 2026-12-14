package wallet

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"math/big"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/ethereum/go-ethereum/accounts/abi"
	"github.com/ethereum/go-ethereum/common/hexutil"
)

func (s *Session) suggested(contract string) (Asset, bool) {
	id := (Asset{Contract: contract}).key()
	for _, a := range suggestions[s.network.ID] {
		if a.key() == id {
			return a, true
		}
	}
	return Asset{}, false
}

// A custom token can only be added using the exact metadata just read from the
// active network. Source labels are assigned exclusively by the local catalog.
func (s *Session) addToken(contract string) (View, error) {
	a := s.preview
	if a == nil || a.Contract != contract {
		return View{}, errors.New("请先核对代币合约")
	}
	if _, err := s.network.asset(a.key()); err == nil {
		return View{}, errors.New("此代币已在资产列表中")
	}
	id := s.network.ID
	if err := s.vault.change(func(d *accountState) {
		if d.Tokens == nil {
			d.Tokens = map[string][]Asset{}
		}
		d.Tokens[id] = append(slices.Clone(d.Tokens[id]), *a)
	}); err != nil {
		return View{}, err
	}
	s.market.next = 0
	s.useNetwork(id)
	return s.view()
}

func validLabel(s string, limit int) bool {
	return s != "" && utf8.ValidString(s) && utf8.RuneCountInString(s) <= limit && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) < 0
}
func (c node) metadataCall(ctx context.Context, contract, method, selector string) ([]byte, error) {
	if c.Tron {
		r, err := c.simulate(ctx, contract, contract, method, nil)
		if err != nil {
			return nil, err
		}
		if len(r.Constant) != 1 {
			return nil, errors.New("TRC-20 合约未返回代币信息")
		}
		return hex.DecodeString(r.Constant[0])
	}
	var out string
	err := c.rpcCall(ctx, "eth_call", []any{map[string]string{"to": contract, "data": "0x" + selector}, "latest"}, &out)
	if err != nil {
		return nil, err
	}
	return hexutil.Decode(out)
}
func tokenText(raw []byte, limit int) (string, error) {
	var text string
	if len(raw) == 32 {
		text = string(bytes.TrimRight(raw, "\x00"))
	} else {
		t, _ := abi.NewType("string", "", nil)
		fields, err := (abi.Arguments{{Type: t}}).Unpack(raw)
		if err != nil || len(fields) != 1 {
			return "", errors.New("代币文本无效")
		}
		text = fields[0].(string)
	}
	text = strings.TrimSpace(text)
	if !validLabel(text, limit) {
		return "", errors.New("代币文本无效")
	}
	return text, nil
}
func (c node) inspectToken(ctx context.Context, addr string) (Asset, error) {
	a := Asset{Contract: addr}
	raw, err := c.metadataCall(ctx, addr, "decimals()", "313ce567")
	if err != nil {
		return Asset{}, err
	}
	n := new(big.Int).SetBytes(raw)
	if len(raw) != 32 || n.BitLen() > 8 {
		return Asset{}, errors.New("合约没有有效的代币精度")
	}
	a.Decimals = int(n.Uint64())
	raw, err = c.metadataCall(ctx, addr, "symbol()", "95d89b41")
	if err != nil {
		return Asset{}, err
	}
	if a.Symbol, err = tokenText(raw, 32); err != nil {
		return Asset{}, errors.New("无法读取代币简称")
	}
	if raw, err = c.metadataCall(ctx, addr, "name()", "06fdde03"); err == nil {
		a.Name, _ = tokenText(raw, 100)
	}
	if a.Name == "" {
		a.Name = a.Symbol
	}
	return a, nil
}
