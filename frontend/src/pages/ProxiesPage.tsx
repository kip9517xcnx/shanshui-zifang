import { useMemo, useState } from 'react'
import { useResourceList } from '../components/useResourceList'
import type { HopResult, RouteProxyView, RouteView, TestOutcome } from '../types'
import { Icon } from '../icons'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { Modal } from '../components/Modal'
import { HopResults } from '../components/HopResults'
import { ProxyDialog, type ProxySavePayload } from '../components/ProxyDialog'
import { DesktopWorkspace, DetailRows, DetailSection } from '../components/DesktopWorkspace'

interface ProxiesPageProps {
  proxies: RouteProxyView[]
  routes: RouteView[]
  loading?: boolean
  onSave: (payload: ProxySavePayload) => Promise<string | void>
  onDelete: (id: string) => Promise<void>
  onTest: (id: string) => Promise<TestOutcome>
}

export function ProxiesPage({ proxies, routes, loading = false, onSave, onDelete, onTest }: ProxiesPageProps) {
  const [editing, setEditing] = useState<RouteProxyView | null | undefined>(undefined)
  const [deleting, setDeleting] = useState<RouteProxyView | null>(null)
  const [testing, setTesting] = useState<string | null>(null)
  const [testResult, setTestResult] = useState<{ name: string; ok: boolean; steps: HopResult[]; error?: string } | null>(null)
  const routeNames = useMemo(() => new Map(routes.map(route => [route.id, route.name])), [routes])
  const entryRoute = (proxy: RouteProxyView) => proxy.upstreamRouteId
    ? routeNames.get(proxy.upstreamRouteId) ?? '配置缺失'
    : '直连'
  const { selected, visible, search, noMatches, table, rowProps, selectSaved } = useResourceList(loading ? [] : proxies, '代理', proxy =>
    [proxy.name, `${proxy.host}:${proxy.port}`, proxy.type, proxy.username, entryRoute(proxy)].join(' '))

  const runTest = async (proxy: RouteProxyView) => {
    if (testing) return
    setTesting(proxy.id)
    try {
      const result = await onTest(proxy.id)
      if (!result.cancelled) setTestResult({ name: proxy.name, ok: result.ok, steps: result.steps ?? [], error: result.error })
    } catch (err) {
      setTestResult({ name: proxy.name, ok: false, steps: [], error: err instanceof Error ? err.message : '测试失败' })
    } finally {
      setTesting(null)
    }
  }

  return (
    <>
      <DesktopWorkspace
        title="代理"
        description="SOCKS5 代理节点，可用于链路连接。"
        loading={loading}
        loadingLabel="正在加载代理…"
        toolbar={(
          <>
            <button className="btn btn-primary btn-small" onClick={() => setEditing(null)}><Icon name="plus" size={14} />新建代理</button>
            <button className="btn btn-secondary btn-small" disabled={!selected} onClick={() => selected && setEditing(selected)}><Icon name="edit" size={13} />编辑</button>
            <span className="desktop-toolbar-divider" aria-hidden="true" />
            <button className="btn btn-secondary btn-small" disabled={!selected || testing !== null} onClick={() => selected && void runTest(selected)}><Icon name="refresh" size={13} />{selected && testing === selected.id ? '测试中…' : '测试'}</button>
            {search}
          </>
        )}
        details={selected ? (
          <>
            <header className="desktop-detail-heading"><h2 className="selectable-text">{selected.name || `${selected.host}:${selected.port}`}</h2></header>
            <DetailSection title="代理信息">
              <DetailRows rows={[
                { label: '类型', value: selected.type.toUpperCase() },
                { label: '地址', value: `${selected.host}:${selected.port}`, mono: true },
                { label: '用户名', value: selected.username || '无' },
                { label: '密码', value: selected.hasPassword ? '已加密保存' : '未设置' },
                { label: '入口链', value: entryRoute(selected) },
              ]} />
            </DetailSection>
            {(selected.usedBy?.length ?? 0) > 0 && (
              <DetailSection title="引用此代理">
                <ul className="desktop-reference-list">
                  {selected.usedBy?.map((ref) => <li key={`${ref.kind}-${ref.id}`}>{ref.kind === 'route' ? '链路' : ref.kind === 'server' ? '服务器' : '引用'} · {ref.name || ref.id}</li>)}
                </ul>
              </DetailSection>
            )}
            <div className="desktop-detail-footer">
              <button className="btn btn-danger btn-small" onClick={() => setDeleting(selected)}><Icon name="trash" size={13} />删除代理</button>
            </div>
          </>
        ) : <div className="desktop-detail-empty">选择一个代理查看配置与引用。</div>}
      >
        {visible.length > 0 ? (
          <table ref={table} className="desktop-table" aria-label="代理列表">
            <thead><tr><th className="proxy-column-name">名称</th><th className="proxy-column-address">地址</th><th className="proxy-column-route">入口链</th></tr></thead>
            <tbody>
              {visible.map((proxy, index) => (
                <tr key={proxy.id} {...rowProps(index)}>
                  <td><button className="desktop-row-button" aria-pressed={selected?.id === proxy.id}>{proxy.name || `${proxy.host}:${proxy.port}`}</button></td>
                  <td className="mono">{proxy.host}:{proxy.port}</td>
                  <td>{entryRoute(proxy)}</td>
                </tr>
              ))}
            </tbody>
          </table>
        ) : proxies.length > 0 ? noMatches : (
          <div className="desktop-empty"><Icon name="globe" size={23} /><strong>还没有代理</strong><span>添加 SOCKS5 代理后，可在链路中选择。</span><button className="btn btn-primary btn-small" onClick={() => setEditing(null)}><Icon name="plus" size={13} />新建代理</button></div>
        )}
      </DesktopWorkspace>

      {editing !== undefined && <ProxyDialog proxy={editing} routes={routes} onClose={() => setEditing(undefined)} onSave={async payload => selectSaved(await onSave(payload) || payload.id)} />}
      {deleting && <ConfirmDialog title="删除代理" message={`确定删除「${deleting.name}」？仍被链路引用时会被拒绝。`} onCancel={() => setDeleting(null)} onConfirm={async () => { await onDelete(deleting.id); setDeleting(null) }} />}
      {testResult && (
        <Modal title={`测试 · ${testResult.name}`} subtitle="测试 SOCKS5 握手，出口可达性尚未验证。" onClose={() => setTestResult(null)} width={680} footer={<button className="btn btn-primary" onClick={() => setTestResult(null)}>关闭</button>}>
          <HopResults results={testResult.steps} ok={testResult.ok} error={testResult.error} />
        </Modal>
      )}
    </>
  )
}
