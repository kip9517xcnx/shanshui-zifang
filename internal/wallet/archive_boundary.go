package wallet

import "slices"

// The readers publish immutable slices. An empty verified range can advance
// the durable checkpoint without forcing the transaction page to reload.
func (s *Snapshot) markLedgerChange(previous []Activity) {
	if len(previous) == len(s.History) && (len(previous) == 0 || &previous[0] == &s.History[0] || slices.Equal(previous, s.History)) {
		return
	}
	s.HistoryRevision++
}

// A non-nil, zero-valued boundary is a completed scan of an empty address.
// Height follows the activity's own unit (milliseconds for TRON).
type ArchiveBoundary struct {
	Hash     string `json:",omitempty"`
	At       int64  `json:",omitempty"`
	Height   int64  `json:",omitempty"`
	Revision uint64 `json:",omitempty"`
}

func (n Network) recordArchiveFirst(s *Snapshot) {
	if !n.archiveComplete(*s) {
		s.ArchiveFirst = nil
		return
	}
	if s.ArchiveFirst != nil && s.ArchiveFirst.Revision == s.HistoryRevision {
		return
	}
	var first ArchiveBoundary
	for _, a := range s.History {
		if a.At > 0 && a.Height > 0 && (first.At == 0 || a.At < first.At) {
			first = ArchiveBoundary{Hash: a.Hash, At: a.At, Height: a.Height}
		}
	}
	first.Revision = s.HistoryRevision
	s.ArchiveFirst = &first
}
