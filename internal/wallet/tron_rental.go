package wallet

import (
	"context"
	"errors"
)

type RentalPreset struct {
	Address, Amount string
	Auto            bool
}

// A pending rental is stored on the actual signed TRX payment, before broadcast.
type rentalWait struct {
	DelegatedBefore, Required int64
	TransferSubmitted         bool `json:",omitempty"` // The reviewed token transfer was signed with sufficient energy.
}

func (s *Session) rentalPreset() *RentalPreset {
	d := s.vault.data
	if p, ok := d.Rentals[d.cacheKey(s.network.ID)]; ok {
		return &p
	}
	return nil
}
func (s *Session) waitingRental() int {
	d := s.vault.data
	for i := len(d.Payments) - 1; i >= 0; i-- {
		p := &d.Payments[i]
		if p.Network == s.network.ID && p.AccountIndex == d.Active && p.Rental != nil {
			return i
		}
	}
	return -1
}
func (s *Session) setRental(q Command) (View, error) {
	var preset RentalPreset
	if q.Action != "clear-rental" {
		addr, _, err := recipient(q.To, true)
		if err != nil {
			return View{}, err
		}
		if addr == s.vault.addresses.TRON {
			return View{}, errors.New("租金收款地址不能是当前付款地址")
		}
		sun, err := parseAmount(q.Amount, 6)
		if err != nil {
			return View{}, err
		}
		if !sun.IsInt64() {
			return View{}, errors.New("租金超出 TRX 金额范围")
		}
		preset = RentalPreset{Address: addr, Amount: display(sun, 6), Auto: q.Auto}
	}
	if err := s.vault.change(func(d *accountState) {
		k := d.cacheKey(q.Network)
		if preset.Address == "" {
			delete(d.Rentals, k)
			return
		}
		if d.Rentals == nil {
			d.Rentals = map[string]RentalPreset{}
		}
		d.Rentals[k] = preset
	}); err != nil {
		return View{}, err
	}
	s.draft = nil
	return s.view()
}
func (s *Session) quoteRental(ctx context.Context, c node, q Command) (Quote, error) {
	s.draft = nil
	p := s.rentalPreset()
	if p == nil {
		return Quote{}, errors.New("请先设置租金收款地址和每次金额")
	}
	if s.waitingRental() >= 0 {
		return Quote{}, errors.New("已有租金付款，请查看原交易并检查能量")
	}
	if q.Energy < 0 {
		return Quote{}, errors.New("所需能量无效")
	}
	quote, err := s.prepare(ctx, c, Command{Asset: "native", To: p.Address, Amount: p.Amount})
	if err != nil {
		return Quote{}, err
	}
	res := quote.Tron.Resources
	if q.Energy > 0 && res.Energy >= q.Energy {
		s.draft = nil
		return Quote{}, errors.New("当前能量已足够，请返回转账重新估算")
	}
	s.draft.rental = &rentalWait{Required: q.Energy}
	return quote, nil
}
func (s *Session) checkRentalBeforeSigning(ctx context.Context, c node, d *draft) error {
	if d.Tron.ShortTRX {
		return errors.New("TRX 不足以支付当前转账费用，请先租用能量并重新估算")
	}
	if d.rental != nil {
		if d.rental.Required > 0 {
			r, err := c.tronResources(ctx, d.From)
			if err != nil {
				return err
			}
			if r.Energy >= d.rental.Required {
				return errors.New("当前能量已足够，请返回转账重新估算")
			}
		}
		owner, err := c.account(ctx, d.From)
		if err != nil {
			return err
		}
		d.rental.DelegatedBefore = owner.receivedEnergyStake()
	} else if p := s.rentalPreset(); d.Tron.Energy > 0 && (d.rentalHash != "" || (p != nil && p.Auto)) {
		r, err := c.tronResources(ctx, d.From)
		if err != nil {
			return err
		}
		if r.Energy < d.Tron.Energy {
			return errors.New("可用能量不足，请重新估算转账费用")
		}
	}
	return nil
}
func (p *Entry) settleRental(res *TronResources, delegated int64) {
	if p.Rental == nil {
		return
	}
	switch p.State {
	case "confirmed":
		// Available energy can recover on its own. Also observe additional inbound stake.
		// The provider may already have reclaimed the energy used by the linked transfer.
		if p.Rental.TransferSubmitted || (res != nil && res.At >= p.At && delegated > p.Rental.DelegatedBefore && res.Energy >= max(1, p.Rental.Required)) {
			p.Rental = nil
		}
	case "failed", "expired", "replaced", "unverified":
		p.Rental = nil
	}
}
func (s *Session) checkRental(ctx context.Context, c node, hash string) (View, error) {
	i := s.waitingRental()
	if i < 0 {
		return s.view()
	}
	before := s.vault.data.Payments[i]
	p := before
	if p.Hash != hash {
		return View{}, errors.New("租金交易已切换")
	}
	if err := c.verify(ctx); err != nil {
		return View{}, err
	}
	if p.State != "confirmed" {
		state, err := c.receipt(ctx, p)
		if err != nil {
			return View{}, err
		}
		if state != "unknown" {
			updatePayment(&p, state)
		}
	}
	res, err := c.tronResources(ctx, p.From)
	if err != nil {
		return View{}, err
	}
	var delegated int64
	if p.State == "confirmed" {
		owner, err := c.account(ctx, p.From)
		if err != nil {
			return View{}, err
		}
		delegated = owner.receivedEnergyStake()
	}
	p.settleRental(&res, delegated)
	// A waiting dialog polls the node; only rewrite the encrypted wallet when something changed.
	cache := s.vault.data.Cache[s.vault.data.cacheKey(c.ID)].Resources
	if cache != nil && before.State == p.State && before.Rental == p.Rental {
		observed := res
		observed.At = cache.At
		if observed == *cache {
			return s.view()
		}
	}
	err = s.vault.change(func(d *accountState) {
		d.Payments[i] = p
		k := d.cacheKey(c.ID)
		snap := d.Cache[k]
		snap.Resources = &res
		d.Cache[k] = snap
	})
	if err != nil {
		return View{}, err
	}
	return s.view()
}
func (s *Session) finishRental(hash string) (View, error) {
	i := s.waitingRental()
	if i < 0 {
		return s.view()
	}
	p := s.vault.data.Payments[i]
	if p.Hash != hash || p.State != "confirmed" {
		return View{}, errors.New("请先确认原租金交易的链上结果")
	}
	if err := s.vault.change(func(d *accountState) { d.Payments[i].Rental = nil }); err != nil {
		return View{}, err
	}
	return s.view()
}
