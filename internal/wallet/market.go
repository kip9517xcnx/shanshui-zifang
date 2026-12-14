package wallet

import (
	"context"
	"math/big"
	"time"
)

const (
	marketRefresh = 5 * time.Minute
	marketMaxAge  = 30 * time.Minute
)

type marketQuote struct {
	assetUSDT, usdtUSD *big.Rat
	at                 int64
}
type marketCache struct {
	next    int64
	running bool
	quotes  map[string]marketQuote
}
type USDEstimate struct {
	USD, AssetUSDT, USDTUSD string
	At                      int64
	UnderCent               bool `json:",omitempty"`
}

func (m marketCache) estimates(n Network, balances map[string]Balance, now int64) map[string]USDEstimate {
	var out map[string]USDEstimate
	for _, a := range n.Assets {
		key := a.key()
		q, ok := m.quotes[marketID(n, a)]
		if !ok || q.at < now-marketMaxAge.Milliseconds() {
			continue
		}
		quantity, ok := new(big.Rat).SetString(balances[key].Value)
		if !ok || quantity.Sign() < 0 {
			continue
		}
		amount := quantity.Mul(quantity, q.assetUSDT)
		amount.Mul(amount, q.usdtUSD)
		if out == nil {
			out = map[string]USDEstimate{}
		}
		out[key] = USDEstimate{
			USD: amount.FloatString(2), At: q.at,
			UnderCent: amount.Sign() > 0 && amount.Cmp(big.NewRat(1, 100)) < 0,
			AssetUSDT: new(big.Float).SetRat(q.assetUSDT).Text('g', 10),
			USDTUSD:   new(big.Float).SetRat(q.usdtUSD).Text('g', 10),
		}
	}
	return out
}

// Called by the scan worker under the session lock. Prices use the same route,
// but a slow price service must not hold up balances, signing or account changes.
func (w *monitor) pollMarket(ctx context.Context, networks []Network) {
	s := w.s
	now := nowMS()
	if s.market.running || now < s.market.next {
		return
	}
	s.market.next = now + marketRefresh.Milliseconds()
	ids := marketIDs(networks)
	if len(ids) == 0 {
		return
	}
	s.market.running = true
	client, route := s.client, s.routeContext
	w.priceTasks.Go(func() {
		readCtx, end := context.WithCancel(ctx)
		stopRoute := context.AfterFunc(route, end)
		if route.Err() != nil {
			end()
		}
		quotes := fetchMarket(readCtx, client, ids)
		stopRoute()
		end()
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.routeContext != route || route.Err() != nil {
			return
		}
		s.market.running = false
		if quotes != nil {
			s.market.quotes = quotes
		} else if s.market.next != 0 {
			s.market.next = nowMS() + time.Minute.Milliseconds()
		}
	})
}
