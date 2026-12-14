import { hopKindLabel } from '../types'
import { useEffect, useLayoutEffect, useMemo, useRef, useState } from 'react'
import type { RouteHop, RoutePreview, RouteProxyView, RouteView, ServerView, TestOutcome } from '../types'
import { Icon } from '../icons'
import { useResourceList } from '../components/useResourceList'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { HopResults } from '../components/HopResults'
import { RouteEditor } from '../components/RouteEditor'
import type { ServerSavePayload } from '../components/ServerDialog'
import type { ProxySavePayload } from '../components/ProxyDialog'
import { DesktopWorkspace, DetailSection } from '../components/DesktopWorkspace'
import { buildRouteRows, type RouteRow } from './routeRows'
import './RoutesPage.css'

interface RoutesPageProps {
  routes: RouteView[]
  servers: ServerView[]
  proxies: RouteProxyView[]
  loading?: boolean
  initialSelectedId?: string | null
  nodeRevisions?: ReadonlyMap<string, number>
  onSave: (payload: { id: string; name: string; hops: RouteHop[] }) => Promise<string | void>
  onDelete: (id: string) => Promise<void>
  onTest: (id: string) => Promise<TestOutcome>
  onPreview: (hops: RouteHop[]) => Promise<RoutePreview>
  onCreateServer: (payload: ServerSavePayload) => Promise<string | void>
  onTestServerDraft: (payload: ServerSavePayload) => Promise<TestOutcome>
  onCreateProxy: (payload: ProxySavePayload) => Promise<string | void>
}

export function RoutesPage({ routes, servers, proxies, nodeRevisions, loading = false, initialSelectedId = null, onSave, onDelete, onTest, onPreview, onCreateServer, onTestServerDraft, onCreateProxy }: RoutesPageProps) {
  const [editing, setEditing] = useState<RouteView | null | undefined>(undefined)
  const [deleting, setDeleting] = useState<RouteView | null>(null)
  const [testing, setTesting] = useState<string | null>(null)
  const [tests, setTests] = useState(() => new Map<string, RouteTest>())
  const inFlight = useRef<{ id: string; revision: string } | null>(null)
  const rows = useMemo(() => buildRouteRows(routes, servers, proxies, nodeRevisions), [routes, servers, proxies, nodeRevisions])
  const { visible, selected, table, search, noMatches, rowProps, selectSaved } = useResourceList(
    loading ? [] : rows, '链路', row => row.search, initialSelectedId,
  )
  const detailHeading = useRef<HTMLElement>(null)

  useEffect(() => {
    detailHeading.current?.closest('.desktop-detail-pane')?.scrollTo(0, 0)
  }, [selected?.id])

  // Forget superseded results even when a route is later edited back to its old shape.
  useLayoutEffect(() => {
    const pending = inFlight.current
    if (pending && !rows.some(row => row.route.id === pending.id && row.revision === pending.revision)) {
      inFlight.current = null
      setTesting(null)
    }
    setTests(current => {
      if (!current.size) return current
      const kept = new Map<string, RouteTest>()
      for (const row of rows) {
        const test = current.get(row.route.id)
        if (test?.revision === row.revision) kept.set(row.route.id, test)
      }
      return kept.size === current.size ? current : kept
    })
  }, [rows])

  const runTest = async ({ route, revision }: RouteRow) => {
    if (testing || route.error || inFlight.current) return
    const request = { id: route.id, revision }
    inFlight.current = request
    setTesting(route.id)
    let result: TestOutcome
    try {
      result = await onTest(route.id)
    } catch (err) {
      result = { ok: false, steps: [], error: err instanceof Error ? err.message : '测试失败' }
    }
    if (inFlight.current !== request) return
    inFlight.current = null
    setTesting(null)
    if (result.cancelled) return
    const test = { ...result, steps: result.steps ?? [], revision, at: new Date() }
    setTests(current => new Map(current).set(route.id, test))
  }

  const testFor = (row: RouteRow) => {
    const test = tests.get(row.route.id)
    return test?.revision === row.revision ? test : undefined
  }
  const activeTest = selected && testFor(selected)
  const testingSelected = selected?.route.id === testing
  const testTitle = testing && !testingSelected ? `正在测试「${routes.find(r => r.id === testing)?.name || '其他链路'}」` : selected?.route.error

  return (
    <>
      <DesktopWorkspace
        className="routes-workspace"
        title="链路"
        description="按顺序连接 SSH、代理和 Tor 网络，最后一跳是出口。"
        loading={loading}
        loadingLabel="正在加载链路…"
        toolbar={(
          <>
            <button className="btn btn-primary btn-small" onClick={() => setEditing(null)}><Icon name="plus" size={14} />新建链路</button>
            <button className="btn btn-secondary btn-small" disabled={!selected} onClick={() => selected && setEditing(selected.route)}><Icon name="edit" size={13} />编辑</button>
            <span className="desktop-toolbar-divider" aria-hidden="true" />
            <button className="btn btn-secondary btn-small" disabled={!selected || !!selected.route.error || testing !== null}
              title={testTitle} onClick={() => selected && void runTest(selected)}>
              <Icon name="refresh" size={13} />{testing ? '测试中…' : '测试链路'}
            </button>
            {search}
          </>
        )}
        details={selected ? (
          <>
            <header ref={detailHeading} className="desktop-detail-heading">
              <h2 className="selectable-text">{selected.route.name}</h2>
            </header>
            {selected.route.error && <div className="desktop-error">{selected.route.error}</div>}
            {testingSelected ? (
              <DetailSection title="正在逐跳测试…"><span className="loading-spinner" role="status" /></DetailSection>
            ) : activeTest && (
              <DetailSection title={`上次测试 · ${activeTest.at.toLocaleTimeString('zh-CN', { hour12: false })}`}>
                <div className="route-test" role="status">
                  {activeTest.steps.some(step => step.exitUnverified) && <p className="route-exit-warning">代理握手已完成，出口未验证</p>}
                  <HopResults results={activeTest.steps} ok={activeTest.ok} error={activeTest.error} />
                </div>
              </DetailSection>
            )}
            <RoutePath row={selected} />
            {!!selected.route.warnings?.length && (
              <DetailSection title="配置提示">
                <ul className="desktop-warning-list">{selected.route.warnings.map((text, i) => <li key={i}>{text}</li>)}</ul>
              </DetailSection>
            )}
            {selected.refs.length > 0 && (
              <DetailSection title={`引用此链路 · ${selected.refs.length}`}>
                <ul className="desktop-reference-list">{selected.refs.map(ref => (
                  <li key={`${ref.kind}-${ref.id}`}><span>{ref.label}</span>{ref.name || ref.id}</li>
                ))}</ul>
              </DetailSection>
            )}
            <div className="desktop-detail-footer">
              <button className="btn btn-danger btn-small" disabled={selected.refs.length > 0} onClick={() => setDeleting(selected.route)}>
                <Icon name="trash" size={13} />删除链路
              </button>
              {selected.refs.length > 0 && <span className="desktop-muted">解除上方引用后可删除</span>}
            </div>
          </>
        ) : <div className="desktop-detail-empty">{routes.length ? '请调整搜索条件。' : '选择链路查看连接顺序。'}</div>}
      >
        {visible.length > 0 ? (
          <table ref={table} className="desktop-table" aria-label="链路列表">
            <thead><tr><th className="route-column-name">名称</th><th>连接路径</th><th className="route-column-hops">跳数</th><th className="route-column-status">状态</th></tr></thead>
            <tbody>
              {visible.map((row, index) => {
                const { route, path, hops } = row
                const active = selected === row
                return (
                  <tr key={route.id} {...rowProps(index)} onDoubleClick={() => setEditing(route)}>
                    <td><button className="desktop-row-button" title={route.name} aria-pressed={active}>{route.name}</button></td>
                    <td title={path}><span className="route-path-text">{path || '链路为空'}</span></td>
                    <td>{route.error ? '—' : hops.length}</td>
                    <td><RouteStatus row={row} testing={testing === route.id} result={testFor(row)} /></td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        ) : routes.length ? noMatches : (
          <div className="desktop-empty"><Icon name="chain" size={23} /><strong>还没有链路</strong><span>新建链路后，可按顺序组合 SSH、SOCKS5 和 Tor。</span><button className="btn btn-primary btn-small" onClick={() => setEditing(null)}><Icon name="plus" size={13} />新建链路</button></div>
        )}
      </DesktopWorkspace>

      {editing !== undefined && (
        <RouteEditor route={editing} servers={servers} proxies={proxies} routes={routes} onClose={() => setEditing(undefined)}
          onSave={async payload => selectSaved(await onSave(payload) || payload.id)} onPreview={onPreview}
          onCreateServer={onCreateServer} onTestServerDraft={onTestServerDraft} onCreateProxy={onCreateProxy} />
      )}
      {deleting && <ConfirmDialog title="删除链路" message={`确定删除「${deleting.name}」？`} onCancel={() => setDeleting(null)} onConfirm={async () => { await onDelete(deleting.id); setDeleting(null) }} />}
    </>
  )
}

type RouteTest = TestOutcome & { revision: string; at: Date }

function RouteStatus({ row, testing, result }: { row: RouteRow; testing: boolean; result?: RouteTest }) {
  if (row.route.error) return <span className="desktop-state" data-state="failed">配置错误</span>
  if (testing) return <span className="desktop-state" data-state="connecting">测试中…</span>
  if (result) {
    if (result.steps.some(step => step.exitUnverified)) return <span className="desktop-state" data-state="waiting">出口未验证</span>
    return <span className="desktop-state" data-state={result.ok ? 'connected' : 'failed'}>{result.ok ? '测试通过' : '测试失败'}</span>
  }
  if (row.route.warnings?.length) return <span className="desktop-state" data-state="waiting">配置提示</span>
  return <span className="desktop-state" data-state="stopped">已保存</span>
}

function RoutePath({ row }: { row: RouteRow }) {
  const { route, hops } = row
  const title = route.error ? '所选节点' : `实际连接顺序 · ${hops.length} 跳`
  return (
    <DetailSection title={title}>
      {hops.length ? (
        <ol className="route-path">
          {hops.map((hop, i) => (
            <li key={i}>
              <span className="desktop-route-index">{i + 1}</span>
              <div className="selectable-text">
                <strong>{hop.name}</strong>
                {hop.kind !== 'tor' && <small>{hopKindLabel[hop.kind]}{hop.address && hop.address !== hop.name ? ` · ${hop.address}` : ''}</small>}
                {hop.entry && <small>来自入口链 · {hop.entry}</small>}
              </div>
              {i === hops.length - 1 && !route.error && <span className="desktop-route-egress">出口</span>}
            </li>
          ))}
        </ol>
      ) : <p className="desktop-muted">链路为空。</p>}
    </DetailSection>
  )
}
