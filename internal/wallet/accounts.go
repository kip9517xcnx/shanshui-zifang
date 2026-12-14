package wallet

import (
	"errors"
	"fmt"
	"maps"
	"strings"

	"github.com/btcsuite/btcd/btcutil/hdkeychain"
	"github.com/btcsuite/btcd/chaincfg"
	"github.com/ethereum/go-ethereum/crypto"
	"github.com/fbsobreira/gotron-sdk/pkg/address"
)

// Only the public change branches remain in the unlocked session. They derive
// receive addresses at any index without retaining a signing key or mnemonic.
type publicBranches [2]*hdkeychain.ExtendedKey

func (s secret) publicBranches() (publicBranches, error) {
	var branches publicBranches
	seed := s.seed()
	defer clear(seed)
	master, err := hdkeychain.NewMaster(seed, &chaincfg.MainNetParams)
	if err != nil {
		return branches, err
	}
	defer master.Zero()
	for i, coin := range []uint32{60, 195} {
		const h = hdkeychain.HardenedKeyStart
		key := master
		for _, step := range []uint32{44 + h, coin + h, h, 0} {
			child, err := key.Derive(step)
			if key != master {
				key.Zero()
			}
			if err != nil {
				return branches, err
			}
			key = child
		}
		pub, err := key.Neuter()
		// Neuter shares buffers with its private parent. Copy the public encoding
		// before erasing that parent.
		if err == nil {
			branches[i], err = hdkeychain.NewKeyFromString(pub.String())
		}
		key.Zero()
		if err != nil {
			return branches, err
		}
	}
	return branches, nil
}
func (branches publicBranches) at(index uint32) (Addresses, error) {
	var out Addresses
	for i, parent := range branches {
		child, err := parent.Derive(index)
		if err != nil {
			return Addresses{}, err
		}
		pub, err := child.ECPubKey()
		if err != nil {
			return Addresses{}, err
		}
		if i == 0 {
			out.EVM = crypto.PubkeyToAddress(*pub.ToECDSA()).Hex()
		} else {
			out.TRON = address.PubkeyToAddress(*pub.ToECDSA()).String()
		}
	}
	return out, nil
}

func (d accountState) cacheKey(network string) string {
	// Original journals used network IDs for their first address.
	if d.Active == 0 {
		return network
	}
	return fmt.Sprintf("%d/%s", d.Active, network)
}

func (v *Vault) selectChild(number uint32, add bool) error {
	count := v.data.Count
	if add {
		if count >= hdkeychain.HardenedKeyStart {
			return errors.New("账户编号已达派生上限")
		}
		count++
		number = count
	}
	if number == 0 || number > count {
		return errors.New("账户编号超出范围")
	}
	index := number - 1
	addresses, err := v.branches.at(index)
	if err != nil {
		return err
	}
	if err = v.change(func(d *accountState) { d.Active = index; d.Count = count }); err != nil {
		return err
	}
	v.addresses = addresses
	return nil
}

func (v *Vault) renameChild(number uint32, name string) error {
	if number == 0 || number > v.data.Count {
		return errors.New("账户编号超出范围")
	}
	name = strings.TrimSpace(name)
	if name != "" && !validLabel(name, 60) {
		return errors.New("账户名称最多 60 个字符，请使用可显示的文字")
	}
	if v.data.AccountNames[number] == name {
		return nil
	}
	names := make(map[uint32]string, len(v.data.AccountNames))
	maps.Copy(names, v.data.AccountNames)
	if name == "" {
		delete(names, number)
	} else {
		names[number] = name
	}
	return v.change(func(d *accountState) { d.AccountNames = names })
}
