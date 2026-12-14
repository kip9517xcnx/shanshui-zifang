package wallet

import (
	"context"
	"errors"
	"fmt"
	"time"
)

const walletHistoryPageSize = 100

type HistoryPage struct {
	History []Activity
	Offset  uint32
	Total   uint32
	Open    Account
	Number  uint32
	Network string
}

// historyPage serves archived rows from the encrypted local cache. It remains
// available offline and returns only the requested slice to bound stream frames.
func (s *Session) historyPage(q Command) (HistoryPage, error) {
	rows := s.vault.data.Cache[s.vault.data.cacheKey(q.Network)].History
	start := min(int(q.Offset), len(rows))
	limit := int(q.Limit)
	if limit <= 0 || limit > walletHistoryPageSize {
		limit = walletHistoryPageSize
	}
	end := min(start+limit, len(rows))
	return HistoryPage{
		History: append([]Activity(nil), rows[start:end]...),
		Offset:  uint32(start),
		Total:   uint32(len(rows)),
		Open:    s.vault.account,
		Number:  s.vault.data.Active + 1,
		Network: s.network.ID,
	}, nil
}

// This synchronous command remains available to older clients. The desktop
// uses the independent archive worker. Both paths save verified ranges with
// their rows and use the same completion markers.
func (s *Session) olderHistory(ctx context.Context, c node) (View, error) {
	v := s.vault
	key := v.data.cacheKey(c.ID)
	snap := v.data.Cache[key]
	if c.archiveComplete(snap) {
		return s.view()
	}
	if s.routeContext == nil {
		return View{}, context.Canceled
	}
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	stopRoute := context.AfterFunc(s.routeContext, cancel)
	defer stopRoute()
	if s.routeContext.Err() != nil {
		cancel()
	}
	if err := c.verify(ctx); err != nil {
		return View{}, err
	}
	owner := v.addresses.forNetwork(c.Network)
	before := snap
	var partial error
	_, deposits := c.depositAsset()
	if deposits {
		_, _, err := c.syncIncoming(ctx, owner, &snap)
		if err != nil {
			partial = fmt.Errorf("稳定币入账：%w", err)
		}
	}
	if !c.genericArchiveComplete(snap) {
		pageCtx := ctx
		if deposits {
			var cancelPage context.CancelFunc
			pageCtx, cancelPage = context.WithTimeout(ctx, 15*time.Second)
			defer cancelPage()
		}
		_, err := c.backfillHistory(pageCtx, owner, &snap)
		if err != nil {
			partial = errors.Join(partial, fmt.Errorf("账户活动：%w", err))
		}
	}
	if partial != nil && before.HistoryAt == snap.HistoryAt {
		return View{}, partial
	}
	if err := ctx.Err(); err != nil {
		return View{}, err
	}
	snap.markLedgerChange(before.History)
	snap.ArchiveCheckedAt = nowMS()
	c.recordArchiveFirst(&snap)
	if err := v.change(func(d *accountState) { d.Cache[key] = snap }); err != nil {
		return View{}, err
	}
	out, err := s.view()
	_, additions := mergeHistory(before.History, snap.History)
	out.OlderAdded = len(additions)
	if partial != nil {
		out.OlderNotice = partial.Error()
	}
	return out, err
}
