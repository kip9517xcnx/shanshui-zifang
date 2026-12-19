package wallet

import (
	"errors"
	"fmt"

	"github.com/shanshuiapi/shanshui-zifang/internal/portablevault"
)

const pinLimit = 5

// The PIN envelope is stored only inside the mnemonic-protected journal.
// Opening the wallet keeps its public branches and ciphertext in memory.
type paymentPIN struct {
	Box      []byte
	Failures int
}

func validPIN(pin string) bool {
	if len(pin) != 6 {
		return false
	}
	for i := range len(pin) {
		if pin[i] < '0' || pin[i] > '9' {
			return false
		}
	}
	return true
}
func (v *Vault) setPIN(password, pin string) error {
	if !validPIN(pin) {
		return errors.New("支付 PIN 须为 6 位数字")
	}
	key, err := openSecret(v.file.Keys, password)
	if err != nil {
		return err
	}
	defer key.clear()
	seed := key.seed()
	defer clear(seed)
	box, err := portablevault.SealPassword(seed, pin, portablevault.DefaultParams())
	if err != nil {
		return err
	}
	return v.change(func(d *accountState) { d.PIN = paymentPIN{Box: box} })
}

// Every PIN entry shares the wallet's failure counter. Drop all derived keys
// as soon as the last attempt fails, even if the caller never refreshes a view.
func (s *Session) paymentSeed(pin string) ([]byte, error) {
	seed, err := s.vault.paymentSeed(pin)
	if err != nil && s.vault.data.PIN.Failures >= pinLimit {
		s.clearAuthorizations()
	}
	return seed, err
}

func (v *Vault) paymentSeed(pin string) ([]byte, error) {
	p := v.data.PIN
	if len(p.Box) == 0 {
		return nil, errors.New("请先设置支付 PIN")
	}
	if p.Failures >= pinLimit {
		return nil, errors.New("支付 PIN 已锁定，请使用钱包密码重设")
	}
	if !validPIN(pin) {
		return nil, errors.New("请输入 6 位支付 PIN")
	}
	box, seed, err := portablevault.OpenSession(p.Box, pin)
	if err != nil {
		if !errors.Is(err, portablevault.ErrInvalidPassword) {
			return nil, errors.New("支付凭据无法读取，请使用钱包密码重设")
		}
		if err = v.change(func(d *accountState) { d.PIN.Failures++ }); err != nil {
			return nil, err
		}
		left := pinLimit - v.data.PIN.Failures
		if left == 0 {
			return nil, errors.New("支付 PIN 已锁定，请使用钱包密码重设")
		}
		return nil, fmt.Errorf("支付 PIN 不正确，还可尝试 %d 次", left)
	}
	defer box.Close()
	upgraded, nextBox, err := box.UpgradeKDF(pin)
	nextBox.Close()
	if err != nil {
		logKDFRetry(err)
	}
	if upgraded != nil || p.Failures != 0 {
		if err = v.change(func(d *accountState) {
			d.PIN.Failures = 0
			if upgraded != nil {
				d.PIN.Box = upgraded
			}
		}); err != nil {
			if p.Failures != 0 {
				clear(seed)
				return nil, err
			}
			logKDFRetry(err)
		}
	}
	return seed, nil
}
