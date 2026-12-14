package wallet

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"hash/maphash"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/shanshuiapi/shanshui-zifang/internal/chain"
	"github.com/shanshuiapi/shanshui-zifang/internal/route"
	qrcode "github.com/skip2/go-qrcode"
)

type Link interface {
	chain.Dialer
	Status() route.Status
}
type Connect func(key, routeID string) (Link, func(), error)
type Command struct {
	RepairID                                                                                         string
	FocusKey, Search, Direction                                                                      string
	Provider, APIKey                                                                                 string
	RentalHash                                                                                       string // TRC-20 quote explicitly continuing this rent payment.
	ClearKey                                                                                         bool
	Action, ID, Name, Words, Extension, Password, RouteID, Network, Asset, To, Amount, QuoteID, Hash string
	PIN, Contract, Chain, RPC, Native                                                                string
	Auto                                                                                             bool
	Energy                                                                                           int64
	Number, Count, Offset, Limit                                                                     uint32
}
type PaymentView struct {
	Activity
	Network  string
	CanRetry bool
}

func (p *Entry) paymentView(at int64) PaymentView {
	return PaymentView{p.Activity, p.Network, len(p.Raw) > 0 && p.State != "included" && (p.Expires == 0 || p.Expires > at)}
}

// TransferResult accompanies the response to a signed payment or a replay.
// Its hash always identifies the entry already saved in the wallet.
type TransferResult struct {
	Hash, Asset, State string
	Warning            string `json:",omitempty"`
}
type View struct {
	ExplorerAvailable                        bool
	HistoryAvailable                         bool
	ArchiveComplete                          bool
	ArchiveEarliestAt                        int64           `json:",omitempty"`
	MonitorIssue, ArchiveIssue               *ScanIssue      `json:",omitempty"`
	OlderAdded                               int             `json:",omitempty"`
	OlderNotice                              string          `json:",omitempty"`
	API                                      *APISettings    `json:",omitempty"`
	Transfer                                 *TransferResult `json:",omitempty"`
	Rental                                   *RentalPreset   `json:",omitempty"`
	WaitingRental                            *Activity       `json:",omitempty"`
	Syncing                                  bool
	PINSet                                   bool
	Unlocked                                 []string
	HistoryBlocks                            int64
	Accounts                                 []Account
	Open                                     Account
	Number, Count                            uint32
	AccountNames                             map[uint32]string `json:",omitempty"`
	Addresses                                Addresses
	Network, RouteID, RouteState, RouteError string
	Catalog                                  []Network
	Suggestions                              []Asset
	Snapshot                                 Snapshot
	Estimates                                map[string]USDEstimate `json:",omitempty"`
	Payments                                 []PaymentView
	PaymentsRevision                         string `json:",omitempty"`
}

// Session owns one unlocked wallet and its bound route.
type Session struct {
	mu           sync.Mutex
	vault        *Vault
	catalog      []Network
	wallets      []Account
	connect      Connect
	link         Link
	release      func()
	client       *http.Client
	routeContext context.Context
	cancelRoute  context.CancelFunc
	linkError    string
	network      Network
	draft        *draft
	preview      *Asset
	market       marketCache
	scanIssues   map[string]scanIssues
}

func NewSession(dir string, connect Connect) *Session {
	return &Session{vault: NewVault(dir), catalog: networks, network: networks[0], connect: connect}
}
func (s *Session) detach() {
	s.market = marketCache{}
	clear(s.scanIssues)
	if s.cancelRoute != nil {
		s.cancelRoute()
		s.cancelRoute = nil
		s.routeContext = nil
	}
	s.draft = nil
	s.preview = nil
	if s.client != nil {
		s.client.CloseIdleConnections()
	}
	s.client = nil
	s.link = nil
	s.linkError = ""
	if s.release != nil {
		s.release()
		s.release = nil
	}
}
func (s *Session) lock() {
	s.detach()
	s.vault.Lock()
	s.network = s.catalog[0]
}
func (s *Session) Close() { s.mu.Lock(); defer s.mu.Unlock(); s.lock() }
func (s *Session) attach(id string) error {
	if id == "" {
		return nil
	}
	if s.connect == nil {
		return errors.New("链路服务尚未就绪")
	}
	link, release, err := s.connect("wallet:"+s.vault.account.ID, id)
	if err != nil {
		return err
	}
	client, err := routedClient(link)
	if err != nil {
		release()
		return err
	}
	s.link = link
	s.release = release
	s.routeContext, s.cancelRoute = context.WithCancel(context.Background())
	s.client = client
	return nil
}
func (s *Session) afterOpen() {
	s.detach()
	s.wallets = nil
	s.useNetwork(s.vault.data.LastNetwork)
	if err := s.attach(s.vault.data.RouteID); err != nil {
		s.linkError = err.Error()
	}
}
func (s *Session) view() (View, error) {
	return s.walletView(false)
}

var paymentRevisionSeed = maphash.MakeSeed()

func (s *Session) walletView(summary bool) (View, error) {
	v := s.vault
	var err error
	if s.wallets == nil {
		s.wallets, err = v.List()
	}
	out := View{HistoryBlocks: s.network.historyWindow(), Accounts: s.wallets, Count: v.data.Count, Open: v.account, Addresses: v.addresses, Network: s.network.ID, Catalog: s.availableNetworks(), RouteID: v.data.RouteID, RouteError: s.linkError, RouteState: "offline", Snapshot: v.data.Cache[v.data.cacheKey(s.network.ID)]}
	out.ArchiveComplete = v.journal != nil && s.network.archiveComplete(out.Snapshot)
	if out.ArchiveComplete && out.Snapshot.ArchiveFirst != nil {
		out.ArchiveEarliestAt = out.Snapshot.ArchiveFirst.At
	}
	out.Snapshot.HistoryTotal = len(out.Snapshot.History)
	out.Snapshot.HistoryHasMore = out.Snapshot.HistoryTotal > walletHistoryPageSize
	if summary {
		out.Snapshot.History = nil
	} else if out.Snapshot.HistoryHasMore {
		out.Snapshot.History = out.Snapshot.History[:walletHistoryPageSize]
	}
	out.ExplorerAvailable = v.journal != nil && s.network.hasTransactionExplorer()
	out.HistoryAvailable = v.journal != nil && (s.network.indexer != "" || len(s.network.Assets) > 1)
	if v.journal != nil {
		issues := s.scanIssues[v.data.cacheKey(s.network.ID)]
		out.MonitorIssue, out.ArchiveIssue = issues.monitor, issues.archive
		out.API = s.apiSettings()
		out.Estimates = s.market.estimates(s.network, out.Snapshot.Balances, nowMS())
		out.Number = v.data.Active + 1
		out.AccountNames = v.data.AccountNames
		out.PINSet = len(v.data.PIN.Box) > 0
		if s.network.Tron {
			out.Rental = s.rentalPreset()
			if i := s.waitingRental(); i >= 0 {
				a := v.data.Payments[i].Activity
				out.WaitingRental = &a
			}
		}
		for _, a := range suggestions[s.network.ID] {
			if _, err := s.network.asset(a.key()); err != nil {
				out.Suggestions = append(out.Suggestions, a)
			}
		}
	}
	if s.link != nil {
		st := s.link.Status()
		out.RouteState = st.State
		out.RouteError = st.Error
	}
	at := nowMS()
	var revision maphash.Hash
	if summary {
		revision.SetSeed(paymentRevisionSeed)
	}
	for i := len(v.data.Payments) - 1; i >= 0; i-- {
		p := &v.data.Payments[i]
		if p.Network == s.network.ID && p.AccountIndex == v.data.Active {
			payment := p.paymentView(at)
			if !summary {
				out.Payments = append(out.Payments, payment)
				continue
			}
			// Signed fields are immutable for a given transaction hash. Receipt
			// state and retry eligibility (including expiration) can still change.
			revision.WriteString(payment.Hash)
			revision.WriteByte(0)
			revision.WriteString(payment.State)
			if payment.CanRetry {
				revision.WriteByte(1)
			} else {
				revision.WriteByte(0)
			}
		}
	}
	if summary {
		out.PaymentsRevision = strconv.FormatUint(revision.Sum64(), 16)
	}
	return out, err
}
func (s *Session) Execute(ctx context.Context, q Command) (any, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.vault
	switch q.Action {
	case "view":
		return s.view()
	case "summary-view":
		return s.walletView(true)
	case "generate":
		return Generate()
	case "create", "import":
		if err := v.saveWallet(q.Name, q.Words, q.Extension, q.Password, q.Action == "import", q.Count, q.RepairID); err != nil {
			return nil, err
		}
		s.afterOpen()
		return s.view()
	case "unlock":
		if err := v.Unlock(q.ID, q.Password); err != nil {
			return nil, err
		}
		s.afterOpen()
		return s.view()
	case "lock":
		s.lock()
		return s.view()
	}
	if v.journal == nil {
		return nil, errors.New("请先解锁钱包")
	}
	switch q.Action {
	case "explore-transaction":
		return s.transactionExplorerURL(q)
	case "reset-history", "older-history", "history-page", "transaction-page":
		if q.ID != v.account.ID || q.Number != v.data.Active+1 || q.Network != s.network.ID {
			return nil, errors.New("钱包、账户或网络已切换，请重新加载历史")
		}
		switch q.Action {
		case "reset-history":
			if !s.network.supportsHistory() {
				return nil, errors.New("当前网络没有可回补的交易记录来源")
			}
			key := v.data.cacheKey(q.Network)
			if err := v.change(func(d *accountState) {
				snap := d.Cache[key]
				s.network.resetArchive(&snap)
				d.Cache[key] = snap
			}); err != nil {
				return nil, err
			}
			s.recordScanIssue(key, true, "", 0)
			return s.walletView(true)
		case "history-page":
			return s.historyPage(q)
		case "transaction-page":
			return s.transactionPage(q), nil
		}
	case "set-rental", "clear-rental", "finish-rental", "quote-rental", "check-rental":
		if !s.network.Tron || q.Network != s.network.ID || q.ID != v.account.ID || q.Number != v.data.Active+1 {
			return nil, errors.New("波场账户或网络已切换，请重新打开")
		}
		if q.Action == "set-rental" || q.Action == "clear-rental" {
			return s.setRental(q)
		}
		if q.Action == "finish-rental" {
			return s.finishRental(q.Hash)
		}
	case "add-account", "select-account":
		if err := v.selectChild(q.Number, q.Action == "add-account"); err != nil {
			return nil, err
		}
		s.draft = nil
		return s.view()
	case "rename-account":
		if q.ID != v.account.ID {
			return nil, errors.New("钱包已切换，请重新选择账户")
		}
		if err := v.renameChild(q.Number, q.Name); err != nil {
			return nil, err
		}
		return s.view()
	case "set-pin":
		if err := v.setPIN(q.Password, q.PIN); err != nil {
			return nil, err
		}
		s.draft = nil
		return s.view()
	case "backup":
		key, err := openSecret(v.file.Keys, q.Password)
		if err != nil {
			return nil, err
		}
		defer key.clear()
		return map[string]any{"Words": string(key.Words), "HasExtension": len(key.Extension) > 0}, nil
	case "network":
		for _, n := range s.availableNetworks() {
			if n.ID == q.Network {
				if err := v.change(func(d *accountState) {
					d.LastNetwork = n.ID
					if n.Test {
						if d.TestNetworks == nil {
							d.TestNetworks = map[string]bool{}
						}
						d.TestNetworks[n.ID] = true
					}
				}); err != nil {
					return nil, err
				}
				s.useNetwork(n.ID)
				return s.view()
			}
		}
		return nil, errors.New("不支持此网络")
	case "bind":
		if err := v.change(func(d *accountState) { d.RouteID = q.RouteID }); err != nil {
			return nil, err
		}
		s.detach()
		if err := s.attach(q.RouteID); err != nil {
			s.linkError = err.Error()
		}
		return s.view()
	case "add-token":
		if q.Network != s.network.ID {
			return nil, errors.New("钱包网络已切换")
		}
		return s.addToken(q.Contract)
	case "inspect-token":
		s.preview = nil
		if q.Network == s.network.ID {
			address, _, err := recipient(q.Contract, s.network.Tron)
			if err != nil {
				return nil, errors.New("请输入当前网络的有效合约地址")
			}
			q.Contract = address
			if _, err := s.network.asset((Asset{Contract: address}).key()); err == nil {
				return nil, errors.New("此代币已在资产列表中")
			}
			if a, ok := s.suggested(address); ok {
				s.preview = &a
				return a, nil
			}
		}
	case "receive":
		value := v.addresses.forNetwork(s.network)
		if !s.network.Tron {
			value = fmt.Sprintf("ethereum:%s@%d", value, s.network.ChainID)
		}
		data, err := qrcode.Encode(value, qrcode.Medium, 220)
		if err != nil {
			return nil, err
		}
		return "data:image/png;base64," + base64.StdEncoding.EncodeToString(data), nil
	case "cancel":
		s.draft = nil
		return nil, nil
	}
	if q.Network != s.network.ID {
		return nil, errors.New("钱包网络已切换，请重新操作")
	}
	if s.link == nil || s.client == nil {
		return nil, errors.New("钱包离线，请先绑定链路")
	}
	st := s.link.Status()
	if st.State != string(route.StateReady) {
		return nil, errors.New("链路未就绪，钱包联网操作已暂停")
	}
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	c := node{s.network, s.client}
	switch q.Action {
	case "older-history":
		return s.olderHistory(ctx, c)
	case "set-api":
		return s.setAPI(ctx, q)
	case "quote-rental":
		return s.quoteRental(ctx, c, q)
	case "check-rental":
		return s.checkRental(ctx, c, q.Hash)
	case "add-network":
		return s.addNetwork(ctx, q)
	case "inspect-token":
		if err := c.verify(ctx); err != nil {
			return nil, err
		}
		a, err := c.inspectToken(ctx, q.Contract)
		if err != nil {
			return nil, err
		}
		s.preview = &a
		return a, nil
	case "sync":
		return s.sync(ctx, c)
	case "quote":
		return s.prepare(ctx, c, q)
	case "send":
		return s.send(ctx, c, q)
	case "retry":
		return s.retry(ctx, c, q)
	}
	return nil, errors.New("未知的钱包操作")
}
func (s *Session) prepare(ctx context.Context, c node, q Command) (Quote, error) {
	s.draft = nil
	var empty Quote
	a, err := c.asset(q.Asset)
	if err != nil {
		return empty, err
	}
	for _, p := range s.vault.data.Payments {
		if p.Network != c.ID || p.AccountIndex != s.vault.data.Active || len(p.Raw) == 0 {
			continue
		}
		// A TRC-20 transfer can use available energy while its separate TRX rental is pending.
		if c.Tron && a.Contract != "" && p.Rental != nil {
			continue
		}
		return empty, errors.New("此网络有待确认交易，请先刷新原交易状态")
	}
	amt, err := parseAmount(q.Amount, a.Decimals)
	if err != nil {
		return empty, err
	}
	to, _, err := recipient(q.To, c.Tron)
	if err != nil {
		return empty, err
	}
	if to == a.Contract {
		return empty, errors.New("收款地址不能是此代币合约")
	}
	if err = c.verify(ctx); err != nil {
		return empty, err
	}
	intent := Intent{c.ID, a.key(), s.vault.addresses.forNetwork(c.Network), to, display(amt, a.Decimals)}
	var d *draft
	if c.Tron {
		d, err = c.tronDraft(ctx, intent, a, amt, s.rentalPreset() != nil)
	} else {
		d, err = c.evmDraft(ctx, intent, a, amt)
	}
	if err != nil {
		return empty, err
	}
	if c.Tron && a.Contract != "" {
		d.rentalHash = q.RentalHash
	}
	var token [16]byte
	rand.Read(token[:])
	d.ID = hex.EncodeToString(token[:])
	s.draft = d
	return d.Quote, nil
}
func (s *Session) send(ctx context.Context, c node, q Command) (any, error) {
	d := s.draft
	if d == nil || q.QuoteID != d.ID || d.Expires <= nowMS() || d.Network != c.ID {
		return nil, errors.New("转账报价已失效，请重新确认")
	}
	v := s.vault
	if err := c.verify(ctx); err != nil {
		return nil, err
	}
	if c.Tron {
		if err := s.checkRentalBeforeSigning(ctx, c, d); err != nil {
			return nil, err
		}
	} else {
		nonce, err := c.nonce(ctx, d.From, "pending")
		if err != nil {
			return nil, err
		}
		if nonce != d.nonce {
			return nil, errors.New("账户序号已变化，请重新估算")
		}
	}
	raw, hash, err := s.sign(d, c, q.PIN)
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	p := Entry{Activity: Activity{hash, d.From, d.To, d.Amount, d.Asset, "unknown", nowMS(), 0, "", ""}, Network: c.ID, AccountIndex: v.data.Active, Raw: raw, Nonce: d.nonce, Expires: d.txExpires, Rental: d.rental}
	rental := -1
	if d.rentalHash != "" {
		rental = s.waitingRental()
	}
	if err = v.change(func(data *accountState) {
		if rental >= 0 && data.Payments[rental].Hash == d.rentalHash {
			// Finality can arrive after this token spends the energy. Keep tracking the original rent.
			wait := *data.Payments[rental].Rental
			wait.TransferSubmitted = true
			data.Payments[rental].Rental = &wait
		}
		data.Payments = append(data.Payments, p)
	}); err != nil {
		return nil, err
	}
	s.draft = nil
	return s.submit(ctx, c, p)
}
func (s *Session) sign(d *draft, c node, pin string) ([]byte, string, error) {
	seed, err := s.vault.paymentSeed(pin)
	if err != nil {
		return nil, "", err
	}
	defer clear(seed)
	key, err := deriveKey(seed, c.Tron, s.vault.data.Active)
	if err != nil {
		return nil, "", err
	}
	defer wipeKey(key)
	if d.Expires <= nowMS() {
		return nil, "", errors.New("报价已过期，请重新估算")
	}
	if c.Tron {
		return c.signTron(d, key)
	}
	return c.signEVM(d, key)
}
func (s *Session) submit(ctx context.Context, c node, p Entry) (any, error) {
	if err := c.broadcast(ctx, p.Raw, p.Hash); err != nil {
		return s.transferView(p, "unknown", nil)
	}
	return s.transferView(p, "pending", s.mark(p.Hash, "pending"))
}

func (s *Session) transferView(p Entry, state string, saveErr error) (View, error) {
	view, err := s.view()
	result := &TransferResult{Hash: p.Hash, Asset: p.Asset, State: state}
	if saveErr != nil {
		result.Warning = "原交易已保存，回执状态写入失败，请刷新交易记录"
	} else if err != nil {
		result.Warning = "原交易已保存，读取钱包列表失败，请重新打开钱包页"
	}
	view.Transfer = result
	return view, nil
}
func (s *Session) mark(hash, state string) error {
	return s.vault.change(func(data *accountState) {
		for i := range data.Payments {
			p := &data.Payments[i]
			if p.Network == s.network.ID && p.AccountIndex == data.Active && p.Hash == hash {
				updatePayment(p, state)
				return
			}
		}
	})
}
func (s *Session) retry(ctx context.Context, c node, q Command) (any, error) {
	for _, p := range s.vault.data.Payments {
		if p.Network != c.ID || p.AccountIndex != s.vault.data.Active || p.Hash != q.Hash {
			continue
		}
		// The background scan may have finalized this entry while its dialog was open.
		if len(p.Raw) == 0 {
			return s.transferView(p, p.State, nil)
		}
		if err := c.verify(ctx); err != nil {
			return nil, err
		}
		state, err := c.receipt(ctx, p)
		if err != nil {
			return nil, err
		}
		if state != "unknown" {
			return s.transferView(p, state, s.mark(p.Hash, state))
		}
		if p.Expires != 0 && p.Expires <= nowMS() {
			return nil, errors.New("交易时限已过，请等待确认节点更新")
		}
		seed, err := s.vault.paymentSeed(q.PIN)
		if err != nil {
			return nil, err
		}
		clear(seed)
		return s.submit(ctx, c, p)
	}
	return nil, errors.New("没有可重播的原交易")
}
func (c node) receipt(ctx context.Context, p Entry) (string, error) {
	if c.Tron {
		return c.tronReceipt(ctx, p)
	}
	return c.evmReceipt(ctx, p)
}
func copyBalances(src map[string]Balance) map[string]Balance {
	m := make(map[string]Balance, len(src))
	for k, v := range src {
		m[k] = v
	}
	return m
}
