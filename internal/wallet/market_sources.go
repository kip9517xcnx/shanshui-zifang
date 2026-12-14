package wallet

import (
	"context"
	"encoding/json"
	"maps"
	"math/big"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	tetherMarket  = "coingecko:tether"
	nativeAddress = "0x0000000000000000000000000000000000000000"
)

type nativeMarket struct{ reference, pair string }

var nativeMarkets = map[string]nativeMarket{
	"ethereum": {"coingecko:ethereum", "ETHUSDT"},
	"base":     {"coingecko:ethereum", "ETHUSDT"},
	"bsc":      {"coingecko:binancecoin", "BNBUSDT"},
	"polygon":  {"coingecko:polygon-ecosystem-token", "POLUSDT"},
	"tron":     {"coingecko:tron", "TRXUSDT"},
}

// Use catalog identities for native coins and the chain/contract for tokens.
// The ticker on an imported contract is display text only.
func marketID(n Network, a Asset) string {
	if n.Test {
		return ""
	}
	contract := a.key()
	if a.Contract == "" {
		if m, ok := nativeMarkets[n.ID]; ok {
			return m.reference
		}
		contract = nativeAddress
	} else {
		if (n.ID == "ethereum" && contract == ethUSDT.key()) || (n.ID == "tron" && contract == tronUSDT.key()) {
			return tetherMarket
		}
		if contract == nativeAddress || contract == "0xeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeeee" {
			return ""
		}
	}
	if n.Tron {
		return "tron:" + contract
	}
	return strconv.FormatInt(n.ChainID, 10) + ":" + contract
}

func marketIDs(networks []Network) []string {
	ids := map[string]bool{}
	for _, n := range networks {
		for _, a := range n.Assets {
			if id := marketID(n, a); id != "" {
				ids[id] = true
			}
		}
	}
	if len(ids) == 0 {
		return nil
	}
	delete(ids, tetherMarket)
	return append([]string{tetherMarket}, slices.Sorted(maps.Keys(ids))...)
}

type marketPoint struct {
	value *big.Rat
	at    int64
}

func marketPointAt(value string, at, now int64) marketPoint {
	// Bound decimal input before exact parsing (providers may use scientific notation).
	if at < now-marketMaxAge.Milliseconds() || at > now+time.Minute.Milliseconds() || len(value) > 96 {
		return marketPoint{}
	}
	if n, err := strconv.ParseFloat(value, 64); err != nil || !(n > 0) {
		return marketPoint{}
	}
	v, ok := new(big.Rat).SetString(value)
	if !ok {
		return marketPoint{}
	}
	return marketPoint{v, at}
}

func spotPrices(ctx context.Context, c node, ids []string) map[string]marketPoint {
	pairs := map[string]string{}
	for _, m := range nativeMarkets {
		if slices.Contains(ids, m.reference) {
			pairs[m.pair] = m.reference
		}
	}
	if len(pairs) == 0 {
		return nil
	}
	symbols := slices.Sorted(maps.Keys(pairs))
	parameter, _ := json.Marshal(symbols)
	endpoint := "https://data-api.binance.vision/api/v3/ticker/24hr?type=MINI&symbols=" + url.QueryEscape(string(parameter))
	var reply []struct {
		Symbol, LastPrice string
		CloseTime         int64
	}
	if err := c.json(ctx, http.MethodGet, endpoint, nil, &reply); err != nil {
		return nil
	}
	out := map[string]marketPoint{}
	now := nowMS()
	for _, tick := range reply {
		if id, ok := pairs[tick.Symbol]; ok {
			out[id] = marketPointAt(tick.LastPrice, tick.CloseTime, now)
		}
	}
	return out
}

func referencePrices(ctx context.Context, c node, ids []string) map[string]marketPoint {
	out := map[string]marketPoint{}
	for batch := range slices.Chunk(ids, 40) {
		if ctx.Err() != nil {
			break
		}
		var reply struct {
			Coins map[string]struct {
				Price      json.Number
				Timestamp  int64
				Confidence float64
			}
		}
		endpoint := "https://coins.llama.fi/prices/current/" + strings.Join(batch, ",")
		if err := c.json(ctx, http.MethodGet, endpoint, nil, &reply); err != nil {
			if batch[0] == tetherMarket {
				break
			}
			continue
		}
		now := nowMS()
		for _, id := range batch {
			q := reply.Coins[id]
			if q.Confidence >= 0.9 && q.Confidence <= 1 {
				out[id] = marketPointAt(q.Price.String(), q.Timestamp*1000, now)
			}
		}
	}
	return out
}

func fetchMarket(ctx context.Context, client *http.Client, ids []string) map[string]marketQuote {
	c := node{http: client}
	spotDone := make(chan map[string]marketPoint, 1)
	go func() { spotDone <- spotPrices(ctx, c, ids) }()
	refs := referencePrices(ctx, c, ids)
	spot := <-spotDone
	fx := refs[tetherMarket]
	if fx.value == nil {
		return nil
	}
	out := make(map[string]marketQuote, len(ids))
	for _, id := range ids {
		p := spot[id]
		if p.value == nil {
			usd := refs[id]
			if usd.value == nil {
				continue
			}
			// A contract with only a USD reference has an implied USDT cross-rate.
			p = marketPoint{new(big.Rat).Quo(usd.value, fx.value), usd.at}
		}
		out[id] = marketQuote{p.value, fx.value, min(p.at, fx.at)}
	}
	return out
}
