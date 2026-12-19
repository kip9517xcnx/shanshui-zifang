package wallet

import (
	"cmp"
	"errors"
	"fmt"
	"slices"
)

// RentalTier is a single fixed-price energy package from a batch's reviewed list.
type RentalTier struct {
	Energy          int64
	Address, Amount string
}

func normalizeRentalTiers(tiers []RentalTier, owner string) ([]RentalTier, error) {
	if len(tiers) == 0 {
		return nil, nil
	}
	if len(tiers) > 8 {
		return nil, errors.New("批量任务最多可设置 8 档能量套餐")
	}
	normalized := slices.Clone(tiers)
	for i := range normalized {
		tier := &normalized[i]
		if tier.Energy <= 0 || tier.Energy > 1_000_000_000 {
			return nil, fmt.Errorf("第 %d 档能量超出可估算范围", i+1)
		}
		addr, _, err := recipient(tier.Address, true)
		if err != nil || addr == owner {
			return nil, fmt.Errorf("第 %d 档租金收款地址无效或为当前付款地址", i+1)
		}
		sun, err := parseAmount(tier.Amount, 6)
		if err != nil || !sun.IsInt64() {
			return nil, fmt.Errorf("第 %d 档租金须为有效的正数，最多 6 位小数", i+1)
		}
		tier.Address, tier.Amount = addr, display(sun, 6)
	}
	slices.SortFunc(normalized, func(a, b RentalTier) int { return cmp.Compare(a.Energy, b.Energy) })
	for i := 1; i < len(normalized); i++ {
		if normalized[i].Energy == normalized[i-1].Energy {
			return nil, fmt.Errorf("能量 %d 的套餐重复，请保留一档", normalized[i].Energy)
		}
	}
	return normalized, nil
}

// Compare the full price of a single sufficient package in SUN. A more generous
// package can cost less than a smaller one. Ties favor the smaller capacity.
func pickRentalTier(tiers []RentalTier, energy int64) (RentalTier, error) {
	if energy <= 0 {
		return RentalTier{}, errors.New("本笔所需能量无效，已停止租用")
	}
	var selected RentalTier
	var best int64
	for _, tier := range tiers {
		if tier.Energy < energy {
			continue
		}
		sun, err := parseAmount(tier.Amount, 6)
		if err != nil || !sun.IsInt64() {
			return RentalTier{}, errors.New("能量套餐租金无效，请重新核对")
		}
		price := sun.Int64()
		if best == 0 || price < best || (price == best && tier.Energy < selected.Energy) {
			selected, best = tier, price
		}
	}
	if best == 0 {
		return RentalTier{}, fmt.Errorf("本笔需要 %d 能量，现有套餐容量不足，已停止租用", energy)
	}
	return selected, nil
}
