import { useCallback, useEffect, useMemo, useRef, useState } from 'react'
import { useBrowserLaunchTimes } from '../hooks/useBrowserLaunchTimes'
import { useSearchShortcut } from '../hooks/useSearchShortcut'
import { BrowserIcon, BrowserTable, browserRows } from '../components/BrowserTable'
import './BrowsersPage.css'
import type { BrowserWindowState } from '../hooks/useBrowserWindows'
import timeZones from '../../../internal/browseridentity/timezones.json'
import type { BrowserAddSiteRequest, BrowserSavePayload, BrowserView, RouteView, Site } from '../types'
import { Icon } from '../icons'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { BrowserDialog } from '../components/BrowserDialog'
import { BrowserListSearch } from '../components/BrowserListSearch'
import { BookmarkTransferDialog, type BookmarkTransfer } from '../components/BookmarkTransferDialog'
import { SiteDialog } from '../components/SiteDialog'
import { Modal } from '../components/Modal'
import { useNotice } from '../components/Toast'
import { WhitelistDialog } from '../components/WhitelistDialog'
import { DesktopWorkspace, DetailRows, DetailSection } from '../components/DesktopWorkspace'

interface BrowsersPageProps {
  browsers: BrowserView[]
  windows: Record<string, BrowserWindowState>
  pending: ReadonlySet<string>
  launchTimes?: ReadonlyMap<string, number>
  selectedId: string | null
  onSelect: (id: string) => void
  onOpenRoute: (id: string) => void
  routes: RouteView[]
  createRequest: boolean
  addSiteRequest: BrowserAddSiteRequest | null
  onAddSiteRequestHandled: () => void
  defaultKeepLogin: boolean
  loading?: boolean
  onCreateRequestHandled: () => void
  onSave: (payload: BrowserSavePayload) => Promise<void>
  onDelete: (id: string, removeProfile: boolean) => Promise<void>
  onOpen: (id: string, url?: string, siteName?: string, siteId?: string) => Promise<void>
  onSaveSite: (payload: { id: string; name: string; browserId: string; url: string; keepLogin: boolean; loginMode: string; allowedPermissions: string[]; allowWebRTC: boolean }) => Promise<void>
  onDeleteSite: (id: string) => Promise<void>
  onSaveWhitelist: (browserId: string, hosts: string[]) => Promise<void>
  onShowPasswords: (browserId: string, browserName: string) => void
}

interface SiteDialogState {
  browser: BrowserView
  site: Site | null
  initial?: Pick<Site, 'name' | 'url'>
  matches?: Site[]
}

function siteAddress(value: string): URL | undefined {
  try {
    return new URL(value)
  } catch {
    return undefined
  }
}

function OpeningStatus({ started, starting }: { started: number; starting: boolean }) {
  const elapsed = () => Math.floor((performance.now() - started) / 1000)
  const [seconds, setSeconds] = useState(elapsed)
  useEffect(() => {
    const timer = window.setInterval(() => setSeconds(elapsed()), 1000)
    return () => window.clearInterval(timer)
  }, [started])
  return <div className="browser-opening">
    <span role="status">{starting ? '正在启动窗口' : '正在打开'}</span>
    {seconds > 0 && <span role="timer">已等待 {seconds} 秒</span>}
  </div>
}

const sitePageSize = 20

function BrowserSites({ sites, opening, defaultKeepLogin, onOpen, onEdit, onDelete }: {
  sites: Site[]
  defaultKeepLogin: boolean
  opening: boolean
  onOpen: (site: Site) => void
  onEdit: (site: Site) => void
  onDelete: (site: Site) => void
}) {
  const [query, setQuery] = useState('')
  const [page, setPage] = useState(1)
  const term = query.trim().toLowerCase()
  const matches = useMemo(() => term
    ? sites.filter(site => site.name.toLowerCase().includes(term) || site.url.toLowerCase().includes(term))
    : sites, [sites, term])
  const pages = Math.ceil(matches.length / sitePageSize)
  const current = Math.min(page, Math.max(1, pages))
  // Removing the last entry on a page must also update subsequent navigation.
  if (current !== page) setPage(current)

  return <>
    {(sites.length > sitePageSize || query !== '') && <div className="bcl-toolbar">
      <BrowserListSearch label="搜索站点名称或网址" value={query} onChange={value => { setQuery(value); setPage(1) }} />
    </div>}
    {pages > 1 && <nav className="bcl-toolbar" aria-label="站点分页">
      <button className="btn btn-secondary btn-small" aria-label="上一页站点" disabled={current === 1} onClick={() => setPage(current - 1)}>上一页</button>
      <span className="bcl-summary" aria-live="polite">{current} / {pages}</span>
      <button className="btn btn-secondary btn-small" aria-label="下一页站点" disabled={current === pages} onClick={() => setPage(current + 1)}>下一页</button>
    </nav>}
    <div className="desktop-site-list">
      {matches.slice((current - 1) * sitePageSize, current * sitePageSize).map(site => {
        const keepLogin = site.loginMode === 'inherit' ? defaultKeepLogin : site.loginMode === 'persist' || (!site.loginMode && site.keepLogin)
        return (
          <div className="desktop-site-row" key={site.id}>
            <button className="desktop-site-open" title={site.name} disabled={opening} onClick={() => onOpen(site)}>
              <span>{site.name}</span>
              {!keepLogin && <small title="关闭时清理站点数据">临时</small>}
            </button>
            <button className="icon-btn" aria-label={`编辑站点 ${site.name}`} title="编辑站点" onClick={() => onEdit(site)}><Icon name="edit" size={13} /></button>
            <button className="icon-btn danger" aria-label={`删除站点 ${site.name}`} title="删除站点" onClick={() => onDelete(site)}><Icon name="trash" size={13} /></button>
            <span className="desktop-site-url" title={site.url}>{site.url}</span>
          </div>
        )
      })}
      {matches.length === 0 && <p className="desktop-muted" role="status">没有匹配的站点。</p>}
    </div>
  </>
}

export function BrowsersPage({
  browsers, routes, windows, pending, launchTimes, selectedId, onSelect, onOpenRoute, createRequest, addSiteRequest, onAddSiteRequestHandled, defaultKeepLogin, loading = false, onCreateRequestHandled, onSave, onDelete, onOpen, onSaveSite, onDeleteSite, onSaveWhitelist, onShowPasswords,
}: BrowsersPageProps) {
  const notify = useNotice()
  const [editing, setEditing] = useState<BrowserView | null | undefined>(undefined)
  const [deleting, setDeleting] = useState<BrowserView | null>(null)
  const [removeProfile, setRemoveProfile] = useState(false)
  const [siteDialog, setSiteDialog] = useState<SiteDialogState | null>(null)
  const [transfer, setTransfer] = useState<BookmarkTransfer | null>(null)
  const closeTransfer = useCallback(() => setTransfer(null), [])
  const [deletingSite, setDeletingSite] = useState<{ browser: BrowserView; site: Site } | null>(null)
  const [whitelistBrowser, setWhitelistBrowser] = useState<BrowserView | null>(null)
  const busy = (id: string) => pending.has(id) || windows[id] === 'starting'
  const [query, setQuery] = useState('')
  const starts = useBrowserLaunchTimes(windows, pending, launchTimes)
  const search = useSearchShortcut()
  const heading = useRef<HTMLElement>(null)
  const term = query.trim().toLowerCase()
  const rows = useMemo(() => browserRows(browsers, routes, term), [browsers, routes, term])
  const selectedRow = rows.find(row => row.browser.id === selectedId) ?? rows[0]
  const selected = selectedRow?.browser
  const opening = !!selected && busy(selected.id)
  const started = opening ? starts.get(selected.id) : undefined
  const selectedRoute = selectedRow?.route
  const selectedSites = selectedRow?.matchingSites ?? selected?.sites
  const routeID = selected?.localOnly ? undefined : routes.find(route => route.id === selected?.routeId)?.id

  useEffect(() => {
    const pane = heading.current?.closest('.desktop-detail-pane')
    if (pane) pane.scrollTop = 0
  }, [selected?.id, term])

  const openTransfer = (action: BookmarkTransfer['action']) => {
    if (selected) setTransfer({ action, browserId: selected.id, browserName: selected.name })
  }

  const open = (browser: BrowserView, site?: Site) => {
    if (busy(browser.id)) return
    if (selectedId !== browser.id) onSelect(browser.id)
    void onOpen(browser.id, site?.url, site?.name, site?.id)
  }

  useEffect(() => {
    if (!createRequest) return
    setEditing(null)
    onCreateRequestHandled()
  }, [createRequest, onCreateRequestHandled])

  useEffect(() => {
    if (!addSiteRequest || loading) return
    onAddSiteRequestHandled()
    const browser = browsers.find(item => item.id === addSiteRequest.browserId)
    if (!browser) {
      notify('来源浏览器已不存在', 'error')
      return
    }
    const address = siteAddress(addSiteRequest.url)
    if (!address || (address.protocol !== 'http:' && address.protocol !== 'https:')) return
    const matches = browser.sites?.filter(site => siteAddress(site.url)?.href === address.href)
    setQuery('')
    onSelect(browser.id)
    setSiteDialog({
      browser, site: null, matches,
      initial: { name: addSiteRequest.title.trim() || address.hostname, url: addSiteRequest.url },
    })
  }, [addSiteRequest, browsers, loading, notify, onAddSiteRequestHandled, onSelect])

  return (
    <>
      <DesktopWorkspace
        className="browser-workspace"
        title="浏览器"
        description="每个浏览器使用独立身份与 Profile，站点在对应窗口中作为标签打开。"
        loading={loading}
        loadingLabel="正在加载浏览器…"
        toolbar={(
          <>
            <button className="btn btn-primary btn-small" aria-busy={opening} disabled={!selected || opening} onClick={() => selected && open(selected)}>
              {opening ? <><span className="loading-spinner" aria-hidden="true" />打开中…</> :
                <><Icon name="globe" size={14} />{selected && windows[selected.id] === 'open' ? '切换到窗口' : '打开浏览器'}</>}
            </button>
            <button className="btn btn-secondary btn-small" onClick={() => setEditing(null)}><Icon name="plus" size={14} />新建浏览器</button>
            <button className="btn btn-secondary btn-small" disabled={!selected} onClick={() => selected && setEditing(selected)}><Icon name="edit" size={13} />编辑</button>
            <span className="desktop-toolbar-divider" aria-hidden="true" />
            <button className="btn btn-secondary btn-small" disabled={!selected} onClick={() => selected && setSiteDialog({ browser: selected, site: null })}><Icon name="plus" size={13} />添加站点</button>
            <button className="btn btn-secondary btn-small" disabled={!selected} onClick={() => openTransfer('import')}>导入站点</button>
            <button className="btn btn-secondary btn-small" disabled={!selected?.sites?.length} onClick={() => openTransfer('export')}>导出站点</button>
            {!selected?.localOnly && <button className="btn btn-secondary btn-small" disabled={!selected} onClick={() => selected && setWhitelistBrowser(selected)}>白名单</button>}
            <button className="btn btn-secondary btn-small" disabled={!selected} onClick={() => selected && onShowPasswords(selected.id, selected.name)}><Icon name="lock" size={13} />密码</button>
            {browsers.length > 0 && <div className="browser-lookup" onKeyDown={event => {
              if (event.nativeEvent.isComposing) return
              if (event.key === 'Escape') setQuery('')
              if (event.key === 'Enter' && selected && !event.repeat) {
                if (opening || selectedRow.matchingSites) {
                  event.preventDefault()
                  onSelect(selected.id)
                  const target = opening ? '.browser-table tr[data-selected="true"] button' : '.browser-workspace .desktop-site-open'
                  document.querySelector<HTMLButtonElement>(target)?.focus()
                } else {
                  open(selected)
                }
              }
              if (event.key === 'ArrowDown' && selected) {
                event.preventDefault()
                document.querySelector<HTMLButtonElement>('.browser-table tr[data-selected="true"] button')?.focus()
              }
            }}>
              <BrowserListSearch label="搜索浏览器、链路或站点" value={query} onChange={setQuery} inputRef={search} />
              {!query && <kbd>Ctrl + F</kbd>}
            </div>}
          </>
        )}
        details={selected ? (
          <>
            <header ref={heading} className="desktop-detail-heading">
              <BrowserIcon browser={selected} />
              <div className="browser-identity">
                <h2 className="selectable-text">{selectedRow.label}</h2>
                {started !== undefined && <OpeningStatus key={selected.id} started={started} starting={windows[selected.id] === 'starting'} />}
              </div>
            </header>
            <DetailSection title="浏览器设置">
              <DetailRows rows={[
                { label: '内核', value: 'Mullvad Browser' },
                { label: '网站时区', value: timeZones[(selected.timeZone || '') as keyof typeof timeZones] ?? selected.timeZone },
                { label: '链路', value: routeID
                  ? <button className="browser-route-link" title="查看链路" onClick={() => onOpenRoute(routeID)}>{selectedRoute}<Icon name="external" size={12} /></button>
                  : selectedRoute },
                ...(selected.torBootstrap !== undefined ? [{ label: 'Tor 连接', value: `${selected.torBootstrap}%` }] : []),
                { label: '域名白名单', value: selected.localOnly ? '仅本机不使用' : selected.disableDomainWhitelist ? '关闭，不拦截' : `${selected.whitelist?.length ?? 0} 个域名` },
                { label: '标签恢复', value: selected.sessionRestoreMode === 'always' ? '始终恢复' : selected.sessionRestoreMode === 'never' ? '不恢复' : '每次询问' },
                ...(selected.hostKey ? [{
                  label: '身份标识',
                  value: <span className="browser-host-key" title={selected.hostKey}>{selected.hostKey}</span>,
                  mono: true,
                }] : []),
              ]} />
            </DetailSection>
            {selected.error && <div className="desktop-error selectable-text" role="alert">{selected.error}</div>}
            <DetailSection title={`${selectedRow.matchingSites ? '匹配站点' : '站点'}（${selectedSites?.length ?? 0}）`}>
              {selectedSites?.length ? (
                <BrowserSites key={selected.id + (selectedRow.matchingSites ? '/' + term : '')} sites={selectedSites}
                  defaultKeepLogin={defaultKeepLogin} opening={busy(selected.id)}
                  onOpen={site => open(selected, site)}
                  onEdit={site => setSiteDialog({ browser: selected, site })} onDelete={site => setDeletingSite({ browser: selected, site })} />
              ) : <p className="desktop-muted">尚未添加站点；打开浏览器后可从起始页继续访问。</p>}
            </DetailSection>
            <div className="desktop-detail-footer"><button className="btn btn-danger btn-small" disabled={busy(selected.id) || windows[selected.id] === 'open'} title={busy(selected.id) || windows[selected.id] === 'open' ? '请先关闭这个浏览器窗口' : undefined} onClick={() => { setRemoveProfile(false); setDeleting(selected) }}><Icon name="trash" size={13} />删除浏览器</button></div>
          </>
        ) : <div className="desktop-detail-empty">{browsers.length ? '调整搜索词后可查看详情' : '选择一个浏览器管理站点和登录资料'}</div>}
      >
        {selected ? (
          <BrowserTable rows={rows} selectedId={selected.id} windows={windows} pending={pending}
            onSelect={onSelect} onOpen={open} />
        ) : browsers.length ? (
          <div className="desktop-empty" role="status">
            <Icon name="search" size={22} /><strong>没有匹配的浏览器或站点</strong>
            <button className="btn btn-secondary btn-small" onClick={() => { setQuery(''); search.current?.focus() }}>清除搜索</button>
          </div>
        ) : (
          <div className="desktop-empty"><Icon name="site" size={23} /><strong>还没有浏览器</strong><span>新建浏览器后，可以为它配置独立站点与登录身份。</span><button className="btn btn-primary btn-small" onClick={() => setEditing(null)}><Icon name="plus" size={13} />新建浏览器</button></div>
        )}
      </DesktopWorkspace>

      {editing !== undefined && <BrowserDialog browser={editing} routeLocked={!!editing && (busy(editing.id) || windows[editing.id] === 'open')} routes={routes}
        onClose={() => setEditing(undefined)} onSave={async payload => { await onSave(payload); setQuery('') }} />}
      {transfer && <BookmarkTransferDialog {...transfer} onClose={closeTransfer} />}
      {siteDialog && (siteDialog.matches?.length ? (
        <Modal title="该站点已添加" subtitle={`此地址已保存在浏览器「${siteDialog.browser.name}」中。`} onClose={() => setSiteDialog(null)}>
          <div className="field">
            <span className="desktop-site-url selectable-text">{siteDialog.initial?.url}</span>
            {siteDialog.matches.map(site => (
              <button key={site.id} className="btn btn-secondary" onClick={() => setSiteDialog({ browser: siteDialog.browser, site })}>
                <Icon name="edit" size={13} />编辑「{site.name}」
              </button>
            ))}
          </div>
        </Modal>
      ) : (
        <SiteDialog browser={siteDialog.browser} site={siteDialog.site} initial={siteDialog.initial} defaultKeepLogin={defaultKeepLogin} onClose={() => setSiteDialog(null)} onSave={onSaveSite} />
      ))}
      {whitelistBrowser && <WhitelistDialog browser={whitelistBrowser} onClose={() => setWhitelistBrowser(null)} onSave={(hosts) => onSaveWhitelist(whitelistBrowser.id, hosts)} />}
      {deleting && <ConfirmDialog title="删除浏览器" message={`将删除「${deleting.name}」及其预设站点、白名单和标签恢复记录。`}
        confirmLabel={removeProfile ? '删除浏览器及资料' : '仅删除配置'}
        onCancel={() => setDeleting(null)} onConfirm={async () => { await onDelete(deleting.id, removeProfile); setDeleting(null) }}>
        <label className="field checkbox-field">
          <input type="checkbox" checked={removeProfile} onChange={event => setRemoveProfile(event.target.checked)} />
          <span>同时永久删除此浏览器的 Mullvad 资料，包括密码、登录状态、历史和缓存。</span>
        </label>
      </ConfirmDialog>}
      {deletingSite && <ConfirmDialog title="删除站点" message={`确定从「${deletingSite.browser.name}」删除站点「${deletingSite.site.name}」？`} onCancel={() => setDeletingSite(null)} onConfirm={async () => { await onDeleteSite(deletingSite.site.id); setDeletingSite(null) }} />}
    </>
  )
}
