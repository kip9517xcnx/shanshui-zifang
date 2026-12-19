package wallet

import (
	"context"
	"crypto/ecdsa"
	"errors"
	"math/big"
	"sync/atomic"
	"time"
)

// The OS lock event must invalidate all grants immediately, even when a
// different wallet is waiting for a node while holding the service mutex.
var paymentEpoch atomic.Uint64

func InvalidatePaymentGrants() { paymentEpoch.Add(1) }

var errPaymentInvalidated = errors.New("锁屏后请重新核对转账")

func (q Command) checkPayment(ctx context.Context) error {
	if q.epoch != paymentEpoch.Load() {
		return errPaymentInvalidated
	}
	return ctx.Err()
}

// A paired grant can only complete the exact payment reviewed with the rental.
// The grant and its signing key never enter the encrypted journal or the view.
type pairedPayment struct {
	epoch   uint64
	intent  Intent
	hash    string
	expires int64
	limit   string
	key     *ecdsa.PrivateKey
	timer   *time.Timer
}

func (s *Session) clearPaired() {
	if p := s.paired; p != nil {
		p.timer.Stop()
		wipeKey(p.key)
		s.paired = nil
	}
}
func (s *Session) clearSingleUse() {
	s.clearPaired()
	s.revokeQuick()
	s.draft = nil
}
func (s *Session) clearAuthorizations() {
	s.clearSingleUse()
	for id := range s.runs {
		s.endBatch(id)
	}
}
func (p *Service) RevokePayments() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, m := range p.opened {
		m.s.mu.Lock()
		m.s.clearAuthorizations()
		m.s.mu.Unlock()
	}
}
func (s *Session) pairMatches(d *draft) bool {
	p := s.paired
	if p == nil || p.epoch != paymentEpoch.Load() || p.hash == "" || p.hash != d.rentalHash || p.expires <= nowMS() || p.intent != d.Intent || d.Tron == nil || d.Tron.Resources.Energy < d.Tron.Energy || d.Tron.ShortTRX {
		return false
	}
	limit, err := parseAmount(p.limit, 6)
	fee, feeErr := parseAmount(d.FeeCeiling, 6)
	if err != nil || feeErr != nil || fee.Cmp(limit) != 0 {
		return false
	}
	for i := len(s.vault.data.Payments) - 1; i >= 0; i-- {
		entry := s.vault.data.Payments[i]
		if entry.Hash == p.hash && entry.AccountIndex == s.vault.data.Active && entry.Network == d.Network {
			return entry.State == "confirmed" && entry.Rental == nil
		}
	}
	return false
}
func (s *Session) signPayment(ctx context.Context, d *draft, c node, q Command) ([]byte, string, error) {
	if err := q.checkPayment(ctx); err != nil {
		return nil, "", err
	}
	if s.vault.data.PIN.Failures >= pinLimit {
		s.clearAuthorizations()
		return nil, "", errors.New("支付 PIN 已锁定，请使用钱包密码重设")
	}
	if q.UsePaired {
		if !s.pairMatches(d) || !d.Authorized || q.UseQuick {
			return nil, "", errors.New("配套支付授权已失效，请重新确认转账")
		}
		defer s.clearPaired()
		return signWithKey(d, c, s.paired.key)
	}
	if d.linked == nil {
		if q.UseQuick {
			if !d.QuickAllowed || d.rental != nil || d.rentalHash != "" {
				return nil, "", errors.New("请重新核对免密条件")
			}
			return s.signQuick(d, c)
		}
		return s.sign(d, c, q.PIN)
	}
	s.clearPaired()
	p := &pairedPayment{epoch: q.epoch, intent: d.linked.Intent, limit: d.linked.FeeCeiling, expires: time.Now().Add(5 * time.Minute).UnixMilli()}
	var raw []byte
	var hash string
	var err error
	if q.UseQuick {
		if !d.QuickAllowed || !s.quickRentalAllowed(d.linked, d) {
			return nil, "", errors.New("免密租赁授权已失效，请重新报价")
		}
		key := s.quick.key
		p.key = &ecdsa.PrivateKey{PublicKey: key.PublicKey, D: new(big.Int).Set(key.D)}
		raw, hash, err = s.signQuickRental(d.linked, d, c)
	} else {
		seed, openErr := s.paymentSeed(q.PIN)
		if openErr != nil {
			return nil, "", openErr
		}
		p.key, err = deriveKey(seed, true, s.vault.data.Active)
		clear(seed)
		if err != nil {
			return nil, "", err
		}
		if err := q.checkPayment(ctx); err != nil {
			wipeKey(p.key)
			return nil, "", err
		}
		if min(d.Expires, d.linked.Expires) <= nowMS() {
			wipeKey(p.key)
			return nil, "", errors.New("配套转账报价已过期，请重新估算")
		}
		raw, hash, err = signWithKey(d, c, p.key)
	}
	if err != nil {
		wipeKey(p.key)
		return nil, "", err
	}
	s.paired = p
	p.timer = time.AfterFunc(time.Until(time.UnixMilli(p.expires)), func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.paired == p {
			s.clearPaired()
		}
	})
	return raw, hash, nil
}
