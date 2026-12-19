package wallet

import (
	"errors"
	"math/big"
	"slices"
	"time"

	"github.com/ethereum/go-ethereum/core/types"
	"github.com/fbsobreira/gotron-sdk/pkg/proto/core"
	"google.golang.org/protobuf/proto"
)

// Inspect the transaction itself. A zero estimated TRX charge when the caller
// has enough energy does not reduce the signed contract's fee limit.
func quickFee(d *draft) (*big.Int, bool) {
	if d.Network == "bsc" {
		var tx types.Transaction
		if tx.UnmarshalBinary(d.unsigned) != nil || tx.Gas() == 0 || tx.GasFeeCap().Sign() <= 0 {
			return nil, false
		}
		return new(big.Int).Mul(tx.GasFeeCap(), new(big.Int).SetUint64(tx.Gas())), true
	}
	return tronSignatureFee(d)
}

func tronSignatureFee(d *draft) (*big.Int, bool) {
	var raw core.TransactionRaw
	if d.Tron == nil || proto.Unmarshal(d.unsigned, &raw) != nil || raw.Expiration != d.txExpires || raw.Expiration <= nowMS() {
		return nil, false
	}
	if d.Asset == "native" {
		if raw.FeeLimit != 0 {
			return nil, false
		}
		if d.FeeCeiling == "0" {
			return new(big.Int), true
		}
	} else if raw.FeeLimit <= 0 {
		return nil, false
	}
	fee, err := parseAmount(d.FeeCeiling, 6)
	return fee, err == nil && fee.Cmp(big.NewInt(raw.FeeLimit)) >= 0
}

// Quoting and signing share the same checks. Reasons stay local and contain
// only the applicable limit, never an address, contact name or RPC response.
func (s *Session) quickTransfer(transfer, rent *draft) (*quickUsage, string) {
	asset, supported := quickToken(s.network)
	if !supported || transfer == nil || !s.quickActive() {
		return nil, ""
	}
	a := s.quick
	switch {
	case transfer.Network != s.network.ID || transfer.From != a.from:
		return nil, "付款账户或网络已切换"
	case transfer.Expires <= nowMS():
		return nil, "转账报价已过期"
	case transfer.rental != nil || transfer.linked != nil:
		return nil, "单独租用能量不在免密范围内"
	case transfer.Asset != asset.key():
		return nil, "免密仅适用于本网络的内置 USDT"
	case transfer.rentalHash != "":
		return nil, "沿用原租单的转账需要重新确认"
	}
	canonical, _, err := recipient(transfer.To, s.network.Tron)
	if err != nil || canonical != transfer.To || canonical == asset.Contract {
		return nil, "收款地址未通过校验"
	}
	profile := s.quickProfile()
	if profile.Limits.TrustedOnly && !slices.ContainsFunc(profile.Contacts, func(row QuickContact) bool {
		return row.Trusted && row.Address == canonical
	}) {
		return nil, "该收款人未获免密授权"
	}
	usage, valid := s.vault.data.dailyUsage(s.network.ID, time.Now())
	if !valid {
		return nil, "无法核实今日免密额度，请检查本机日期"
	}
	remaining := remainingQuick(a.daily, usage.USDT)
	amount, err := parseAmount(transfer.Amount, asset.Decimals)
	switch {
	case err != nil:
		return nil, "转账金额未通过校验"
	case amount.Cmp(a.single) > 0:
		return nil, "超过单笔免密上限 " + display(a.single, asset.Decimals) + " USDT"
	case remaining.Sign() == 0:
		return nil, "今日免密额度已用完"
	case amount.Cmp(remaining) > 0:
		return nil, "今日剩余免密额度仅 " + display(remaining, asset.Decimals) + " USDT"
	}
	fee, ok := quickFee(transfer)
	if !ok {
		return nil, "无法核实转账网络费上限"
	}
	if fee.Cmp(a.maxFee) > 0 {
		return nil, "转账网络费上限超过免密设置的 " + display(a.maxFee, s.network.native().Decimals) + " " + s.network.Native
	}
	usage.USDT = new(big.Int).Add(usage.USDT, amount)
	if rent == nil {
		if transfer.Tron != nil && transfer.Tron.ShortTRX {
			return nil, "TRX 余额不足以支付预计网络费"
		}
		return &usage, ""
	}
	if !s.network.Tron || a.rentalSingle == nil {
		return nil, "本次免密未包含配套能量租赁"
	}
	if rent.linked != transfer || rent.rental == nil || rent.Asset != "native" || rent.Network != transfer.Network || rent.From != a.from ||
		rent.Tron == nil || transfer.Tron == nil || rent.rental.Required <= 0 || rent.rental.Required != transfer.Tron.Energy {
		return nil, "租金报价与原转账不匹配"
	}
	preset := s.rentalPreset()
	switch {
	case rent.Expires <= nowMS():
		return nil, "租金报价已过期"
	case rent.Tron.ShortTRX:
		return nil, "TRX 余额不足以支付租金和网络费"
	case rent.Tron.Resources.Energy >= rent.rental.Required:
		return nil, "当前能量已足够，请重新估算转账"
	case s.waitingRental() >= 0:
		return nil, "已有租单待核验"
	case preset == nil || preset.Address != a.provider || rent.To != a.provider || preset.Amount != a.providerAmount || rent.Amount != preset.Amount:
		return nil, "租赁服务或租金与免密授权不符"
	}
	rentalRemaining := remainingQuick(a.rentalDaily, usage.Rental)
	rental, err := parseAmount(rent.Amount, 6)
	switch {
	case err != nil:
		return nil, "租金金额未通过校验"
	case rental.Cmp(a.rentalSingle) > 0:
		return nil, "超过单次免密租金上限 " + display(a.rentalSingle, 6) + " TRX"
	case rentalRemaining.Sign() == 0:
		return nil, "今日免密租金额度已用完"
	case rental.Cmp(rentalRemaining) > 0:
		return nil, "今日剩余免密租金额度仅 " + display(rentalRemaining, 6) + " TRX"
	}
	rentFee, ok := quickFee(rent)
	if !ok {
		return nil, "无法核实租金交易的网络费上限"
	}
	if fee.Add(fee, rentFee).Cmp(a.maxFee) > 0 {
		return nil, "转账和租金的网络费上限合计超过免密设置的 " + display(a.maxFee, 6) + " TRX"
	}
	usage.Rental = new(big.Int).Add(usage.Rental, rental)
	return &usage, ""
}

func (s *Session) quickQuote(d *draft) {
	if d.Authorized {
		// The paired payment has already reserved its budget with the rent.
		d.QuickAllowed, d.QuickReason = false, ""
		return
	}
	transfer := d
	var rent *draft
	if d.linked != nil {
		transfer, rent = d.linked, d
	}
	usage, reason := s.quickTransfer(transfer, rent)
	d.QuickAllowed, d.QuickReason = usage != nil, reason
}

func (s *Session) quickRentalAllowed(transfer, rent *draft) bool {
	usage, _ := s.quickTransfer(transfer, rent)
	return rent != nil && usage != nil
}

func (s *Session) signQuick(d *draft, c node) ([]byte, string, error) {
	return s.quickSign(d, nil, c)
}

func (s *Session) signQuickRental(transfer, rent *draft, c node) ([]byte, string, error) {
	if rent == nil {
		return nil, "", errors.New("缺少配套租金报价")
	}
	return s.quickSign(transfer, rent, c)
}

func (s *Session) quickSign(transfer, rent *draft, c node) ([]byte, string, error) {
	usage, _ := s.quickTransfer(transfer, rent)
	if usage == nil || c.ID != s.network.ID || c.ChainID != s.network.ChainID || c.Tron != s.network.Tron || !s.quickActive() {
		return nil, "", errors.New("免密授权已失效或超出限额，请重新核对并输入支付 PIN")
	}
	payment := transfer
	if rent != nil {
		payment = rent
	}
	a := s.quick
	raw, hash, err := signWithKey(payment, c, a.key)
	if err != nil {
		return nil, "", err
	}
	// Only the first signature reserves a paired transfer. Commit the updated
	// totals alongside this payment, before any broadcast is attempted.
	payment.quickDebit = usage
	return raw, hash, nil
}
