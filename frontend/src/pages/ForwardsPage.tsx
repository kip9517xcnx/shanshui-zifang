import { useMemo, useState } from 'react'
import { useResourceList } from '../components/useResourceList'
import { retrySeconds, useStatusClock } from '../lib/statusTime'
import type { ForwardView, RouteView, ServerView } from '../types'
import { Icon } from '../icons'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { ForwardDialog, type ForwardSavePayload } from '../components/ForwardDialog'
import { DesktopWorkspace, DetailRows, DetailSection } from '../components/DesktopWorkspace'

interface ForwardsPageProps {
  forwards: ForwardView[]
  servers: ServerView[]
  routes: RouteView[]
  loading?: boolean
  onSave: (payload: ForwardSavePayload) => Promise<string | void>
  onDelete: (id: string) => Promise<void>
  onStart: (id: string) => Promise<void>
  onStop: (id: string) => Promise<void>
}

const routeStateText: Record<string, string> = {
  connected: '链路正常', ready: '链路正常', connecting: '链路连接中', retrying: '链路重连中',
  waiting: '等待主机确认', 'waiting-hostkey': '等待主机确认', degraded: '链路降级', failed: '链路失败', stopped: '链路未连接',
}

function routeStateLabel(forward: ForwardView, now: number) {
  const state = forward.routeState ?? ''
  if (state !== 'connecting' && state !== 'retrying') return routeStateText[state] ?? state
  let label = forward.routeHasConnected ? '链路重连中' : '链路连接中'
  if (forward.routeHasConnected && forward.routeRetryCount) label += ` · 第 ${forward.routeRetryCount} 次`
  const seconds = retrySeconds(forward.routeRetryAt, now)
  if (state === 'retrying' && seconds > 0) label += ` · ${seconds}s 后重试`
  return label
}

function formatBytes(value?: number) {
  const bytes = Math.max(0, value ?? 0)
  if (bytes < 1024) return `${bytes} B`
  if (bytes < 1024 * 1024) return `${(bytes / 1024).toFixed(1)} KB`
  if (bytes < 1024 * 1024 * 1024) return `${(bytes / (1024 * 1024)).toFixed(1)} MB`
  return `${(bytes / (1024 * 1024 * 1024)).toFixed(2)} GB`
}

function isTransientRouteState(state?: string) {
  return state === 'connecting' || state === 'retrying' || state === 'waiting' || state === 'waiting-hostkey' || state === 'degraded' || state === 'idle'
}

export function ForwardsPage({ forwards, servers, routes, loading = false, onSave, onDelete, onStart, onStop }: ForwardsPageProps) {
  const [editing, setEditing] = useState<ForwardView | null | undefined>(undefined)
  const [deleting, setDeleting] = useState<ForwardView | null>(null)
  const [pending, setPending] = useState<string | null>(null)
  const now = useStatusClock()
  const serverById = useMemo(() => new Map(servers.map(server => [server.id, server])), [servers])
  const routeNames = useMemo(() => new Map(routes.map(route => [route.id, route.name])), [routes])
  const serverName = (forward: ForwardView) => forward.serverName || serverById.get(forward.serverId)?.name || forward.serverId
  const entryRouteName = (forward: ForwardView) => {
    const server = serverById.get(forward.serverId)
    if (!server?.upstreamRouteId) return '直连'
    return routeNames.get(server.upstreamRouteId) ?? '入口链缺失'
  }
  const { selected, visible, search, noMatches, table, rowProps, selectSaved } = useResourceList(loading ? [] : forwards, '转发', forward =>
    [forward.name, `127.0.0.1:${forward.localPort}`, `${forward.remoteHost}:${forward.remotePort}`, serverName(forward), entryRouteName(forward)].join(' '))

  const toggle = async (forward: ForwardView) => {
    if (pending) return
    setPending(forward.id)
    try {
      if (forward.running) await onStop(forward.id)
      else await onStart(forward.id)
    } finally {
      setPending(null)
    }
  }

  return (
    <>
      <DesktopWorkspace
        title="转发"
        description="本机监听端口映射到服务器可访问的远端服务。"
        loading={loading}
        loadingLabel="正在加载转发…"
        toolbar={(
          <>
            <button className="btn btn-primary btn-small" onClick={() => setEditing(null)}><Icon name="plus" size={14} />新建转发</button>
            <button className="btn btn-secondary btn-small" disabled={!selected || selected.running} title={selected?.running ? '请先停止转发' : undefined} onClick={() => selected && setEditing(selected)}><Icon name="edit" size={13} />编辑</button>
            <span className="desktop-toolbar-divider" aria-hidden="true" />
            <button className="btn btn-secondary btn-small" disabled={!selected || pending !== null} onClick={() => selected && void toggle(selected)}>
              <Icon name={selected?.running ? 'stop' : 'play'} size={13} />{selected && pending === selected.id ? '处理中…' : selected?.running ? '停止' : '启动'}
            </button>
            {search}
          </>
        )}
        details={selected ? (
          <>
            <header className="desktop-detail-heading">
              <h2 className="selectable-text">{selected.name || `127.0.0.1:${selected.localPort}`}</h2>
              <span className="desktop-state" data-state={selected.running ? 'connected' : 'stopped'}>{selected.running ? '监听中' : '已停止'}</span>
            </header>
            <DetailSection title="端口映射">
              <DetailRows rows={[
                { label: '本机', value: `127.0.0.1:${selected.localPort}`, mono: true },
                { label: '远端', value: `${selected.remoteHost}:${selected.remotePort}`, mono: true },
                { label: '服务器', value: serverName(selected) },
                { label: '入口链', value: entryRouteName(selected) },
                { label: '自动启动', value: selected.autoStart ? '开启' : '关闭' },
              ]} />
            </DetailSection>
            {(selected.running || selected.bytesIn || selected.bytesOut) ? (
              <DetailSection title="流量统计">
                <DetailRows rows={[
                  { label: '下行', value: formatBytes(selected.bytesIn), mono: true },
                  { label: '上行', value: formatBytes(selected.bytesOut), mono: true },
                ]} />
              </DetailSection>
            ) : null}
            {selected.routeState && (
              <DetailSection title="链路状态">
                <p className={`desktop-state${selected.routeError && !isTransientRouteState(selected.routeState) ? ' is-error' : ''}`} data-state={selected.routeError ? 'retrying' : selected.routeState === 'connected' || selected.routeState === 'ready' ? 'connected' : 'stopped'}>{routeStateLabel(selected, now)}</p>
                {selected.routeError && <p className="desktop-error">{selected.routeError}</p>}
              </DetailSection>
            )}
            {selected.error && <div className="desktop-error">{selected.error}</div>}
            <div className="desktop-detail-footer">
              <button className="btn btn-danger btn-small" onClick={() => setDeleting(selected)}><Icon name="trash" size={13} />删除转发</button>
            </div>
          </>
        ) : <div className="desktop-detail-empty">选择一条转发查看映射目标和运行状态。</div>}
      >
        {visible.length > 0 ? (
          <table ref={table} className="desktop-table" aria-label="转发列表">
            <thead><tr><th className="forward-column-name">本机监听</th><th className="forward-column-target">远端目标</th><th className="forward-column-server">服务器</th><th className="forward-column-state">状态</th></tr></thead>
            <tbody>
              {visible.map((forward, index) => (
                <tr key={forward.id} {...rowProps(index)}>
                  <td><button className="desktop-row-button mono" aria-pressed={selected?.id === forward.id}>{forward.name || `127.0.0.1:${forward.localPort}`}</button></td>
                  <td className="mono">{forward.remoteHost}:{forward.remotePort}</td>
                  <td>{serverName(forward)}</td>
                  <td><span className="desktop-state" data-state={forward.routeError ? 'retrying' : forward.running ? 'connected' : 'stopped'}>{forward.routeError ? '链路异常' : forward.running ? '运行中' : '已停止'}</span></td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : forwards.length > 0 ? noMatches : (
          <div className="desktop-empty"><Icon name="forward" size={23} /><strong>还没有转发</strong><span>添加端口映射后，即可通过本机地址访问远端服务。</span><button className="btn btn-primary btn-small" onClick={() => setEditing(null)}><Icon name="plus" size={13} />新建转发</button></div>
        )}
      </DesktopWorkspace>

      {editing !== undefined && <ForwardDialog forward={editing} servers={servers} routes={routes} onClose={() => setEditing(undefined)} onSave={async payload => selectSaved(await onSave(payload) || payload.id)} />}
      {deleting && <ConfirmDialog title="删除转发" message={`确定删除「${deleting.name || `127.0.0.1:${deleting.localPort}`}」？运行中的转发会先停止。`} onCancel={() => setDeleting(null)} onConfirm={async () => { await onDelete(deleting.id); setDeleting(null) }} />}
    </>
  )
}
