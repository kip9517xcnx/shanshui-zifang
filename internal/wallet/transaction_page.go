package wallet

import (
	"slices"
	"strconv"
	"strings"
)

type TransactionRow struct {
	TaskID       string `json:",omitempty"`
	PaymentEvent string `json:",omitempty"`
	Activity
	Local    bool `json:",omitempty"`
	CanRetry bool `json:",omitempty"`
}

type TransactionPage struct {
	History  []TransactionRow
	Offset   uint32
	Total    uint32
	Open     Account
	Number   uint32
	Network  string
	Asset    string
	FocusKey string
}

// Keep references while filtering and sorting. Only the visible page is
// materialized, and signed payloads never enter the response.
type transactionRef struct {
	activity *Activity
	payment  *Entry
}

// Keep only the last requested account, network and filter in memory. The
// vault invalidates these references on every committed state replacement.
type transactionIndex struct {
	account           uint32
	network           string
	asset             string
	rows              []transactionRef
	search, direction string
	filtered          []transactionRef
}

func (r transactionRef) key() string {
	if r.payment != nil {
		key := "payment/" + strings.ToLower(r.payment.Hash) + "/" + activityAssetKey(r.payment.Asset)
		if r.payment.Event != "" {
			key += "/" + r.payment.Event
		}
		return key
	}
	a := r.activity
	if a.Asset != "native" && a.Event == "" && a.From != "" && a.To != "" && a.Amount != "" {
		return "legacy/" + activityContent(*a)
	}
	return activityID(*r.activity)
}

func (r transactionRef) view(at int64) TransactionRow {
	row := TransactionRow{Activity: *r.activity}
	if r.payment != nil {
		p := r.payment.paymentView(at)
		row.Local, row.CanRetry = true, p.CanRetry
		row.TaskID = r.payment.TaskID
		row.PaymentEvent = r.payment.Event
		if row.Height == 0 {
			row.Height = p.Height
		}
		if row.State == "confirmed" || row.State == "failed" {
			row.CanRetry = false
		} else {
			row.State = p.State
		}
	}
	row.Asset = activityAssetKey(row.Asset)
	return row
}

// A distribution has one signed payload. Project its distinct recipients only
// for presentation. A stable per-payment ordinal survives late history scans.
func paymentDetails(p *Entry) []*Entry {
	if p.Distribution == nil || p.Distribution.Kind != distributionTransfer {
		return []*Entry{p}
	}
	rows := make([]*Entry, 0, len(p.Distribution.Rows))
	for i, item := range p.Distribution.Rows {
		detail := *p
		detail.To, detail.Amount, detail.Event = item.To, item.Amount, "row-"+strconv.Itoa(i+1)
		rows = append(rows, &detail)
	}
	return rows
}

// Most events already have the persisted ordering used by mergeHistory. Keep
// the archive in place and merge only the smaller list of unmatched payments.
// Old unsorted snapshots are ordered on a copy, preserving the offline cache.
func transactionRows(history []Activity, payments []Entry, account uint32, network, asset string) []transactionRef {
	match := func(id string) bool {
		return asset == "" || asset == id || strings.HasPrefix(asset, "0x") && strings.EqualFold(asset, id)
	}
	if !slices.IsSortedFunc(history, compareActivities) {
		history = slices.Clone(history)
		slices.SortFunc(history, compareActivities)
	}
	pending := make(map[string][]*Entry)
	hashes := make(map[string]bool)
	for i := range payments {
		p := &payments[i]
		if p.Network == network && p.AccountIndex == account && match(p.Asset) {
			hashes[strings.ToLower(p.Hash)] = true
			for _, detail := range paymentDetails(p) {
				key := activityContent(detail.Activity)
				pending[key] = append(pending[key], detail)
			}
		}
	}
	matched := make(map[int]*Entry)
	total := 0
	for i := range history {
		a := &history[i]
		if !match(a.Asset) {
			continue
		}
		total++
		if len(pending) > 0 && hashes[strings.ToLower(a.Hash)] {
			key := activityContent(*a)
			if group := pending[key]; len(group) > 0 {
				matched[i] = group[0]
				if len(group) == 1 {
					delete(pending, key)
				} else {
					pending[key] = group[1:]
				}
			}
		}
	}
	local := make([]*Entry, 0, len(pending))
	for _, p := range pending {
		local = append(local, p...)
	}
	slices.SortFunc(local, func(a, b *Entry) int { return compareActivities(a.Activity, b.Activity) })
	rows := make([]transactionRef, 0, total+len(local))
	for i := range history {
		a := &history[i]
		if !match(a.Asset) {
			continue
		}
		for len(local) > 0 && compareActivities(local[0].Activity, *a) < 0 {
			p := local[0]
			rows = append(rows, transactionRef{&p.Activity, p})
			local = local[1:]
		}
		rows = append(rows, transactionRef{a, matched[i]})
	}
	for _, p := range local {
		rows = append(rows, transactionRef{&p.Activity, p})
	}
	return rows
}

// Match the same distinct kinds shown in the UI. In particular, approvals
// and self-transfers must not inflate money entering or leaving the account.
func (r transactionRef) direction(owner string, tron bool) string {
	a := r.activity
	if a.Kind == "approval" {
		return "approval"
	}
	fromOwner, toOwner := a.From == owner, a.To == owner
	if !tron {
		fromOwner, toOwner = strings.EqualFold(a.From, owner), strings.EqualFold(a.To, owner)
	}
	if !fromOwner {
		return "in"
	}
	if toOwner {
		return "self"
	}
	return "out"
}

// The hash and EVM addresses are hexadecimal. Preserve case for TRON Base58
// addresses. Search the merged ledger once per filter, then page the matches.
func (index *transactionIndex) matching(q Command, owner string, tron bool) []transactionRef {
	search := strings.TrimSpace(q.Search)
	if search == "" && q.Direction == "" {
		index.search, index.direction, index.filtered = "", "", nil
		return index.rows
	}
	if search == index.search && q.Direction == index.direction {
		return index.filtered
	}
	index.search, index.direction = search, q.Direction
	index.filtered = index.filtered[:0]
	lower := strings.ToLower(search)
	matchesAddress := func(address string) bool {
		if tron {
			return strings.Contains(address, search)
		}
		return strings.Contains(strings.ToLower(address), lower)
	}
	for _, row := range index.rows {
		if q.Direction != "" && row.direction(owner, tron) != q.Direction {
			continue
		}
		a := row.activity
		if search != "" && !strings.Contains(strings.ToLower(a.Hash), lower) && !matchesAddress(a.From) && !matchesAddress(a.To) {
			continue
		}
		index.filtered = append(index.filtered, row)
	}
	return index.filtered
}

// transactionPage reads the encrypted local ledger under the session lock.
// Filtering and matching a signed payment to its event both precede slicing,
// so the total and the page boundaries describe the rows the user actually sees.
func (s *Session) transactionPage(q Command) TransactionPage {
	d := &s.vault.data
	asset := activityAssetKey(q.Asset)
	index := &s.vault.transactions
	if index.account != d.Active || index.network != q.Network || index.asset != asset || index.rows == nil {
		history := d.Cache[d.cacheKey(q.Network)].History
		rows := transactionRows(history, d.Payments, d.Active, q.Network, asset)
		*index = transactionIndex{account: d.Active, network: q.Network, asset: asset, rows: rows}
	}
	rows := index.matching(q, s.vault.addresses.forNetwork(s.network), s.network.Tron)
	total := len(rows)

	limit := int(q.Limit)
	if limit == 0 || limit > walletHistoryPageSize {
		limit = walletHistoryPageSize
	}
	start := int(q.Offset)
	if start >= total {
		start = max(total-1, 0) / limit * limit
	}
	focus := ""
	if q.FocusKey != "" {
		legacyContent, legacy := strings.CutPrefix(q.FocusKey, "legacy/")
		// Every form of focus key starts with the transaction hash after its
		// optional prefix. Build full keys only for the matching transaction.
		hash, _, _ := strings.Cut(strings.TrimPrefix(legacyContent, "payment/"), "/")
		for i, r := range rows {
			if !strings.EqualFold(hash, r.activity.Hash) {
				continue
			}
			key := r.key()
			if key == q.FocusKey || activityID(*r.activity) == q.FocusKey || legacy && activityContent(*r.activity) == legacyContent {
				start, focus = i/limit*limit, key
				break
			}
		}
	}
	end := min(start+limit, total)
	page := TransactionPage{
		History: make([]TransactionRow, 0, end-start), Offset: uint32(start), Total: uint32(total),
		Open: s.vault.account, Number: d.Active + 1, Network: q.Network, Asset: asset, FocusKey: focus,
	}
	at := nowMS()
	for _, r := range rows[start:end] {
		page.History = append(page.History, r.view(at))
	}
	return page
}
