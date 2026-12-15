import { useEffect, useMemo, useRef, useState } from 'react'
import { useSearchShortcut } from '../hooks/useSearchShortcut'
import type { LogLine } from '../types'
import { Icon } from '../icons'
import { DesktopWorkspace, DetailRows, DetailSection } from '../components/DesktopWorkspace'

interface LogsPageProps {
  logs: LogLine[]
  loading?: boolean
  onExport: () => void
  onRefresh: () => void
}

const pageSize = 20
const logDescription = '本地运行记录。密码、私钥和口令会脱敏，错误信息可能包含主机名或路径。'
const filters = ['全部', 'INFO', 'WARN', 'ERROR'] as const
const sourceLabels: Record<string, string> = {
  server: '服务器', proxy: '代理', route: '链路', forward: '转发', browser: '浏览器',
  tunnel: '旧版隧道', network: '网络', tray: '托盘', vault: '加密配置', app: '应用',
}

export function LogsPage({ logs, loading = false, onExport, onRefresh }: LogsPageProps) {
  const [filter, setFilter] = useState<(typeof filters)[number]>('全部')
  const [query, setQuery] = useState('')
  const [source, setSource] = useState('')
  const [selectedId, setSelectedId] = useState<string | null>(null)
  const [page, setPage] = useState(1)
  const search = useSearchShortcut()
  const listRef = useRef<HTMLDivElement>(null)

  const filteredLogs = useMemo(() => {
    const keyword = query.trim().toLowerCase()
    // The snapshot and live feed both supply logs oldest first.
    return logs.filter((line) =>
      (filter === '全部' || line.level === filter) &&
      (source === '' || line.source === source) &&
      (keyword === '' || line.text.toLowerCase().includes(keyword)),
    ).reverse()
  }, [logs, filter, source, query])
  const pageCount = Math.max(1, Math.ceil(filteredLogs.length / pageSize))
  const currentPage = Math.min(page, pageCount)
  const firstRow = (currentPage - 1) * pageSize
  const pageLogs = filteredLogs.slice(firstRow, firstRow + pageSize)
  const selected = pageLogs.find((line) => line.id === selectedId) ?? pageLogs[0] ?? null

  useEffect(() => {
    setPage((previous) => Math.min(previous, pageCount))
  }, [pageCount])

  function goToPage(nextPage: number) {
    setPage(nextPage)
    setSelectedId(null)
    listRef.current?.scrollTo({ top: 0 })
  }

  return (
    <DesktopWorkspace
      className="desktop-log-workspace"
      title="日志"
      description={logDescription}
      loading={loading}
      loadingLabel="正在读取日志…"
      toolbar={(
        <>
          <div className="desktop-segmented" aria-label="日志级别">
            {filters.map((item) => (
              <button key={item} className={filter === item ? 'is-active' : ''} aria-pressed={filter === item} onClick={() => {
                setFilter(item)
                goToPage(1)
              }}>{item}</button>
            ))}
          </div>
          <select className="desktop-select" value={source} onChange={(event) => {
            setSource(event.target.value)
            goToPage(1)
          }} aria-label="日志来源">
            <option value="">全部来源</option>
            {Object.entries(sourceLabels).map(([value, label]) => <option key={value} value={value}>{label}</option>)}
          </select>
          <label className="desktop-search" title="搜索日志 (Ctrl+F)">
            <Icon name="search" size={14} />
            <input ref={search} type="search" value={query} placeholder="搜索日志" aria-label="搜索日志"
              onChange={event => { setQuery(event.target.value); goToPage(1) }}
              onKeyDown={event => {
                if (event.key === 'Escape' && !event.nativeEvent.isComposing && query) {
                  event.preventDefault()
                  setQuery('')
                  goToPage(1)
                }
              }} />
          </label>
          <span className="desktop-toolbar-divider" aria-hidden="true" />
          <button className="btn btn-secondary btn-small" onClick={onRefresh}><Icon name="refresh" size={13} />刷新</button>
          <button className="btn btn-secondary btn-small" onClick={onExport} title="导出时替换已知配置身份、常见网络地址和本机路径，保留错误类型与对象关联。"><Icon name="external" size={13} />脱敏导出</button>
        </>
      )}
      details={selected ? (
        <>
          <header className="desktop-detail-heading">
            <h2>日志详情</h2>
            <span className={`desktop-log-level level-${selected.level.toLowerCase()}`}>{selected.level}</span>
          </header>
          <DetailSection title="记录信息">
            <DetailRows rows={[
              { label: '时间', value: selected.time, mono: true },
              { label: '级别', value: selected.level },
              { label: '来源', value: sourceLabels[selected.source] ?? selected.source },
            ]} />
          </DetailSection>
          <DetailSection title="完整消息"><pre className="desktop-log-message">{selected.text}</pre></DetailSection>
        </>
      ) : <div className="desktop-detail-empty">选择一条日志查看完整消息。</div>}
    >
      {pageLogs.length > 0 ? (
        <>
          <div className="desktop-log-scroll scroll-area" ref={listRef}>
            <table className="desktop-table desktop-log-table" aria-label="应用日志">
              <thead>
                <tr>
                  <th className="log-column-time" aria-sort="descending">时间</th>
                  <th className="log-column-level">级别</th>
                  <th className="log-column-source">来源</th>
                  <th>消息</th>
                </tr>
              </thead>
              <tbody>
                {pageLogs.map((line) => (
                  <tr key={line.id} data-selected={selected?.id === line.id} onClick={() => setSelectedId(line.id)}>
                    <td className="mono">{line.time}</td>
                    <td><span className={`desktop-log-level level-${line.level.toLowerCase()}`}>{line.level}</span></td>
                    <td>{sourceLabels[line.source] ?? line.source}</td>
                    <td><button className="desktop-row-button desktop-log-line" aria-pressed={selected?.id === line.id} title={line.text}>{line.text}</button></td>
                  </tr>
                ))}
              </tbody>
            </table>
          </div>
          {pageCount > 1 && (
            <div className="desktop-log-pagination" role="group" aria-label="日志分页">
              <button className="btn btn-secondary btn-small" disabled={currentPage === 1} onClick={() => goToPage(currentPage - 1)}>上一页</button>
              <span aria-live="polite">{currentPage} / {pageCount}</span>
              <button className="btn btn-secondary btn-small" disabled={currentPage === pageCount} onClick={() => goToPage(currentPage + 1)}>下一页</button>
            </div>
          )}
        </>
      ) : (
        <div className="desktop-empty desktop-log-empty">
          <Icon name="logs" size={23} />
          <strong>没有匹配的日志</strong>
          <span>调整来源、级别或搜索词后再查看。</span>
        </div>
      )}
    </DesktopWorkspace>
  )
}
