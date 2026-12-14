import { useEffect, useRef, type KeyboardEvent } from 'react'
import { Icon } from '../icons'
import type { BrowserView, RouteView, Site } from '../types'
import type { BrowserWindowState } from '../hooks/useBrowserWindows'

export interface BrowserRow {
  browser: BrowserView
  label: string
  route: string
  matchingSites?: Site[]
}

export function browserRows(browsers: BrowserView[], routes: RouteView[], term: string) {
  const names = new Map<string, number>()
  const routesByID = new Map(routes.map(route => [route.id, route.name]))
  for (const b of browsers) names.set(b.name, (names.get(b.name) ?? 0) + 1)
  const results: BrowserRow[] = []
  for (const browser of browsers) {
    const route = browser.localOnly ? '仅本机' : browser.routeName || routesByID.get(browser.routeId ?? '') || '未绑定链路'
    const label = names.get(browser.name) === 1 ? browser.name : browser.name + ' · ' + browser.id.slice(-6)
    if (!term || label.toLowerCase().includes(term) || route.toLowerCase().includes(term) || browser.id.toLowerCase().includes(term)) {
      results.push({ browser, label, route })
      continue
    }
    const matches = browser.sites?.filter(site => site.name.toLowerCase().includes(term) || site.url.toLowerCase().includes(term))
    if (matches?.length) results.push({ browser, label, route, matchingSites: matches })
  }
  return results
}

export function BrowserIcon({ browser }: { browser: BrowserView }) {
  const initial = browser.iconLabel ?? Array.from(browser.name.trim())[0] ?? '山'
  return <span className="instance-icon" aria-hidden="true" style={{ backgroundColor: browser.iconColor }} data-letter={initial} />
}

interface BrowserTableProps {
  rows: BrowserRow[]
  windows: Record<string, BrowserWindowState>
  pending: ReadonlySet<string>
  selectedId: string
  onSelect: (id: string) => void
  onOpen: (browser: BrowserView) => void
}

export function BrowserTable({ rows, windows, pending, selectedId, onSelect, onOpen }: BrowserTableProps) {
  const table = useRef<HTMLTableElement>(null)
  useEffect(() => {
    const selected = table.current?.querySelector('tr[data-selected="true"]')
    selected?.scrollIntoView?.({ block: 'nearest' })
  }, [selectedId, rows.length])

  function move(event: KeyboardEvent<HTMLButtonElement>, index: number) {
    if (event.altKey || event.ctrlKey || event.metaKey || event.nativeEvent.isComposing) return
    let next = index
    switch (event.key) {
      case 'Enter':
        event.preventDefault()
        if (!event.repeat) onOpen(rows[index].browser)
        return
      case 'ArrowUp':
        next = Math.max(0, index - 1)
        break
      case 'ArrowDown':
        next = Math.min(rows.length - 1, index + 1)
        break
      case 'Home':
        next = 0
        break
      case 'End':
        next = rows.length - 1
        break
      default: return
    }
    event.preventDefault()
    onSelect(rows[next].browser.id)
    table.current?.tBodies[0].rows[next].querySelector('button')?.focus({ preventScroll: true })
  }

  return (
    <table ref={table} className="desktop-table browser-table" aria-label="浏览器列表">
      <thead><tr>
        <th>名称</th><th className="browser-route-column">链路</th>
        <th className="browser-sites-column">站点</th><th className="browser-window-column">窗口</th>
      </tr></thead>
      <tbody>
        {rows.map(({ browser, label, route, matchingSites }, index) => {
          const selected = selectedId === browser.id
          const active = windows[browser.id] === 'open'
          const launching = pending.has(browser.id) || windows[browser.id] === 'starting'
          const action = active ? '切换到窗口' : '打开浏览器'
          return (
            <tr key={browser.id} data-selected={selected} onClick={() => onSelect(browser.id)}
              onDoubleClick={() => onOpen(browser)}>
              <td>
                <div className="instance-name">
                  <BrowserIcon browser={browser} />
                  <button className="desktop-row-button" aria-pressed={selected} title={label}
                    tabIndex={selected ? 0 : -1} onKeyDown={event => move(event, index)}>{label}</button>
                </div>
              </td>
              <td title={route}>{route}</td>
              <td>{matchingSites ? `${matchingSites.length} 匹配` : browser.sites?.length ?? 0}</td>
              <td>
                <button type="button" className="instance-open" disabled={launching} data-open={active}
                  tabIndex={selected ? 0 : -1} aria-label={`${launching ? '打开中' : action} · ${label}`}
                  onDoubleClick={event => event.stopPropagation()}
                  onClick={event => {
                    event.stopPropagation()
                    if (event.detail > 1) return
                    onSelect(browser.id)
                    onOpen(browser)
                  }}>
                  {launching ? <span className="loading-spinner" aria-hidden="true" /> :
                    <Icon name={active ? 'external' : 'play'} size={13} />}
                  {launching ? '打开中' : active ? '切换' : '打开'}
                </button>
              </td>
            </tr>
          )
        })}
      </tbody>
    </table>
  )
}
