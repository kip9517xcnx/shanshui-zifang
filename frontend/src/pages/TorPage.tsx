import { useEffect, useState } from 'react'
import { DesktopWorkspace, DetailRows, DetailSection } from '../components/DesktopWorkspace'
import type { ComponentRuntimeState } from '../hooks/useComponentRuntime'
import { Icon } from '../icons'
import { newRequestId, requestWithAck } from '../lib/requests'
import type { BrowserView, RouteProxyView, RouteView, ServerView } from '../types'
import { retrySeconds, useStatusClock } from '../lib/statusTime'
import { includesTor, torSessionDetails, torSessionState, type SessionStatus, type TorSession } from './torSession'
import './TorPage.css'

type Circuit = {
  id: string
  status: string
  nodes: { fingerprint: string; name?: string }[]
}

interface TorPageProps {
  runtime: ComponentRuntimeState
  routes: RouteView[]
  servers: ServerView[]
  proxies: RouteProxyView[]
  browsers: BrowserView[]
  loadingRoutes: boolean
  onPrepare: () => void
  onOpenRoute: (id: string) => void
}

const circuitStates: Record<string, string> = {
  LAUNCHED: '正在建立', EXTENDED: '正在建立', BUILT: '已建立',
  GUARD_WAIT: '等待入口', FAILED: '建立失败', CLOSED: '已关闭',
}

function CircuitList({ sessionKey, hopIndex }: { sessionKey: string; hopIndex: number }) {
  const [circuits, setCircuits] = useState<Circuit[] | null>(null)
  const [error, setError] = useState('')

  useEffect(() => {
    let active = true
    let timer = 0
    const refresh = async () => {
      const requestId = newRequestId()
      try {
        const result = await requestWithAck<{ circuits: Circuit[] }>({
          request: 'tor:circuits-request', payload: { requestId, sessionKey, hopIndex },
          successEvent: 'tor:circuits', errorEvent: 'tor:circuits-error',
          match: (data) => data?.requestId === requestId, timeoutMs: 6000,
        })
        if (active) {
          setCircuits(result.circuits || [])
          setError('')
        }
      } catch (error) {
        if (active) {
          setCircuits(null)
          setError((error instanceof Error && error.message) || '读取 Tor 线路失败')
        }
      } finally {
        if (active) timer = window.setTimeout(refresh, 5000)
      }
    }
    void refresh()
    return () => { active = false; window.clearTimeout(timer) }
  }, [sessionKey, hopIndex])

  if (error) return <p className="desktop-error tor-detail-error selectable-text">{error}</p>
  if (circuits === null) return <p className="desktop-muted">正在读取…</p>
  if (circuits.length === 0) return <p className="desktop-muted">暂无线路</p>
  return (
    <div className="tor-circuits">
      {circuits.map((circuit) => (
        <details key={circuit.id} className="tor-circuit">
          <summary>
            <span>线路 {circuit.id}</span>
            <span>{circuitStates[circuit.status] || circuit.status}</span>
          </summary>
          {circuit.nodes.length ? (
            <ol className="tor-circuit-nodes">
              {circuit.nodes.map((node, index) => (
                <li key={`${node.fingerprint}-${index}`}>
                  <span>{index + 1}</span>
                  <div>
                    <strong className="selectable-text">{node.name || 'Tor 节点'}</strong>
                    <small className="selectable-text">{node.fingerprint}</small>
                  </div>
                </li>
              ))}
            </ol>
          ) : <p className="desktop-muted">节点信息尚未生成</p>}
        </details>
      ))}
    </div>
  )
}

function RetryCountdown({ retryAt }: { retryAt: number }) {
  const now = useStatusClock()
  const seconds = retrySeconds(retryAt, now)
  return seconds > 0 ? `${seconds} 秒后开始` : '即将开始'
}

function ownerName(key: string, browsers: BrowserView[], servers: ServerView[]) {
  if (key.startsWith('wallet:')) return '钱包'
  if (key.startsWith('brw:')) {
    const browser = browsers.find((item) => item.id === key.slice(4))
    return `浏览器 · ${browser?.name || '未知浏览器'}`
  }
  if (key.startsWith('srv:') || key.startsWith('fwd:')) {
    const server = servers.find((item) => item.id === key.slice(4))
    return `${key.startsWith('srv:') ? '服务器' : '转发'} · ${server?.name || '未知服务器'}`
  }
  if (key.startsWith('ssh-terminal:')) {
    const server = servers.find((item) => item.id === key.slice(key.lastIndexOf(':') + 1))
    return `终端 · ${server?.name || '未知服务器'}`
  }
  return '链路会话'
}

function relatedRouteId(status: SessionStatus, routes: RouteView[], servers: ServerView[]) {
  if (routes.some((route) => route.id === status.routeId)) return status.routeId
  if (!status.routeId.startsWith('runtime:server:')) return undefined
  const server = servers.find((item) => item.id === status.routeId.slice('runtime:server:'.length))
  return routes.find((route) => route.id === server?.upstreamRouteId)?.id
}

function routeName(status: SessionStatus, routes: RouteView[], servers: ServerView[]) {
  const route = routes.find((item) => item.id === relatedRouteId(status, routes, servers))
  if (status.routeId.startsWith('runtime:server:')) {
    const server = servers.find((item) => item.id === status.routeId.slice('runtime:server:'.length))
    return route ? `${route.name} → ${server?.name || '服务器'}` : '服务器链路'
  }
  return route?.name || '链路会话'
}

export function TorPage({ runtime, routes, servers, proxies, browsers, loadingRoutes, onPrepare, onOpenRoute }: TorPageProps) {
  const [sessions, setSessions] = useState<SessionStatus[]>([])
  const [sessionsLoading, setSessionsLoading] = useState(true)
  const [sessionsError, setSessionsError] = useState('')
  const [selectedKey, setSelectedKey] = useState('')

  useEffect(() => {
    let active = true
    let timer = 0
    const refresh = async () => {
      const requestId = newRequestId()
      try {
        const result = await requestWithAck<{ sessions: SessionStatus[] }>({
          request: 'tor:sessions-request', payload: { requestId },
          successEvent: 'tor:sessions', errorEvent: 'tor:sessions-error',
          match: (data) => data?.requestId === requestId, timeoutMs: 5000,
        })
        if (active) {
          setSessions(result.sessions || [])
          setSessionsError('')
        }
      } catch (error) {
        if (active) setSessionsError((error instanceof Error && error.message) || '读取会话状态失败')
      } finally {
        if (active) {
          setSessionsLoading(false)
          timer = window.setTimeout(refresh, 1500)
        }
      }
    }
    void refresh()
    return () => { active = false; window.clearTimeout(timer) }
  }, [])

  const torSessions: TorSession[] = sessions.flatMap((status) =>
    (status.hops || []).filter((hop) => hop.kind === 'tor').map((hop) => ({
      key: `session/${status.sessionKey}/${hop.index}`, status, hop,
    })),
  )
  const savedRoutes = routes.filter(includesTor)
  const chosenSession = torSessions.find((item) => item.key === selectedKey)
  const chosenRoute = savedRoutes.find((item) => `route/${item.id}` === selectedKey)
  const selectedSession = chosenSession ?? (!chosenRoute ? torSessions[0] : undefined)
  const selectedRoute = chosenRoute ?? (!selectedSession ? savedRoutes[0] : undefined)
  const stale = !!sessionsError
  const selectedState = selectedSession && torSessionDetails(selectedSession, stale)

  const activeRouteId = selectedSession
    ? relatedRouteId(selectedSession.status, routes, servers)
    : selectedRoute?.id
  const componentText = runtime.phase === 'ready'
    ? `已就绪${runtime.version ? ` · ${runtime.version}` : ''}`
    : runtime.phase === 'checking' ? '正在检测' : runtime.phase === 'failed' ? '准备失败' : '未就绪'
  const savedPath = (route: RouteView) => {
    if (route.expanded?.length) return route.expanded.map((hop) => hop.name || 'Tor 网络').join(' → ')
    return route.hops.map((hop) => {
      if (hop.kind === 'tor') return 'Tor 网络'
      if (hop.kind === 'server') return servers.find((server) => server.id === hop.id)?.name || '缺失服务器'
      return proxies.find((proxy) => proxy.id === hop.id)?.name || '缺失代理'
    }).join(' → ')
  }

  return (
    <DesktopWorkspace
      className="tor-workspace"
      title="Tor 网络"
      description="Tor 组件、运行会话和关联链路。"
      toolbar={(
        <>
          {runtime.phase !== 'ready' && <button className="btn btn-primary btn-small" disabled={runtime.phase === 'checking'} onClick={onPrepare}><Icon name="play" size={13} />准备组件</button>}
          <button className="btn btn-secondary btn-small" disabled={!activeRouteId} onClick={() => activeRouteId && onOpenRoute(activeRouteId)}><Icon name="chain" size={13} />查看链路</button>
        </>
      )}
      details={selectedSession && selectedState ? (
        <>
          <header className="desktop-detail-heading">
            <h2 className="selectable-text">{routeName(selectedSession.status, routes, servers)}</h2>
            <span className="desktop-state" data-state={selectedState.style}>{selectedState.text}</span>
          </header>
          <DetailSection title="会话信息">
            <DetailRows rows={[
              { label: '使用者', value: ownerName(selectedSession.status.sessionKey, browsers, servers) },
              { label: 'Tor 位置', value: `第 ${selectedSession.hop.index + 1} 跳` },
              ...(selectedState.circuitKey && selectedSession.status.state !== 'ready' ? [{ label: 'Tor 状态', value: '已连接' }] : []),
              ...(selectedState.phase ? [{ label: '连接阶段', value: selectedState.phase }] : []),
              ...(selectedState.retryAt ? [{
                label: '下次重试',
                value: <>
                  {selectedSession.status.retryCount ? `第 ${selectedSession.status.retryCount} 次 · ` : ''}
                  <RetryCountdown key={selectedState.retryAt} retryAt={selectedState.retryAt} />
                </>,
              }] : []),
            ]} />
          </DetailSection>
          <DetailSection title="实际链路">
            <ol className="desktop-route-list">
              {selectedSession.status.hops.map((hop) => (
                <li key={hop.index}>
                  <span className="desktop-route-index">{hop.index + 1}</span>
                  <span className="selectable-text">{hop.name || (hop.kind === 'tor' ? 'Tor 网络' : '节点')}</span>
                </li>
              ))}
            </ol>
          </DetailSection>
          {selectedState.error && <div className="desktop-error selectable-text">{selectedState.error}</div>}
          {selectedState.circuitKey && (
            <DetailSection title="Tor 线路">
              <CircuitList key={selectedState.circuitKey} sessionKey={selectedSession.status.sessionKey} hopIndex={selectedSession.hop.index} />
            </DetailSection>
          )}
        </>
      ) : selectedRoute ? (
        <>
          <header className="desktop-detail-heading">
            <h2 className="selectable-text">{selectedRoute.name}</h2>
            <span className="desktop-state" data-state={selectedRoute.error ? 'failed' : 'stopped'}>
              {selectedRoute.error ? '配置错误' : '已保存'}
            </span>
          </header>
          <DetailSection title="链路节点">
            <p className="tor-route-path selectable-text">{savedPath(selectedRoute)}</p>
          </DetailSection>
          {(selectedRoute.usedBy?.length ?? 0) > 0 && (
            <DetailSection title="引用此链路">
              <ul className="desktop-reference-list">
                {selectedRoute.usedBy?.map((ref) => <li key={ref.kind + '-' + ref.id}>{ref.name || ref.id}</li>)}
              </ul>
            </DetailSection>
          )}
          {selectedRoute.error && <div className="desktop-error selectable-text">{selectedRoute.error}</div>}
        </>
      ) : (
        <div className="desktop-detail-empty">选择会话或链路查看详情。</div>
      )}
    >
      <div className="tor-component">
        <Icon name="shield" size={20} />
        <div><strong>Tor Expert Bundle</strong><span>{componentText}</span></div>
      </div>
      {sessionsError && <div className="desktop-error selectable-text" role="status">会话状态更新失败 · {sessionsError}</div>}
      <section className="tor-list-section" aria-label="运行中的会话">
        <h2>运行中的会话</h2>
        {sessionsLoading ? <p className="tor-empty">正在读取会话…</p> : torSessions.length ? (
          <table className="desktop-table" aria-label="Tor 会话列表">
            <thead><tr><th>链路</th><th>使用者</th><th>会话状态</th></tr></thead>
            <tbody>{torSessions.map((session) => {
              const state = torSessionState(session, stale)
              return <tr key={session.key} data-selected={selectedSession?.key === session.key} onClick={() => setSelectedKey(session.key)}>
                <td><button className="desktop-row-button" aria-pressed={selectedSession?.key === session.key}>{routeName(session.status, routes, servers)}{session.status.hops.filter((hop) => hop.kind === 'tor').length > 1 && ` · 第 ${session.hop.index + 1} 跳`}</button></td>
                <td title={ownerName(session.status.sessionKey, browsers, servers)}>{ownerName(session.status.sessionKey, browsers, servers)}</td>
                <td><span className="desktop-state" data-state={state.style}>{state.text}</span></td>
              </tr>
            })}</tbody>
          </table>
        ) : <p className="tor-empty">{stale ? '正在重新读取会话…' : '当前没有使用 Tor 的会话'}</p>}
      </section>
      <section className="tor-list-section" aria-label="已配置的链路">
        <h2>已配置的链路</h2>
        {loadingRoutes ? <p className="tor-empty">正在读取链路…</p> : savedRoutes.length ? (
          <table className="desktop-table tor-saved-table" aria-label="引用 Tor 的链路">
            <thead><tr><th>名称</th><th>节点</th></tr></thead>
            <tbody>{savedRoutes.map((route) => <tr key={route.id} data-selected={selectedRoute?.id === route.id} onClick={() => setSelectedKey(`route/${route.id}`)}>
              <td><button className="desktop-row-button" aria-pressed={selectedRoute?.id === route.id}>{route.name}</button></td>
              <td title={savedPath(route)}>{savedPath(route)}</td>
            </tr>)}</tbody>
          </table>
        ) : <p className="tor-empty">还没有配置 Tor 链路</p>}
      </section>
    </DesktopWorkspace>
  )
}
