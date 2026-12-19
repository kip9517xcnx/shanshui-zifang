package wallet

import (
	"maps"
	"math/big"
	"time"
)

// Only the latest local calendar day is needed per account and network.
// Store integer token units and sun. Never mutate the journal's big.Ints.
type quickUsage struct {
	Day          string
	USDT, Rental *big.Int
}

func (d *accountState) dailyUsage(network string, now time.Time) (quickUsage, bool) {
	day := now.Format(time.DateOnly)
	previous, exists := d.QuickUsage[d.cacheKey(network)]
	if !exists || previous.Day < day {
		return quickUsage{Day: day, USDT: new(big.Int), Rental: new(big.Int)}, true
	}
	// Moving the clock back must not grant a second budget for a past day.
	if previous.Day > day || previous.USDT == nil || previous.Rental == nil || previous.USDT.Sign() < 0 || previous.Rental.Sign() < 0 {
		return quickUsage{}, false
	}
	return previous, true
}

func remainingQuick(limit, used *big.Int) *big.Int {
	if used.Cmp(limit) >= 0 {
		return new(big.Int)
	}
	return new(big.Int).Sub(limit, used)
}

// Vault.change starts with a shallow copy. Replace the map only when a quick
// payment is journaled, so a failed write cannot spend the in-memory budget.
func (d *accountState) recordQuick(network string, usage quickUsage) {
	d.QuickUsage = maps.Clone(d.QuickUsage)
	if d.QuickUsage == nil {
		d.QuickUsage = make(map[string]quickUsage)
	}
	d.QuickUsage[d.cacheKey(network)] = usage
}
