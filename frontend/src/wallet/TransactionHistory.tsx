import { useCallback, useEffect, useLayoutEffect, useRef, useState, type KeyboardEvent } from 'react'
import { useSearchShortcut } from '../hooks/useSearchShortcut'
import { Icon } from '../icons'
import { activityKey, direction } from './AssetActivity'
import { errorText, states, type Activity, type Request, type TransactionPage, type WalletView } from './useWallet'

export const transactionPageSize = 20
export interface PageQuery { offset: number; focusKey?: string; search?: string; direction?: string }

export function TransactionFilters({ query, onChange }: {
  query: PageQuery
  onChange: (query: PageQuery) => void
}) {
  const field = useSearchShortcut()
  const [draft, setDraft] = useState(query.search ?? '')
  const [composing, setComposing] = useState(false)
  useEffect(() => { setDraft(query.search ?? '') }, [query.search, query.focusKey])
  useEffect(() => {
    const search = draft.trim()
    if (composing || search === (query.search ?? '')) return
    const timer = window.setTimeout(() => onChange({ offset: 0, search, direction: query.direction }), 180)
    return () => window.clearTimeout(timer)
  }, [draft, composing, query, onChange])
  function apply(value: string, direction = query.direction) {
    setDraft(value)
    onChange({ offset: 0, search: value.trim(), direction })
  }
  return <div className="wallet-history-tools">
    <div className="desktop-search wallet-history-search" title="搜索交易编号或地址 (Ctrl+F)">
      <Icon name="search" size={14} />
      <input ref={field} type="search" value={draft} autoComplete="off" spellCheck={false} maxLength={128}
        aria-label="搜索交易编号或地址" placeholder="交易编号或地址"
        onCompositionStart={() => setComposing(true)} onCompositionEnd={() => setComposing(false)}
        onChange={event => setDraft(event.target.value)}
        onKeyDown={event => {
          if (event.nativeEvent.isComposing) return
          if (event.key === 'Enter') apply(draft)
          if (event.key === 'Escape' && draft) {
            event.preventDefault()
            event.stopPropagation()
            apply('')
          }
        }} />
      {draft && <button type="button" aria-label="清空搜索" onClick={() => { apply(''); field.current?.focus() }}>
        <Icon name="close" size={13} />
      </button>}
    </div>
    <select className="desktop-select" aria-label="筛选交易类型" value={query.direction ?? ''}
      onChange={event => apply(draft, event.target.value)}>
      <option value="">全部类型</option>
      <option value="in">转入</option>
      <option value="out">转出</option>
      <option value="self">自转</option>
      <option value="approval">授权变更</option>
    </select>
  </div>
}

interface PageResult {
  scope: string
  query: PageQuery
  page?: TransactionPage
  error?: string
}

export function useTransactionPage(view: WalletView | null, active: boolean, asset: string, query: PageQuery, request: Request) {
  const id = active ? view?.Open.ID : ''
  const number = view?.Number
  const network = view?.Network
  const scope = JSON.stringify([id, number, network, asset, query.search, query.direction])
  const [result, setResult] = useState<PageResult>()
  const displayed = useRef<PageResult>()
  const [selectedKey, setSelectedKey] = useState('')
  const selection = useRef('')
  const select = useCallback((key: string) => {
    selection.current = key
    setSelectedKey(key)
  }, [])
  const revision = view?.Snapshot.HistoryRevision ?? view?.Snapshot.HistoryAt
  const historyTotal = view?.Snapshot.HistoryTotal
  // A local broadcast or receipt can change before the next chain scan.
  const payments = active ? view?.PaymentsRevision ?? view?.Payments?.map(p => [p.Hash, p.State, p.CanRetry].join('/')).join('|') : ''
  useEffect(() => {
    if (!id || !number || !network) return
    let current = true
    const prior = displayed.current
    const samePage = prior?.scope === scope && prior.query === query
    const first = samePage && query.offset > 0 ? prior.page?.History[0] : undefined
    const anchor = (prior?.scope === scope && selection.current) || (samePage && prior.page?.FocusKey)
      || query.focusKey || (first && activityKey(first))
    const fields = { ID: id, Number: number, Network: network, Asset: asset, Offset: query.offset, Limit: transactionPageSize }
    async function readPage(focusKey?: string): Promise<void> {
      const page = await request<TransactionPage>('transaction-page', {
        ...fields,
        ...(focusKey && { FocusKey: focusKey }),
        ...(query.search && { Search: query.search }),
        ...(query.direction && { Direction: query.direction }),
      })
      if (!current) return
      if (page.Open.ID !== id || page.Number !== number || page.Network !== network || page.Asset !== asset) {
        throw new Error('账户或网络已切换，请重新读取交易记录')
      }
      // A newly selected receipt may have crossed the page boundary during this read.
      const latest = selection.current
      if (latest && latest !== focusKey && !page.History.some(row => activityKey(row) === latest)) {
        return readPage(latest)
      }
      // The ledger can replace a legacy key when it learns the event index.
      if (latest && latest === focusKey && page.FocusKey && page.FocusKey !== latest) select(page.FocusKey)
      displayed.current = { scope, query, page }
      setResult(displayed.current)
    }
    void readPage(anchor).catch(err => {
      if (current) setResult({ scope, query, page: samePage ? prior.page : undefined, error: errorText(err) })
    })
    return () => { current = false }
  }, [id, number, network, asset, scope, query, request, revision, historyTotal, payments, select])
  // Only a background reread belongs to the same query. Explicit paging and
  // notification jumps must never expose actions for the preceding receipt.
  const current = result?.scope === scope && result.query === query ? result : undefined
  return { page: current?.page, loading: !!id && !current, error: current?.error, selectedKey, select }
}

export function TransactionHistory({ page, loading, error, selected, owner, tron, label, onSelect, onPage, onRetry, query, emptyHint, onReset }: {
  emptyHint?: string
  onReset: () => void
  query: PageQuery
  page?: TransactionPage
  loading: boolean
  error?: string
  selected?: Activity
  owner: string
  tron: boolean
  label: (asset: string) => string
  onSelect: (key: string) => void
  onPage: (offset: number) => void
  onRetry: () => void
}) {
  const list = useRef<HTMLDivElement>(null)
  const selectedRow = useRef<HTMLTableRowElement>(null)
  const [jump, setJump] = useState<string | null>(null)
  const previousButton = useRef<HTMLButtonElement>(null)
  const pageButton = useRef<HTMLButtonElement>(null)
  const nextButton = useRef<HTMLButtonElement>(null)
  const retryButton = useRef<HTMLButtonElement>(null)
  const pendingFocus = useRef<typeof pageButton>()
  const filtered = !!(page?.Asset || query.search || query.direction)
  const current = Math.floor((page?.Offset || 0) / transactionPageSize) + 1
  const pages = Math.ceil((page?.Total || 0) / transactionPageSize)
  const focus = query.focusKey
  const selectedKey = selected && activityKey(selected)
  const lastViewport = useRef<{ scope: string; key?: string; y: number }>()
  const scope = JSON.stringify([page?.Asset, page?.Network, page?.Number, page?.Open.ID, query])
  const ready = !!page && !loading
  function turnPage(next: number, control = pageButton) {
    pendingFocus.current = control
    setJump(null)
    if (next !== current) onPage((next - 1) * transactionPageSize)
  }
  // Paging unmounts the controls until the local ledger returns the new page.
  useLayoutEffect(() => {
    if (loading || !pendingFocus.current) return
    const button = pendingFocus.current.current
    pendingFocus.current = undefined
    if (document.activeElement !== document.body) return
    const target = button && !button.disabled ? button : retryButton.current ?? pageButton.current ?? selectedRow.current?.querySelector('button')
    target?.focus({ preventScroll: true })
  }, [loading, page, jump, error])
  // Preserve the selected row's viewport position when a background insert
  // moves it across a page boundary. Explicit navigation starts a new view.
  useEffect(() => {
    if (!ready) return
    const scroll = list.current
    if (!scroll) return
    const row = selectedRow.current
    const prev = lastViewport.current
    if (prev?.scope !== scope) {
      setJump(null)
      if (focus && row) row.scrollIntoView({ block: 'nearest' })
      else scroll.scrollTop = 0
    } else if (row && selectedKey && prev.key === selectedKey) {
      scroll.scrollTop += row.getBoundingClientRect().top - scroll.getBoundingClientRect().top - prev.y
    }
    const remember = () => { lastViewport.current = { scope, key: selectedKey, y: row ? row.getBoundingClientRect().top - scroll.getBoundingClientRect().top : 0 } }
    remember()
    scroll.addEventListener('scroll', remember)
    return () => scroll.removeEventListener('scroll', remember)
  }, [ready, scope, focus, selectedKey, page])
  function navigate(event: KeyboardEvent<HTMLTableRowElement>) {
    if (!page || event.ctrlKey || event.altKey || event.metaKey || event.nativeEvent.isComposing) return
    const index = event.currentTarget.sectionRowIndex
    let next: number
    switch (event.key) {
      case 'ArrowUp': next = index - 1; break
      case 'ArrowDown': next = index + 1; break
      case 'Home': next = 0; break
      case 'End': next = page.History.length - 1; break
      default: return
    }
    event.preventDefault()
    const target = page.History[next]
    if (!target) return
    onSelect(activityKey(target))
    const row = event.currentTarget.closest('tbody')?.rows[next]
    row?.querySelector('button')?.focus({ preventScroll: true })
    row?.scrollIntoView({ block: 'nearest' })
  }
  return <>
    {error && <div className="wallet-history-error" role="alert">{error}<button ref={retryButton} className="btn btn-secondary btn-small" onClick={() => {
        pendingFocus.current = pageButton
        onRetry()
      }}>重试</button></div>}
    <div className="wallet-history-scroll scroll-area" ref={list} aria-busy={loading}>
      {page?.History.length ? <table className="desktop-table" aria-label="钱包交易记录">
        <thead><tr><th aria-sort="descending">时间</th><th>金额</th><th>对方地址</th><th>状态</th></tr></thead>
        <tbody>{page.History.map(row => {
          const key = activityKey(row)
          const kind = direction(row, owner, tron)
          const peer = kind === '转入' ? row.From : row.To
          const shortPeer = peer.length > 14 ? peer.slice(0, 6) + '…' + peer.slice(-5) : peer
          const prefix = row.Kind === 'approval' ? '授权 ' : kind === '转出' ? '−' : kind === '自转' ? '自转 ' : '+'
          return <tr key={key} ref={row === selected ? selectedRow : undefined} data-selected={row === selected}
            onKeyDown={navigate} onClick={event => {
              onSelect(key)
              event.currentTarget.querySelector('button')?.focus({ preventScroll: true })
            }}>
            <td><button className="desktop-row-button" tabIndex={!selected || row === selected ? 0 : -1} aria-pressed={row === selected}>{new Date(row.At).toLocaleString('zh-CN', { hour12: false })}</button></td>
            <td className="wallet-history-amount" data-kind={kind} data-state={row.State} title={prefix + row.Amount + ' ' + label(row.Asset)}>{prefix}{row.Amount} {label(row.Asset)}</td>
            <td className="wallet-peer" title={peer} dir="ltr">{kind === '自转' ? '本账户' : shortPeer || '—'}</td>
            <td data-state={row.State}>{row.State === 'failed' ? '执行失败' : states[row.State] || row.State}</td>
          </tr>
        })}</tbody>
      </table> : !error && <div className="desktop-empty" role="status">
        <strong>{loading ? '正在读取交易记录…' : filtered ? '本地暂无匹配的交易' : '本地暂无交易记录'}</strong>
        {!loading && emptyHint && <span>{emptyHint}</span>}
        {!loading && filtered && <button type="button" className="btn btn-secondary btn-small" onClick={onReset}>清除筛选</button>}
      </div>}
    </div>
    {!!page?.Total && <nav className="wallet-pagination" aria-label="交易记录分页">
      <span>共 {page.Total} 条</span>
      {pages > 1 && <>
        <button type="button" className="btn btn-secondary btn-small" ref={previousButton} disabled={loading || current <= 1} onClick={() => turnPage(current - 1, previousButton)}>上一页</button>
        {jump === null ? <button type="button" className="wallet-page-position" ref={pageButton} disabled={loading}
          title="跳至指定页" aria-label={`跳至指定页，当前第 ${current} 页，共 ${pages} 页`} onClick={() => setJump(String(current))}>
          {current} / {pages}
        </button> : <form className="wallet-page-jump" onSubmit={e => {
          e.preventDefault()
          const number = Number(jump)
          if (!Number.isSafeInteger(number) || number < 1 || number > pages) return
          turnPage(number)
        }}>
          <input autoFocus type="number" aria-label="跳至页码" min={1} max={pages} required value={jump}
            onFocus={e => e.currentTarget.select()} onChange={e => setJump(e.target.value)} onBlur={() => setJump(null)}
            onKeyDown={e => { if (e.key === 'Escape') turnPage(current) }} />
          <span>/ {pages}</span>
        </form>}
        <button type="button" className="btn btn-secondary btn-small" ref={nextButton} disabled={loading || current >= pages} onClick={() => turnPage(current + 1, nextButton)}>下一页</button>
      </>}
    </nav>}
  </>
}
