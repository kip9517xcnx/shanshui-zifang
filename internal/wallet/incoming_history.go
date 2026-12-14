package wallet

import (
	"context"
	"errors"
	"fmt"
	"time"
)

func (n Network) depositAsset() (Asset, bool) {
	var a Asset
	switch n.ID {
	case "bsc":
		a = bscUSDT
	case "polygon":
		a = polygonUSDT0
	default:
		return Asset{}, false
	}
	asset, err := n.asset(a.key())
	return asset, err == nil
}

func (s *Snapshot) mergeDeposits(rows []Activity) (added []Activity) {
	if len(rows) > 0 {
		s.History, added = mergeHistory(s.History, rows)
	}
	s.KeepHistory = true
	s.HistoryAt = max(nowMS(), s.HistoryAt+1)
	return added
}

// Either worker can establish the finalized height at which the two scans meet.
// Only the reverse worker (or the first live baseline) moves IncomingStart.
func (n Network) incomingPending(snap Snapshot) bool {
	_, supported := n.depositAsset()
	return supported && (snap.IncomingStart != 1 || n.ID == "bsc" && snap.BSCReviewFrom > 0)
}

func (s *Snapshot) resetIncoming() {
	if s.IncomingThrough > 0 {
		s.IncomingAnchor = s.IncomingThrough
	}
	s.IncomingStart = 0
	if s.IncomingAnchor > 0 {
		s.IncomingStart = s.IncomingAnchor + 1
	}
	s.IncomingArchiveThrough, s.IncomingArchiveSpan = 0, 0
	s.BSCReviewFrom, s.BSCReviewEnd = 0, 0
	s.IncomingIndexRead, s.IncomingIndexCursor, s.IncomingIndexRetryAt = false, "", 0
}

// A live baseline read before the archive chose its own anchor may be
// attached only when the verified intervals touch. A stale result is retried
// with the persisted anchor so a long outage cannot leave a missing interval.
func (s Snapshot) acceptsIncomingForward(before, read Snapshot) bool {
	if s.IncomingThrough != before.IncomingThrough {
		return false
	}
	if before.IncomingThrough > 0 || before.IncomingAnchor == s.IncomingAnchor || read.IncomingThrough == 0 {
		return true
	}
	return before.IncomingAnchor == 0 && read.IncomingStart-1 <= s.IncomingAnchor && read.IncomingThrough >= s.IncomingAnchor
}

func (s *Snapshot) installIncomingForward(before, read Snapshot) {
	if !s.acceptsIncomingForward(before, read) {
		return
	}
	s.IncomingThrough, s.IncomingBlock = read.IncomingThrough, read.IncomingBlock
	if before.IncomingThrough == 0 && s.IncomingAnchor == 0 && read.IncomingThrough > 0 {
		s.IncomingAnchor, s.IncomingStart = read.IncomingAnchor, read.IncomingStart
	}
}

func incomingArchiveEqual(a, b Snapshot) bool {
	return a.IncomingAnchor == b.IncomingAnchor && a.IncomingStart == b.IncomingStart && a.IncomingArchiveThrough == b.IncomingArchiveThrough &&
		a.BSCReviewFrom == b.BSCReviewFrom && a.BSCReviewEnd == b.BSCReviewEnd &&
		a.IncomingArchiveSpan == b.IncomingArchiveSpan && a.IncomingIndexCursor == b.IncomingIndexCursor &&
		a.IncomingIndexRead == b.IncomingIndexRead && a.IncomingIndexRetryAt == b.IncomingIndexRetryAt
}

func (s *Snapshot) installIncomingReverse(read Snapshot) {
	s.IncomingAnchor, s.IncomingStart = read.IncomingAnchor, read.IncomingStart
	s.BSCReviewFrom, s.BSCReviewEnd = read.BSCReviewFrom, read.BSCReviewEnd
	s.IncomingArchiveThrough, s.IncomingArchiveSpan = read.IncomingArchiveThrough, read.IncomingArchiveSpan
	s.IncomingIndexCursor, s.IncomingIndexRead, s.IncomingIndexRetryAt = read.IncomingIndexCursor, read.IncomingIndexRead, read.IncomingIndexRetryAt
}

func (c node) incomingSpan() int64 {
	if c.api.provider == tatumProvider {
		return 100
	}
	return 10000
}

func (c node) monitorIncoming(ctx context.Context, owner string, snap *Snapshot, observed ...*int64) ([]Activity, bool, error) {
	asset, supported := c.depositAsset()
	if !supported {
		return nil, false, nil
	}
	tip, err := c.finalizedEVMTip(ctx)
	if err != nil {
		return nil, false, err
	}
	if err := c.verifyMonitorCursor(ctx, snap.IncomingBlock); err != nil {
		return nil, false, err
	}
	head := tip.Height
	// The public BNB Chain RPC disables eth_getLogs. A healthy SQD stream
	// can lag its finalized head, so bound the live read by both sources.
	if c.api.provider == "bnbchain" {
		if indexed, err := c.sqdHead(ctx); err == nil {
			head = min(head, indexed)
		}
	}
	boundary := snap.IncomingThrough
	if boundary == 0 {
		boundary = snap.IncomingAnchor
	}
	if head < boundary || head <= 0 {
		return nil, false, errors.New("节点仍在追赶上次同步的稳定币入账区块")
	}
	if len(observed) > 0 && observed[0] != nil {
		*observed[0] = head
	}
	if head == boundary {
		checkpoint, err := c.monitorCheckpoint(ctx, snap.IncomingBlock, head, tip)
		if err != nil {
			return nil, false, err
		}
		snap.IncomingThrough, snap.IncomingBlock = head, checkpoint
		return nil, false, nil
	}
	initial := snap.IncomingThrough == 0
	span := c.incomingSpan()
	start, target := boundary+1, boundary+min(span, head-boundary)
	mode := incomingForward
	if boundary == 0 {
		start, target = max(int64(1), head-span+1), head
		mode = incomingBaseline
	}
	// A resumed window can end at the live tip and still contain old blocks.
	// Commit only the range the provider actually confirmed.
	rows, end, err := c.readIncomingRange(ctx, owner, asset, start, target, mode)
	if err != nil {
		return nil, false, err
	}
	checkpoint, err := c.monitorCheckpoint(ctx, snap.IncomingBlock, end, tip)
	if err != nil {
		return nil, false, err
	}
	if err := ctx.Err(); err != nil {
		return nil, false, err
	}
	fresh := snap.mergeDeposits(rows)
	snap.IncomingThrough, snap.IncomingBlock = end, checkpoint
	if initial {
		if snap.IncomingAnchor == 0 {
			snap.IncomingAnchor, snap.IncomingStart = end, start
			// An empty initial RPC read must not exclude this window from the
			// reverse audit. Live monitoring can continue while SQD catches up.
			if len(rows) == 0 && c.verifyEmptyDeposits(asset) {
				snap.IncomingStart = end + 1
			}
		}
		fresh = nil
	}
	// If the archive itself is behind, wait for the normal polling cycle.
	return fresh, end == target && end < head, nil
}

// Using the finalized archive index lets an offline live provider recover
// later. If the index cannot supply a head, the routed RPC can still seed it.
func (c node) incomingArchiveHead(ctx context.Context) (int64, error) {
	if c.indexer != "" {
		indexCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		head, _, err := c.historyTip(indexCtx)
		cancel()
		if err == nil {
			return head, nil
		}
	}
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	tip, err := c.finalizedEVMTip(ctx)
	if err != nil {
		return 0, err
	}
	return tip.Height, nil
}

// Give the regular archive its page first, even if the upgrade review is offline.
func (c node) backfillIncoming(ctx context.Context, owner string, snap *Snapshot) error {
	asset, supported := c.depositAsset()
	if !supported {
		return nil
	}
	var err error
	if snap.IncomingStart != 1 {
		err = c.backfillIncomingReverse(ctx, owner, asset, snap)
	}
	if c.ID == "bsc" && snap.BSCReviewFrom > 0 && ctx.Err() == nil {
		err = errors.Join(err, c.reviewBSCDeposits(ctx, owner, asset, snap))
	}
	return err
}

func (c node) backfillIncomingReverse(ctx context.Context, owner string, asset Asset, snap *Snapshot) error {
	if snap.IncomingAnchor == 0 {
		head := snap.IncomingThrough
		if head == 0 {
			var err error
			head, err = c.incomingArchiveHead(ctx)
			if err != nil {
				return err
			}
		}
		snap.IncomingAnchor = head
	}
	if snap.IncomingStart == 0 {
		// An empty range at the fixed anchor. Even a failed first page can now
		// resume from this height or meet a later live read without a gap.
		snap.IncomingStart = snap.IncomingAnchor + 1
	}
	end := snap.IncomingStart - 1
	start := max(int64(1), end-c.incomingSpan()+1)
	var failures []error
	// Give discovery or a single queued receipt its own budget before a slow
	// contiguous read. A final range reaching block one needs no address index.
	if start > 1 {
		failures = append(failures, c.backfillIncomingIndex(ctx, owner, asset, snap))
	}
	rows, err := c.historicalIncomingRange(ctx, owner, asset, start, end)
	if err == nil {
		snap.mergeDeposits(rows)
		snap.IncomingStart = start
	} else {
		failures = append(failures, err)
		if start == 1 {
			failures = append(failures, c.backfillIncomingIndex(ctx, owner, asset, snap))
		}
	}
	if snap.IncomingStart > 1 && (snap.IncomingIndexRead || snap.IncomingIndexRetryAt > 0) && ctx.Err() == nil {
		c.advanceIncomingArchive(ctx, owner, asset, snap)
	}
	if snap.IncomingStart > 0 && snap.IncomingArchiveThrough >= snap.IncomingStart-1 {
		snap.IncomingStart, snap.IncomingArchiveThrough = 1, 0
		// A verified prefix can close the gap after a failed narrow scan.
		// Neither that failure nor a stale discovery retry is still actionable.
		snap.IncomingIndexCursor, snap.IncomingIndexRetryAt = "", 0
		return nil
	}
	return errors.Join(failures...)
}

func (c node) backfillIncomingIndex(ctx context.Context, owner string, asset Asset, snap *Snapshot) error {
	if ctx.Err() != nil || snap.IncomingIndexRead || nowMS() < snap.IncomingIndexRetryAt {
		return nil
	}
	indexCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	rows, cursor, err := c.indexedIncoming(indexCtx, owner, asset, snap.IncomingAnchor, snap.IncomingIndexCursor)
	if err != nil {
		if ctx.Err() == nil {
			snap.IncomingIndexRetryAt = nowMS() + (15 * time.Second).Milliseconds()
		}
		return fmt.Errorf("地址索引暂不可用，稍后会继续补查：%w", err)
	}
	snap.mergeDeposits(rows)
	snap.IncomingIndexCursor, snap.IncomingIndexRead = cursor, cursor == ""
	snap.IncomingIndexRetryAt = 0
	return nil
}

// The explicit older-history command also works before the first monitoring
// tick. Keep its synchronous result compatible without coupling the workers.
func (c node) syncIncoming(ctx context.Context, owner string, snap *Snapshot) ([]Activity, bool, error) {
	fresh, more, forwardErr := c.monitorIncoming(ctx, owner, snap)
	reverseErr := c.backfillIncoming(ctx, owner, snap)
	return fresh, more || c.incomingPending(*snap), errors.Join(forwardErr, reverseErr)
}

func (c node) advanceIncomingArchive(ctx context.Context, owner string, asset Asset, snap *Snapshot) {
	end := snap.IncomingStart - 1
	// The Polygon archive can filter a large range by recipient. Reduce the
	// range on timeouts or provider result limits for high-volume accounts.
	const maxArchiveSpan int64 = 20_000_000
	if c.ID == "polygon" {
		width := snap.IncomingArchiveSpan
		if width <= 0 || width > maxArchiveSpan {
			width = maxArchiveSpan
		}
		start := max(int64(1), end-width+1)
		archiveCtx, cancel := context.WithTimeout(ctx, 15*time.Second)
		rows, e := c.polygonArchiveRange(archiveCtx, owner, asset, start, end)
		cancel()
		if e == nil {
			snap.mergeDeposits(rows)
			snap.IncomingStart = start
			snap.IncomingArchiveSpan = min(maxArchiveSpan, width*2)
			return
		}
		snap.IncomingArchiveSpan = max(int64(1), width/2)
	}
	// Once the address index is exhausted or temporarily unavailable, a sparse
	// SQD stream can cross large empty spans in one response. Keep the verified
	// prefix separate until it meets the range scanned back from the tip.
	from := snap.IncomingArchiveThrough + 1
	if from > end || ctx.Err() != nil {
		return
	}
	archiveCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	rows, last, err := c.indexedDepositRange(archiveCtx, owner, asset, from, end, incomingPrefix)
	if err == nil {
		snap.mergeDeposits(rows)
		snap.IncomingArchiveThrough = last
	}
}
