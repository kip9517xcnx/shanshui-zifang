package wallet

import (
	"context"
	"errors"
	"fmt"
	"math/big"
	"slices"

	"github.com/ethereum/go-ethereum/core/types"
)

type batchPlan struct {
	d         *draft
	dist      *Distribution
	rows      []int
	kind      string
	delegated int64
}

// Plan a retry without reusing an old rental or grouping by an old approval.
// Only rows that receive a new signed transaction will persist this reset.
func (row BatchRow) forAttempt() BatchRow {
	if row.State == "failed" {
		return BatchRow{BatchItem: row.BatchItem, Attempts: row.Attempts, State: "waiting"}
	}
	return row
}

func (c node) batchRentalDraft(ctx context.Context, t BatchTask, token *draft) (*draft, error) {
	vendor, rentAmount := t.RentalAddress, t.RentalAmount
	if len(t.Tiers) > 0 {
		tier, err := pickRentalTier(t.Tiers, token.Tron.Energy)
		if err != nil {
			return nil, err
		}
		vendor, rentAmount = tier.Address, tier.Amount
	}
	rent, err := parseAmount(rentAmount, 6)
	if err != nil {
		return nil, err
	}
	return c.tronDraft(ctx, Intent{c.ID, "native", t.From, vendor, rentAmount}, c.native(), rent, false)
}

// A failed retry has a previous rental hash. Report only the current attempt.
func batchTokenError(index int, row BatchRow, err error) error {
	phase := "本次租金尚未支付"
	if row.State == "energy" && row.RentalHash != "" {
		phase = "租金已付，保留原租单"
	}
	return fmt.Errorf("第 %d 笔 · %s · %w", index+1, phase, err)
}

func (c node) batchPlan(ctx context.Context, t BatchTask, rows []int, revoke bool) (*batchPlan, error) {
	a, err := batchAsset(c.ID)
	if err != nil {
		return nil, err
	}
	plan := &batchPlan{kind: "payment"}
	if t.Mode == "contract" {
		items := []BatchItem{}
		if !revoke {
			group := t.Rows[rows[0]].forAttempt().ApprovalHash
			limit := maxDistributionRows
			if group == "" {
				limit, err = c.distributionGroupSize(ctx)
				if err != nil {
					return nil, err
				}
			}
			for _, i := range rows {
				if len(items) >= limit || t.Rows[i].forAttempt().ApprovalHash != group {
					break
				}
				items = append(items, t.Rows[i].BatchItem)
				plan.rows = append(plan.rows, i)
			}
		}
		plan.d, plan.dist, err = c.distributionDraft(ctx, t.From, t.Contract, items, revoke)
		if err != nil {
			return nil, err
		}
		plan.kind = plan.dist.Kind
		return plan, nil
	}
	if revoke || len(rows) == 0 {
		return nil, errors.New("缺少可执行明细")
	}
	plan.rows = rows[:1]
	row := t.Rows[rows[0]].forAttempt()
	amount, err := parseAmount(row.Amount, a.Decimals)
	if err != nil {
		return nil, err
	}
	intent := Intent{c.ID, a.key(), t.From, row.To, row.Amount}
	if !c.Tron {
		plan.d, err = c.evmDraft(ctx, intent, a, amount)
		return plan, err
	}
	token, err := c.tronDraft(ctx, intent, a, amount, true)
	if err != nil {
		return nil, batchTokenError(rows[0], row, err)
	}
	acct, err := c.account(ctx, t.From)
	if err != nil {
		return nil, err
	}
	if row.RentalHash == "" {
		plan.kind = "rental"
		plan.delegated = acct.receivedEnergyStake()
		plan.d, err = c.batchRentalDraft(ctx, t, token)
		if err != nil {
			return nil, err
		}
		// Check the combined ceiling before spending any rent.
		if _, err = reserveFees(t, c.Network, plan.d, token); err != nil {
			return nil, err
		}
		return plan, nil
	}
	res, err := c.tronResources(ctx, t.From)
	if err != nil {
		return nil, err
	}
	if row.State != "energy" {
		return nil, errors.New("请先核实原租金交易")
	}
	required := token.Tron.Energy
	available := min(res.Energy, token.Tron.Resources.Energy)
	delivered := acct.receivedEnergyStake() > row.RentalBase
	if available >= required && !delivered && row.RentalBase > 0 && acct.receivedEnergyStake() > 0 {
		// A supplier may have reclaimed the last lease and sent a new one of
		// the same size between polls. The balance alone cannot prove renewal.
		delivered, err = c.renewedBatchEnergy(ctx, t, row, required)
		if err != nil {
			return nil, err
		}
	}
	if !delivered || available < required {
		if nowMS()-row.RentalPaidAt <= 180000 {
			return nil, nil
		}
		if available < required {
			return nil, fmt.Errorf("租金已付，可用能量 %d，本笔需要 %d，请核对原租单", available, required)
		}
		return nil, errors.New("可用能量已足够，本次租金对应的新增委托尚未核实，已保留原租单")
	}
	if token.Tron.ShortTRX {
		return nil, errors.New("TRX 不足以支付网络费用")
	}
	plan.d = token
	return plan, nil
}
func (c node) estimateBatch(ctx context.Context, t BatchTask) (batchEstimate, error) {
	var result batchEstimate
	var rows []int
	for i, row := range t.Rows {
		if row.State == "waiting" || row.State == "energy" {
			rows = append(rows, i)
		}
	}
	if len(rows) == 0 || t.PendingHash != "" {
		return result, errors.New("请先检查原交易或待执行明细")
	}
	if c.Tron {
		row := t.Rows[rows[0]]
		amt, err := parseAmount(row.Amount, tronUSDT.Decimals)
		if err != nil {
			return result, err
		}
		d, err := c.tronDraft(ctx, Intent{c.ID, tronUSDT.key(), t.From, row.To, row.Amount}, tronUSDT, amt, true)
		if err != nil {
			return result, batchTokenError(rows[0], row, err)
		}
		if row.RentalHash != "" {
			return batchEstimate{d.FeeCeiling + " TRX", "本笔已支付租金，仅预留代币交易网络费", d.Tron.Energy, 1}, nil
		}
		rent, err := c.batchRentalDraft(ctx, t, d)
		if err != nil {
			return result, err
		}
		fee, err := tronSignatureBudget(d, rent)
		if err != nil {
			return result, err
		}
		note := "含租金交易网络费 " + rent.FeeCeiling + " TRX 和代币交易网络费上限 " + d.FeeCeiling + " TRX，另付租金 " + rent.Amount + " TRX"
		return batchEstimate{display(fee, 6) + " TRX", note, d.Tron.Energy, 1}, nil
	}
	p, err := c.batchPlan(ctx, t, rows, false)
	if err != nil {
		return result, err
	}
	result.Fee, result.Count, result.Note = p.d.Fee, len(p.rows), "首笔交易费用上限"
	if p.dist != nil {
		result.Note = "首组分发费用上限"
	}
	if p.kind == distributionApprove {
		result.Note = "首组授权费用上限，授权确认后再模拟分发"
	}
	return result, nil
}
func tronSignatureBudget(drafts ...*draft) (*big.Int, error) {
	total := new(big.Int)
	for _, d := range drafts {
		fee, ok := tronSignatureFee(d)
		if !ok {
			return nil, errors.New("签名网络费上限与报价不符或已过期，请重新估算")
		}
		total.Add(total, fee)
	}
	return total, nil
}

func reserveFees(t BatchTask, n Network, drafts ...*draft) (string, error) {
	decimals := n.native().Decimals
	limit, err := parseAmount(t.FeeLimit, decimals)
	if err != nil {
		return "", err
	}
	total := new(big.Int)
	if t.FeeUsed != "0" {
		total, err = parseAmount(t.FeeUsed, decimals)
		if err != nil {
			return "", err
		}
	}
	if n.Tron {
		if t.FeeReview || t.PendingHash != "" {
			return "", errors.New("请先核对原交易和网络费")
		}
		fee, err := tronSignatureBudget(drafts...)
		if err != nil {
			return "", err
		}
		total.Add(total, fee)
		if total.Cmp(limit) > 0 {
			return "", fmt.Errorf("网络费已结算 %s TRX，本次需预留 %s TRX，合计 %s TRX 超出预算 %s TRX，已暂停", t.FeeUsed, display(fee, 6), display(total, 6), t.FeeLimit)
		}
		return display(total, decimals), nil
	}
	for _, d := range drafts {
		fee := planCost(d)
		if fee.Sign() <= 0 {
			return "", errors.New("无效的交易费用")
		}
		total.Add(total, fee)
	}
	if total.Cmp(limit) > 0 {
		return "", errors.New("本次签名将超出任务网络费用上限，已暂停")
	}
	return display(total, decimals), nil
}
func planCost(d *draft) *big.Int {
	var tx types.Transaction
	if tx.UnmarshalBinary(d.unsigned) != nil {
		return new(big.Int)
	}
	return new(big.Int).Mul(new(big.Int).SetUint64(tx.Gas()), tx.GasFeeCap())
}
func (s *Session) signBatch(ctx context.Context, i int, t BatchTask, r *batchRun, plan *batchPlan) (Entry, error) {
	d, c := plan.d, r.node
	if d.From != t.From || d.Network != t.Network || d.Expires <= nowMS() || t.AccountIndex != r.account || r.id != t.ID {
		return Entry{}, errors.New("任务报价已失效")
	}
	usage, err := reserveFees(t, c.Network, d)
	if err != nil {
		return Entry{}, err
	}
	for _, index := range plan.rows {
		if _, ok := slices.BinarySearch(r.allowed, index); !ok {
			return Entry{}, errors.New("任务明细超出本次授权范围")
		}
	}
	if !s.batchActive(ctx, r) {
		return Entry{}, errors.New("任务授权已失效，请重新核对")
	}
	var raw []byte
	var hash string
	if plan.dist != nil {
		raw, hash, err = c.signDistribution(d, plan.dist, r.key)
	} else {
		raw, hash, err = signWithKey(d, c, r.key)
	}
	if err != nil {
		return Entry{}, err
	}
	for _, p := range s.vault.data.Payments {
		if p.Network == t.Network && (p.Hash == hash || p.AccountIndex == t.AccountIndex && !c.Tron && p.Nonce == d.nonce && p.State != "expired") {
			return Entry{}, errors.New("该签名或账户序号已存在，请先核查原交易")
		}
	}
	at := nowMS()
	entry := Entry{Activity: Activity{Hash: hash, From: d.From, To: d.To, Amount: d.Amount, Asset: d.Asset, State: "unknown", At: at}, Network: t.Network, AccountIndex: t.AccountIndex, Raw: raw, Nonce: d.nonce, Expires: d.txExpires, TaskID: t.ID, Distribution: plan.dist}
	if plan.kind == distributionApprove || plan.kind == distributionRevoke {
		entry.Kind = "approval"
	}
	t.FeeUsed = usage
	if c.Tron {
		t.FeeReserved = d.FeeCeiling
	}
	t.PendingHash, t.PendingKind, t.PendingRows = hash, plan.kind, slices.Clone(plan.rows)
	if plan.kind == distributionRevoke {
		t.RevokeHash = hash
		t.Message = "撤销授权等待确认"
	}
	for _, index := range plan.rows {
		row := &t.Rows[index]
		*row = row.forAttempt()
		row.Message = "等待链上确认"
		switch plan.kind {
		case "rental":
			row.State, row.RentalHash, row.RentalBase, row.RentalPaidAt = "renting", hash, plan.delegated, at
			row.RentalAddress, row.RentalAmount = d.To, d.Amount
		case distributionApprove:
			row.State, row.ApprovalHash = "checking", hash
		default:
			row.State, row.Hash = "sending", hash
			row.Attempts++
		}
		if len(plan.rows) == 1 {
			row.Fee = d.FeeCeiling
			if !c.Tron {
				row.Fee = display(planCost(d), 18)
			}
		} else {
			row.Fee = "整组 " + display(planCost(d), 18)
		}
	}
	if !s.batchActive(ctx, r) {
		return Entry{}, errors.New("任务授权已失效，请重新核对")
	}
	return entry, s.saveBatch(i, t, &entry)
}
