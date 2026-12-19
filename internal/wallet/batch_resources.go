package wallet

import (
	"context"
	"errors"
	"math/big"
)

// TRON attributes consumed energy to the sending account and contract origin.
// The sender's own and delegated energy share one quota.
type TronPaymentResources struct {
	EnergyTotal, EnergyUsed, OriginEnergy int64
	EnergyFee, BandwidthFee               string
}

func (r tronResourceReceipt) paymentResources(fee string) *TronPaymentResources {
	if fee == "" || r.EnergyTotal <= 0 || min(r.OriginEnergy, r.EnergyUsage, r.EnergyFee, r.NetFee) < 0 || r.OriginEnergy > r.EnergyTotal || r.EnergyUsage > r.EnergyTotal-r.OriginEnergy {
		return nil
	}
	// A missing split must not look like zero burn. The two known fees must
	// account for the full amount before reporting the breakdown.
	shortfall := r.EnergyUsage < r.EnergyTotal-r.OriginEnergy
	charged := new(big.Int).Add(big.NewInt(r.NetFee), big.NewInt(r.EnergyFee))
	if shortfall != (r.EnergyFee > 0) || display(charged, 6) != fee {
		return nil
	}
	return &TronPaymentResources{EnergyTotal: r.EnergyTotal, EnergyUsed: r.EnergyUsage, OriginEnergy: r.OriginEnergy, EnergyFee: display(big.NewInt(r.EnergyFee), 6), BandwidthFee: display(big.NewInt(r.NetFee), 6)}
}

// Build the index once for a batch-list response. The journal owns the actual
// fee per transaction. A retry only changes which hashes the row references.
func (s *Session) batchReceipts() map[string]*Entry {
	if !s.network.Tron {
		return nil
	}
	d := &s.vault.data
	receipts := make(map[string]*Entry)
	for j := range d.Payments {
		p := &d.Payments[j]
		if p.AccountIndex != d.Active || p.Network != s.network.ID || p.TaskID == "" || p.Hash == "" {
			continue
		}
		if p.State == "expired" || p.BatchFee != "" && (p.State == "confirmed" || p.State == "failed") {
			receipts[p.Hash] = p
		}
	}
	return receipts
}

func (t BatchTask) withReceipts(receipts map[string]*Entry) BatchTask {
	if t.Mode != "rent" {
		return t
	}
	if p := receipts[t.PendingHash]; t.State == "stopped" && p != nil && p.State == "expired" && t.ownsPayment(p) {
		t.PendingExpired = true
	}
	for index := range t.Rows {
		row := &t.Rows[index]
		if p := receipts[row.RentalHash]; p != nil && p.State != "expired" && t.ownsPayment(p) && p.Asset == "native" && p.Hash != t.PendingHash {
			row.RentalFee = p.BatchFee
		}
		if p := receipts[row.Hash]; p != nil && p.State != "expired" && t.ownsPayment(p) && p.Asset == tronUSDT.key() && p.Hash != t.PendingHash {
			row.TransferFee, row.Resources = p.BatchFee, p.BatchResources
		}
	}
	return t
}

// This command reads only the transaction selected in the authenticated
// journal. No supplied hash, signature or authorization is used.
func (s *Session) batchResources(ctx context.Context, c node, i int, t BatchTask, offset uint32) error {
	if !c.Tron || t.Mode != "rent" || t.PendingHash != "" || offset >= uint32(len(t.Rows)) {
		return errors.New("请先核实任务中的原交易")
	}
	row := t.Rows[offset]
	if row.Hash == "" || (row.State != "confirmed" && row.State != "failed") {
		return errors.New("该明细尚无可核对的转账回执")
	}
	for j := range s.vault.data.Payments {
		p := s.vault.data.Payments[j]
		if !t.ownsPayment(&p) || p.Hash != row.Hash || p.State != row.State || p.Asset != tronUSDT.key() || p.To != row.To || p.Amount != row.Amount {
			continue
		}
		if p.BatchResources != nil && p.BatchFee != "" {
			return nil
		}
		if err := c.verify(ctx); err != nil {
			return err
		}
		previous := p.BatchFee
		state, err := c.receipt(ctx, &p)
		if err != nil {
			return err
		}
		if state != row.State || p.BatchFee == "" {
			return errors.New("原交易回执尚未核实，请稍后再试")
		}
		if previous != "" && previous != p.BatchFee {
			return s.disputeBatchFee(i, t, p)
		}
		if p.BatchResources == nil {
			return errors.New("节点未提供完整的能量和带宽明细，请稍后再试")
		}
		return s.vault.change(func(d *accountState) {
			d.Payments[j].BatchFee = p.BatchFee
			d.Payments[j].BatchResources = p.BatchResources
			t.tronFeeSummary(d.Payments)
			t.Revision++
			d.Batches[i] = t
		})
	}
	return errors.New("找不到对应的原转账记录")
}
