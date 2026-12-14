package wallet

import (
	"context"
	"strings"
	"time"
)

const bscDepositVersion = 2

func (d *accountState) migrateBSCDeposits() {
	if d.BSCDepositVersion >= bscDepositVersion {
		return
	}
	for key, snap := range d.Cache {
		if (key != "bsc" && !strings.HasSuffix(key, "/bsc")) || snap.IncomingStart == 0 {
			continue
		}
		if d.BSCDepositVersion == 0 {
			// The earliest journals also trusted empty historical RPC pages.
			// Their existing reverse replay already includes the live range.
			prefix := snap.IncomingArchiveThrough
			snap.resetIncoming()
			snap.IncomingArchiveThrough = prefix
		} else {
			// Version 1 verified the archive but could accept an empty final
			// live page after a restart. Freeze its upper bound before polling.
			if snap.IncomingAnchor <= 0 || snap.IncomingThrough <= snap.IncomingAnchor {
				continue
			}
			snap.BSCReviewFrom, snap.BSCReviewEnd = snap.IncomingAnchor+1, snap.IncomingThrough
			if snap.trimBSCReview() == 0 {
				continue
			}
		}
		snap.ArchiveFirst = nil
		d.Cache[key] = snap
	}
	d.BSCDepositVersion = bscDepositVersion
}

// The ordinary SQD scan proves two disjoint ranges for this exact contract.
// Skip any verified prefix and return the end of the first remaining gap.
func (s *Snapshot) trimBSCReview() int64 {
	key := bscUSDT.key()
	from := max(s.BSCReviewFrom, s.HistoryPrefixes[key]+1)
	end := s.BSCReviewEnd
	start := s.HistoryStarts[key]
	if _, tracked := s.Quiet[key]; s.HistoryStarts == nil && tracked {
		start = s.HistoryStart
	}
	through := s.Through
	if through == 0 {
		through = s.HistoryAnchor
	}
	if start > 0 && start <= through {
		if from < start {
			end = min(end, start-1)
		} else {
			from = max(from, through+1)
		}
	}
	if from > end {
		s.BSCReviewFrom, s.BSCReviewEnd = 0, 0
		return 0
	}
	s.BSCReviewFrom = from
	return end
}

func (c node) reviewBSCDeposits(ctx context.Context, owner string, asset Asset, snap *Snapshot) error {
	end := snap.trimBSCReview()
	if end == 0 {
		return nil
	}
	budget := 5 * time.Second
	if snap.BSCReviewFrom == end {
		budget = 15 * time.Second
	}
	ctx, cancel := context.WithTimeout(ctx, budget)
	defer cancel()
	rows, last, err := c.indexedDepositRange(ctx, owner, asset, snap.BSCReviewFrom, end, incomingPrefix)
	if err != nil {
		return err
	}
	snap.mergeDeposits(rows)
	snap.BSCReviewFrom = last + 1
	snap.trimBSCReview()
	return nil
}
