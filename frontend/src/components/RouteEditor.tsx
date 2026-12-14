import { useNotice } from './Toast'
import { useEffect, useMemo, useRef, useState, type DragEvent } from 'react'
import { hopKindLabel } from '../types'
import type { RouteHop, RoutePreview, RouteProxyView, RouteView, ServerView, TestOutcome } from '../types'
import { Icon } from '../icons'
import { ConfirmDialog } from './ConfirmDialog'
import { Modal } from './Modal'
import { ServerDialog, type ServerSavePayload } from './ServerDialog'
import { ProxyDialog, type ProxySavePayload } from './ProxyDialog'
import './RouteEditor.css'

const maxExplicitHops = 8

type RouteDrag = { hop: RouteHop } | { index: number }
type CanvasDropTarget = { index: number; edge: 'before' | 'after' }

interface RouteEditorProps {
  route?: RouteView | null
  servers: ServerView[]
  proxies: RouteProxyView[]
  routes: RouteView[]
  onClose: () => void
  onSave: (payload: { id: string; name: string; hops: RouteHop[] }) => Promise<void>
  onPreview: (hops: RouteHop[]) => Promise<RoutePreview>
  onCreateServer: (payload: ServerSavePayload) => Promise<string | void>
  onTestServerDraft: (payload: ServerSavePayload) => Promise<TestOutcome>
  onCreateProxy: (payload: ProxySavePayload) => Promise<string | void>
}

export function RouteEditor({
  route, servers, proxies, routes, onClose, onSave, onPreview, onCreateServer, onTestServerDraft, onCreateProxy,
}: RouteEditorProps) {
  const [name, setName] = useState(route?.name ?? '')
  const [hops, setHops] = useState<RouteHop[]>(route?.hops ? [...route.hops] : [])
  const [preview, setPreview] = useState<RoutePreview>({})
  const [previewing, setPreviewing] = useState(hops.length > 0)
  const [retryPreview, setRetryPreview] = useState(false)
  const [saving, setSaving] = useState(false)
  const notify = useNotice()
  const [drag, setDrag] = useState<RouteDrag | null>(null)
  const [dropTarget, setDropTarget] = useState<CanvasDropTarget | null>(null)
  const [inlineDialog, setInlineDialog] = useState<'server' | 'proxy' | null>(null)
  const [closeConfirm, setCloseConfirm] = useState(false)
  const initial = useRef({ name: route?.name ?? '', hops: JSON.stringify(route?.hops ?? []) })
  const previewSeq = useRef(0)

  const [serverChoice, setSelectedServer] = useState('')
  const [proxyChoice, setSelectedProxy] = useState('')
  const selectedServer = servers.find(s => s.id === serverChoice)?.id ?? servers[0]?.id ?? ''
  const selectedProxy = proxies.find(p => p.id === proxyChoice)?.id ?? proxies[0]?.id ?? ''

  const entityName = useMemo(() => {
    const names = new Map<string, string>([['tor:tor', 'Tor 网络']])
    for (const server of servers) names.set(`server:${server.id}`, server.name || `${server.host}:${server.port}`)
    for (const proxy of proxies) names.set(`proxy:${proxy.id}`, proxy.name || `${proxy.host}:${proxy.port}`)
    return names
  }, [servers, proxies])

  const entityDetail = useMemo(() => {
    const details = new Map<string, string>()
    for (const server of servers) details.set(`server:${server.id}`, `${server.host}:${server.port}`)
    for (const proxy of proxies) details.set(`proxy:${proxy.id}`, `${proxy.host}:${proxy.port}`)
    return details
  }, [servers, proxies])

  const routesForInline = useMemo(
    () => routes.filter((item) => item.id !== route?.id),
    [routes, route?.id],
  )

  const dirty = name !== initial.current.name || JSON.stringify(hops) !== initial.current.hops
  const atLimit = hops.length >= maxExplicitHops
  const dragIndex = drag && 'index' in drag ? drag.index : null
  const overLimit = hops.length > maxExplicitHops
  const canSave = !saving && !previewing && !overLimit && !preview.error && !!preview.expanded?.length
  const firstExplicit = preview.expanded?.find(hop => !hop.inserted)

  const refreshPreview = async (next: RouteHop[]) => {
    const seq = ++previewSeq.current
    setRetryPreview(false)
    setPreview({})
    if (next.length === 0) {
      setPreviewing(false)
      return
    }
    setPreviewing(true)
    try {
      const result = await onPreview(next)
      if (seq !== previewSeq.current) return
      if (route && result.expanded?.some(hop => hop.inserted && hop.originRouteId === route.id)) {
        setPreview({ error: '入口链包含当前链路，会形成循环。请更换第一个节点。' })
      } else if (!result.error && !result.expanded?.length) {
        setRetryPreview(true)
        setPreview({ error: '未收到链路预览，请重试。' })
      } else {
        setPreview(result)
      }
    } catch (err) {
      if (seq !== previewSeq.current) return
      setRetryPreview(true)
      setPreview({ error: err instanceof Error ? err.message : '预览失败' })
    } finally {
      if (seq === previewSeq.current) setPreviewing(false)
    }
  }

  useEffect(() => {
    if (hops.length > 0) {
      void refreshPreview(hops)
    }
    return () => { previewSeq.current++ }
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [])

  const updateHops = (next: RouteHop[]) => {
    setHops(next)
    void refreshPreview(next)
  }

  const addHop = (kind: RouteHop['kind'], id: string, index = hops.length) => {
    if (saving || !id) return
    if (atLimit) {
      notify(`显式节点最多 ${maxExplicitHops} 个；更多跳请拆成入口链。`,'error')
      return
    }
    const next = [...hops]
    next.splice(index, 0, { kind, id })
    updateHops(next)
  }

  const moveHop = (index: number, delta: number) => {
    const target = index + delta
    if (target < 0 || target >= hops.length) return
    const next = [...hops]
    ;[next[index], next[target]] = [next[target], next[index]]
    updateHops(next)
  }

  const removeHop = (index: number) => {
    updateHops(hops.filter((_, i) => i !== index))
  }

  const startDrag = (event: DragEvent, source: RouteDrag) => {
    event.dataTransfer.effectAllowed = 'hop' in source ? 'copy' : 'move'
    event.dataTransfer.setData('application/x-shanshui-route-node', 'node')
    setDrag(source)
  }

  const endDrag = () => {
    setDrag(null)
    setDropTarget(null)
  }

  const dropHop = (target: number) => {
    endDrag()
    if (saving || dragIndex === null || dragIndex === target) return
    const next = [...hops]
    const [moved] = next.splice(dragIndex, 1)
    next.splice(target, 0, moved)
    updateHops(next)
  }

  const canvasDropTarget = (event: DragEvent<HTMLDivElement>): CanvasDropTarget => {
    const node = (event.target as Element).closest<HTMLElement>('[data-hop-index]')
    if (!node) return { index: hops.length, edge: 'before' }
    const { left, width } = node.getBoundingClientRect()
    return {
      index: Number(node.dataset.hopIndex),
      edge: event.clientX < left + width / 2 ? 'before' : 'after',
    }
  }

  const onCanvasDragOver = (event: DragEvent<HTMLDivElement>) => {
    if (!drag || saving) return
    event.preventDefault()
    event.dataTransfer.dropEffect = 'hop' in drag ? 'copy' : 'move'
    const target = canvasDropTarget(event)
    if (target.index !== dropTarget?.index || target.edge !== dropTarget?.edge) {
      setDropTarget(target)
    }
  }

  const onCanvasDragLeave = (event: DragEvent<HTMLDivElement>) => {
    if (!(event.relatedTarget instanceof Node) || !event.currentTarget.contains(event.relatedTarget)) {
      setDropTarget(null)
    }
  }

  const onCanvasDrop = (event: DragEvent<HTMLDivElement>) => {
    if (!drag || saving) return
    event.preventDefault()
    const target = canvasDropTarget(event)
    const position = target.edge === 'after' ? target.index + 1 : target.index
    if ('hop' in drag) {
      endDrag()
      addHop(drag.hop.kind, drag.hop.id, position)
    } else {
      dropHop(position > drag.index ? position - 1 : position)
    }
  }

  const requestClose = () => {
    if (saving) return
    if (!dirty) {
      onClose()
      return
    }
    setCloseConfirm(true)
  }

  const save = async () => {
    if (!canSave) return
    setSaving(true)
    try {
      await onSave({ id: route?.id ?? '', name: name.trim() || '链路', hops })
      initial.current = { name, hops: JSON.stringify(hops) }
      onClose()
    } catch (err) {
      notify(err instanceof Error ? err.message : '保存链路失败','error')
    } finally {
      setSaving(false)
    }
  }

  return (
    <Modal
      title={route ? '编辑链路' : '新建链路'}
      subtitle="节点从左到右连接，最后一跳是出口。"
      onClose={requestClose}
      closeDisabled={saving}
      width={860}
      footer={
        <>
          <button className="btn btn-secondary" onClick={requestClose} disabled={saving}>取消</button>
          <button className="btn btn-primary" onClick={save} disabled={!canSave}>
            {saving ? '保存中…' : '保存链路'}
          </button>
        </>
      }
    >
      <label className="field route-name-field">
        <span>链路名称</span>
        <input disabled={saving} value={name} onChange={(event) => setName(event.target.value)} placeholder="例如：公司出网链路" />
      </label>

      <details className="route-manual-add">
        <summary>手动添加（下拉选择）</summary>
        <div className="route-palette">
          <select disabled={saving} value={selectedServer} onChange={(event) => setSelectedServer(event.target.value)}>
            {servers.length === 0 && <option value="">暂无服务器</option>}
            {servers.map((server) => (
              <option key={server.id} value={server.id}>{server.name || `${server.host}:${server.port}`}</option>
            ))}
          </select>
          <button className="btn btn-secondary" disabled={saving || !selectedServer || atLimit} onClick={() => addHop('server', selectedServer)}>
            添加服务器
          </button>
          <select disabled={saving} value={selectedProxy} onChange={(event) => setSelectedProxy(event.target.value)}>
            {proxies.length === 0 && <option value="">暂无代理</option>}
            {proxies.map((proxy) => (
              <option key={proxy.id} value={proxy.id}>{proxy.name || `${proxy.host}:${proxy.port}`}</option>
            ))}
          </select>
          <button className="btn btn-secondary" disabled={saving || !selectedProxy || atLimit} onClick={() => addHop('proxy', selectedProxy)}>
            添加代理
          </button>
          <button className="btn btn-secondary" disabled={saving || atLimit} onClick={() => addHop('tor', 'tor')}>添加 Tor</button>
        </div>
      </details>

      <div className="route-canvas">
        <div className="route-canvas-palette">
          <div className="route-canvas-palette-head">
            <span>节点池</span>
            <span className={atLimit ? 'route-limit-hint limit' : 'route-limit-hint'}>
              {hops.length}/{maxExplicitHops} 个显式节点
            </span>
            <div className="route-canvas-create">
              <button className="link-button" disabled={saving} onClick={() => setInlineDialog('server')}>+ 服务器</button>
              <button className="link-button" disabled={saving} onClick={() => setInlineDialog('proxy')}>+ 代理</button>
            </div>
          </div>
          <div className="route-canvas-palette-list scroll-area">
            {servers.map((server) => (
              <div
                key={`palette-server-${server.id}`}
                className={`route-canvas-palette-node${atLimit ? ' at-limit' : ''}`}
                draggable={!atLimit}
                onDragStart={(event) => startDrag(event, { hop: { kind: 'server', id: server.id } })}
                onDragEnd={endDrag}
                onDoubleClick={() => addHop('server', server.id)}
                title={atLimit ? '已达到 8 个显式节点上限' : '拖入轨道或双击添加'}
              >
                <span className="route-canvas-kind">服务器</span>
                <span className="route-canvas-name">{server.name || `${server.host}:${server.port}`}</span>
              </div>
            ))}
            {proxies.map((proxy) => (
              <div
                key={`palette-proxy-${proxy.id}`}
                className={`route-canvas-palette-node proxy${atLimit ? ' at-limit' : ''}`}
                draggable={!atLimit}
                onDragStart={(event) => startDrag(event, { hop: { kind: 'proxy', id: proxy.id } })}
                onDragEnd={endDrag}
                onDoubleClick={() => addHop('proxy', proxy.id)}
                title={atLimit ? '已达到 8 个显式节点上限' : '拖入轨道或双击添加'}
              >
                <span className="route-canvas-kind">代理</span>
                <span className="route-canvas-name">{proxy.name || `${proxy.host}:${proxy.port}`}</span>
              </div>
            ))}
            <div className={`route-canvas-palette-node proxy${atLimit ? ' at-limit' : ''}`} draggable={!atLimit}
              onDragStart={(event) => startDrag(event, { hop: { kind: 'tor', id: 'tor' } })} onDragEnd={endDrag}
              onDoubleClick={() => addHop('tor', 'tor')} title="拖入轨道或双击添加">
              <span className="route-canvas-kind">网络</span><span className="route-canvas-name">Tor 网络</span>
            </div>
          </div>
        </div>
        <div
          className={`route-canvas-track${drag ? ' drop-active' : ''}`}
          onDragOver={onCanvasDragOver}
          onDragLeave={onCanvasDragLeave}
          onDrop={onCanvasDrop}
        >
          <div className="route-canvas-track-label">拖到节点两侧插入，拖到空白处追加</div>
          <div className="route-canvas-line">
            {hops.length === 0 && <div className="route-canvas-empty">把节点拖到这里</div>}
            {hops.map((hop, index) => (
              <div
                key={`canvas-${hop.kind}-${hop.id}-${index}`}
                className={`route-canvas-node${dragIndex === index ? ' dragging' : ''}`}
                data-hop-index={index}
                data-drop-edge={dropTarget?.index === index ? dropTarget.edge : undefined}
                draggable
                title={`${hopKindLabel[hop.kind]} · ${entityName.get(`${hop.kind}:${hop.id}`) ?? '缺失'}${entityDetail.has(`${hop.kind}:${hop.id}`) ? ` · ${entityDetail.get(`${hop.kind}:${hop.id}`)}` : ''}`}
                onDragStart={(event) => startDrag(event, { index })}
                onDragEnd={endDrag}
              >
                <span className="route-canvas-kind">{hopKindLabel[hop.kind]}</span>
                <span className="route-canvas-name">{entityName.get(`${hop.kind}:${hop.id}`) ?? '（缺失）'}</span>
                {index === 0 && <span className="route-canvas-first">首跳</span>}
                {index === hops.length - 1 && <span className="route-canvas-egress">出口</span>}
                {index < hops.length - 1 && <span className="route-canvas-arrow">→</span>}
                <button
                  className="route-canvas-remove"
                  disabled={saving}
                  title="移除节点"
                  aria-label="移除节点"
                  onClick={(event) => {
                    event.stopPropagation()
                    removeHop(index)
                  }}
                >
                  <Icon name="close" size={11} />
                </button>
              </div>
            ))}
            <div className="route-canvas-target" data-drop-edge={dropTarget?.index === hops.length ? 'before' : undefined}>
              目标
            </div>
          </div>
        </div>
      </div>

      <details className="route-exact-list">
        <summary>调整节点顺序</summary>
        <div className="route-track">
          {hops.length === 0 && <div className="route-track-empty">从节点池拖入节点。</div>}
          {hops.map((hop, index) => (
            <div
              key={`${hop.kind}-${hop.id}-${index}`}
              className={`route-node${dragIndex === index ? ' dragging' : ''}`}
              draggable
              onDragStart={(event) => startDrag(event, { index })}
              onDragEnd={endDrag}
              onDragOver={(event) => {
                if (dragIndex !== null) {
                  event.preventDefault()
                  event.dataTransfer.dropEffect = 'move'
                }
              }}
              onDrop={() => dropHop(index)}
            >
              <div className="route-node-index">{index + 1}</div>
              <div className="route-node-body">
                <div className="route-node-kind">{hopKindLabel[hop.kind]}</div>
                <div className="route-node-name">{entityName.get(`${hop.kind}:${hop.id}`) ?? '（缺失）'}</div>
              </div>
              {index === 0 && <div className="route-node-first">首跳</div>}
              {index === hops.length - 1 && <div className="route-node-egress">出口</div>}
              <div className="route-node-actions">
                <button className="icon-btn" title="上移" aria-label="上移" disabled={saving || index === 0} onClick={() => moveHop(index, -1)}><Icon name="chevronUp" size={13} /></button>
                <button className="icon-btn" title="下移" aria-label="下移" disabled={saving || index === hops.length - 1} onClick={() => moveHop(index, 1)}><Icon name="chevronDown" size={13} /></button>
                <button className="icon-btn danger" title="移除" aria-label="移除" disabled={saving} onClick={() => removeHop(index)}><Icon name="trash" size={13} /></button>
              </div>
            </div>
          ))}
        </div>
      </details>

      <div className="route-preview" aria-busy={previewing} aria-live="polite">
        <div className="route-preview-title">
          实际连接顺序 {previewing && <span className="hint">更新中…</span>}
        </div>
        {overLimit && <div className="wizard-error">旧链路超出 {maxExplicitHops} 个节点的保存上限，请先精简或拆成入口链。</div>}
        {preview.error && <div className="wizard-error">
          {preview.error}
          {retryPreview && <button className="link-button" onClick={() => void refreshPreview(hops)}>重新预览</button>}
        </div>}
        {hops.length === 0 && <div className="hint">加入节点后显示实际连接顺序。</div>}
        {!preview.error && (preview.expanded?.length ?? 0) > 0 && (
          <div className="route-preview-line">
            {preview.expanded?.map((hop) => (
              <div key={`${hop.index}-${hop.kind}-${hop.id}`} className={`route-preview-hop${hop.inserted ? ' inserted' : ''}`}>
                <span className="route-preview-number">{hop.index + 1}</span>
                <span className="route-preview-name">{hop.name || hop.id}</span>
                {hop.inserted && <span className="chip chip-muted">入口链 · {routes.find(item => item.id === hop.originRouteId)?.name || '未命名'}</span>}
                {hop === firstExplicit && hop.index > 0 && <span className="chip chip-small">所选首节点</span>}
                {hop.index === (preview.expanded?.length ?? 0) - 1 && <span className="chip chip-small">出口</span>}
              </div>
            ))}
            <div className="route-preview-target">目标</div>
          </div>
        )}
        {(preview.warnings?.length ?? 0) > 0 && (
          <ul className="route-warnings">
            {preview.warnings?.map((warning, index) => <li key={index}>{warning}</li>)}
          </ul>
        )}
      </div>


      {inlineDialog === 'server' && (
        <ServerDialog
          routes={routesForInline}
          onClose={() => setInlineDialog(null)}
          onTest={onTestServerDraft}
          onSave={async (payload) => {
            const id = await onCreateServer(payload)
            if (typeof id === 'string' && id) {
              addHop('server', id)
            }
          }}
        />
      )}
      {inlineDialog === 'proxy' && (
        <ProxyDialog
          routes={routesForInline}
          onClose={() => setInlineDialog(null)}
          onSave={async (payload) => {
            const id = await onCreateProxy(payload)
            if (typeof id === 'string' && id) {
              addHop('proxy', id)
            }
          }}
        />
      )}
      {closeConfirm && (
        <ConfirmDialog
          title="放弃未保存的修改"
          message="当前链路有未保存的修改，关闭后会丢失。确定关闭？"
          confirmLabel="放弃修改"
          onCancel={() => setCloseConfirm(false)}
          onConfirm={() => {
            setCloseConfirm(false)
            onClose()
          }}
        />
      )}
    </Modal>
  )
}
