import { useMemo, useState } from 'react'
import { useResourceList } from '../components/useResourceList'
import { useServerResources } from '../servers/useServerResources'
import { memoryPercent, percent, ServerResourceDetails } from '../servers/ServerResourceDetails'
import '../servers/resources.css'
import { elapsedLabel, retrySeconds, useStatusClock } from '../lib/statusTime'
import type { HopResult, RouteView, ServerView, TestOutcome } from '../types'
import { Icon } from '../icons'
import { KeyDialog } from '../sshkeys/KeyDialog'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { Modal } from '../components/Modal'
import { HopResults } from '../components/HopResults'
import { ServerDialog, type ServerSavePayload } from '../components/ServerDialog'
import { DesktopWorkspace, DetailRows, DetailSection } from '../components/DesktopWorkspace'

interface ServersPageProps {
  servers: ServerView[]
  routes: RouteView[]
  loading?: boolean
  onSave: (payload: ServerSavePayload) => Promise<string | void>
  onDelete: (id: string) => Promise<void>
  onConnect: (id: string) => Promise<void>
  onStop: (id: string) => Promise<void>
  onOpenTerminal: (id: string) => void
  onTest: (id: string) => Promise<TestOutcome>
  onTestDraft: (payload: ServerSavePayload) => Promise<TestOutcome>
  onResetHostKey: (address: string) => Promise<void>
}

const statusText: Record<string, string> = {
  connected: '已连接',
  connecting: '连接中',
  retrying: '重连中',
  waiting: '等待确认',
  failed: '连接失败',
  idle: '闲置',
  blocked: '自动连接受阻',
  stopped: '已停止',
}

function isTransientStatus(status: string) {
  return status === 'connecting' || status === 'retrying' || status === 'waiting'
}

function serverStatusLabel(server: ServerView) {
  if (server.status === 'connecting' || server.status === 'retrying') {
    return server.hasConnected ? '重连中' : '连接中'
  }
  if (server.status === 'connected' && !server.ownSession) return '使用中'
  return statusText[server.status] ?? server.status
}

function ServerState({ server, now }: { server: ServerView; now: number }) {
  const retry = server.status === 'retrying' ? retrySeconds(server.retryAt, now) : 0
  const detail = server.status === 'connected' && server.connectedAt
    ? elapsedLabel(server.connectedAt, now)
    : retry > 0
      ? `${retry}s 后重试`
      : ''
  const kind = server.status === 'idle' ? 'stopped' : server.status
  return (
    <span className="desktop-state" data-state={kind} title={server.error || undefined}>
      {serverStatusLabel(server)}{detail ? ` · ${detail}` : ''}
      {server.hasConnected && isTransientStatus(server.status) && server.status !== 'waiting' && server.retryCount
        ? ` · 第 ${server.retryCount} 次`
        : ''}
    </span>
  )
}

export function ServersPage({ servers, routes, loading = false, onSave, onDelete, onConnect, onStop, onOpenTerminal, onTest, onTestDraft, onResetHostKey }: ServersPageProps) {
  const [editing, setEditing] = useState<ServerView | null | undefined>(undefined)
  const [deleting, setDeleting] = useState<ServerView | null>(null)
  const [testing, setTesting] = useState<string | null>(null)
  const [acting, setActing] = useState<string | null>(null)
  const [testResult, setTestResult] = useState<{ name: string; ok: boolean; steps: HopResult[]; error?: string } | null>(null)
  const [resetTarget, setResetTarget] = useState<ServerView | null>(null)
  const [showKeys, setShowKeys] = useState(false)
  const now = useStatusClock()
  const routeNames = useMemo(() => new Map(routes.map(route => [route.id, route.name])), [routes])
  const { selected, visible, search, noMatches, table, rowProps, selectSaved } = useResourceList(loading ? [] : servers, '服务器', server => {
    const route = server.upstreamRouteId ? routeNames.get(server.upstreamRouteId) : '直连'
    return [server.name, `${server.host}:${server.port}`, server.user, route].join(' ')
  })
  const readingFor = useServerResources(visible)
  const active = selected && ['connected', 'connecting', 'retrying', 'waiting'].includes(selected.status)

  const runAction = async (id: string, action: (id: string) => Promise<void>) => {
    if (acting) return
    setActing(id)
    try {
      await action(id)
    } finally {
      setActing(null)
    }
  }

  const runTest = async (server: ServerView) => {
    if (testing) return
    setTesting(server.id)
    try {
      const result = await onTest(server.id)
      if (!result.cancelled) setTestResult({ name: server.name, ok: result.ok, steps: result.steps ?? [], error: result.error })
    } catch (err) {
      setTestResult({ name: server.name, ok: false, steps: [], error: err instanceof Error ? err.message : '测试失败' })
    } finally {
      setTesting(null)
    }
  }

  const addressOf = (server: ServerView) => `${server.host}:${server.port}`
  const selectedRoute = selected?.upstreamRouteId
    ? routeNames.get(selected.upstreamRouteId) ?? '入口链不存在'
    : '直连'

  return (
    <>
      <DesktopWorkspace
        title="服务器"
        description="SSH 连接、认证与入口链配置。"
        loading={loading}
        loadingLabel="正在加载服务器…"
        toolbar={(
          <>
            <button className="btn btn-primary btn-small" onClick={() => setEditing(null)}><Icon name="plus" size={14} />新建服务器</button>
            <button className="btn btn-secondary btn-small" disabled={!selected} onClick={() => selected && setEditing(selected)}><Icon name="edit" size={13} />编辑</button>
            <span className="desktop-toolbar-divider" aria-hidden="true" />
            <button className="btn btn-secondary btn-small" disabled={!selected || acting !== null} onClick={() => selected && void runAction(selected.id, active ? onStop : onConnect)}>
              <Icon name={active ? 'stop' : 'play'} size={13} />{selected && acting === selected.id ? active ? '停止中…' : '连接中…' : active ? '停止' : '连接'}
            </button>
            <button className="btn btn-secondary btn-small" disabled={!selected || testing !== null} onClick={() => selected && void runTest(selected)}><Icon name="refresh" size={13} />{selected && testing === selected.id ? '测试中…' : '测试'}</button>
            <button className="btn btn-secondary btn-small" disabled={!selected} onClick={() => selected && onOpenTerminal(selected.id)}>
              <Icon name="terminal" size={13} />打开终端
            </button>
            <button className="btn btn-secondary btn-small" onClick={() => setShowKeys(true)}><Icon name="key" size={14} />本机密钥</button>
            {search}
          </>
        )}
        details={selected ? (
          <>
            <header className="desktop-detail-heading">
              <h2 className="selectable-text">{selected.name || addressOf(selected)}</h2>
              <ServerState server={selected} now={now} />
            </header>
            <DetailSection title="连接信息">
              <DetailRows rows={[
                { label: '地址', value: addressOf(selected), mono: true },
                { label: '用户名', value: selected.user },
                { label: '认证', value: selected.authType === 'key' ? 'SSH 私钥' : '密码' },
                { label: '主机密钥', value: selected.fingerprint || '首次连接时确认', mono: true },
                { label: '入口链', value: selectedRoute },
                ...(selected.connectedAt && selected.status === 'connected' ? [{ label: '连接时长', value: elapsedLabel(selected.connectedAt, now) }] : []),
                ...(selected.activeSessions ? [{ label: '活动连接', value: selected.activeSessions }] : []),
              ]} />
            </DetailSection>
            <ServerResourceDetails reading={readingFor(selected)} />
            {(selected.usedBy?.length ?? 0) > 0 && (
              <DetailSection title="引用此服务器">
                <ul className="desktop-reference-list">
                  {selected.usedBy?.map((ref) => <li key={`${ref.kind}-${ref.id}`}>{refKindText(ref.kind)} · {ref.name || ref.id}</li>)}
                </ul>
              </DetailSection>
            )}
            {selected.error && !isTransientStatus(selected.status) && (
              <div className="desktop-error" title={selected.error}>{selected.error}</div>
            )}
            <div className="desktop-detail-footer">
              <button className="btn btn-secondary btn-small" disabled={acting !== null} onClick={() => setResetTarget(selected)}><Icon name="refresh" size={13} />重置指纹</button>
              <button className="btn btn-danger btn-small" onClick={() => setDeleting(selected)}><Icon name="trash" size={13} />删除服务器</button>
            </div>
          </>
        ) : (
          <div className="desktop-detail-empty">选择一台服务器查看连接信息。</div>
        )}
      >
        {visible.length > 0 ? (
          <table ref={table} className="desktop-table server-list" aria-label="服务器列表">
            <thead>
              <tr>
                <th className="server-column-name">名称</th><th className="server-column-address">地址</th>
                <th className="server-column-state">状态</th><th className="resource-value">CPU</th>
                <th className="resource-value">内存</th><th className="resource-value">磁盘 I/O</th>
              </tr>
            </thead>
            <tbody>
              {visible.map((server, index) => {
                const reading = readingFor(server)
                return (
                  <tr key={server.id} {...rowProps(index)}>
                    <td><button className="desktop-row-button" aria-pressed={selected?.id === server.id}>{server.name || addressOf(server)}</button></td>
                    <td className="mono" title={addressOf(server)}>{addressOf(server)}</td>
                    <td><ServerState server={server} now={now} /></td>
                    <td className="resource-value">{percent(reading?.cpu)}</td>
                    <td className="resource-value">{memoryPercent(reading)}</td>
                    <td className="resource-value" title={reading?.disk?.name}>{percent(reading?.disk?.busy)}</td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        ) : servers.length > 0 ? noMatches : (
          <div className="desktop-empty">
            <Icon name="server" size={23} />
            <strong>还没有服务器</strong>
            <span>添加 SSH 服务器后，可在这里管理连接与引用。</span>
            <button className="btn btn-primary btn-small" onClick={() => setEditing(null)}><Icon name="plus" size={13} />新建服务器</button>
          </div>
        )}
      </DesktopWorkspace>

      {editing !== undefined && (
        <ServerDialog server={editing} routes={routes} onClose={() => setEditing(undefined)} onSave={async payload => selectSaved(await onSave(payload) || payload.id)} onTest={onTestDraft} />
      )}
      {deleting && (
        <ConfirmDialog
          title="删除服务器"
          message={`确定删除「${deleting.name}」？仍被链路或转发引用时会被拒绝。`}
          onCancel={() => setDeleting(null)}
          onConfirm={async () => { await onDelete(deleting.id); setDeleting(null) }}
        />
      )}
      {resetTarget && (
        <ConfirmDialog
          title="重置主机密钥"
          message={`确定移除 ${addressOf(resetTarget)} 已保存的主机密钥？下次连接时会要求重新确认指纹。`}
          confirmLabel="重置指纹"
          onCancel={() => setResetTarget(null)}
          onConfirm={async () => { await onResetHostKey(addressOf(resetTarget)); setResetTarget(null) }}
        />
      )}
      {showKeys && <KeyDialog onClose={() => setShowKeys(false)} />}
      {testResult && (
        <Modal
          title={`测试 · ${testResult.name}`}
          subtitle="使用已保存的 SSH 配置和入口链测试。"
          onClose={() => setTestResult(null)}
          width={680}
          footer={<button className="btn btn-primary" onClick={() => setTestResult(null)}>关闭</button>}
        >
          <HopResults results={testResult.steps} ok={testResult.ok} error={testResult.error} />
        </Modal>
      )}
    </>
  )
}

function refKindText(kind: string) {
  switch (kind) {
    case 'route': return '链路'
    case 'forward': return '转发'
    case 'proxy': return '代理'
    case 'browser': return '浏览器'
    default: return '引用'
  }
}
