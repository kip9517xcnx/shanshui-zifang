import {useNotice} from './Toast'
import { useState } from 'react'
import type { ForwardView, RouteView, ServerView } from '../types'
import { Modal } from './Modal'
import { useDirtyDialog } from './useDirtyDialog'
import { useFormDirty } from './useFormDirty'

export interface ForwardSavePayload {
  id: string
  name: string
  serverId: string
  localPort: number
  remoteHost: string
  remotePort: number
  autoStart: boolean
}

interface ForwardDialogProps {
  forward?: ForwardView | null
  servers: ServerView[]
  routes: RouteView[]
  onClose: () => void
  onSave: (payload: ForwardSavePayload) => Promise<void>
}

export function ForwardDialog({ forward, servers, routes, onClose, onSave }: ForwardDialogProps) {
  const [name, setName] = useState(forward?.name ?? '')
  const [serverId, setServerId] = useState(forward?.serverId ?? servers[0]?.id ?? '')
  const [localPort, setLocalPort] = useState(String(forward?.localPort ?? ''))
  const [remoteHost, setRemoteHost] = useState(forward?.remoteHost ?? '')
  const [remotePort, setRemotePort] = useState(String(forward?.remotePort ?? ''))
  const [autoStart, setAutoStart] = useState(Boolean(forward?.autoStart))
  const [saving, setSaving] = useState(false)
  const notify=useNotice()

  const selectedServer = servers.find((server) => server.id === serverId)
  const entryRoute = selectedServer?.upstreamRouteId
    ? routes.find((route) => route.id === selectedServer.upstreamRouteId)
    : undefined
  const dirty = useFormDirty({ name, serverId, localPort, remoteHost, remotePort, autoStart })
  const { requestClose, confirmNode } = useDirtyDialog(onClose, dirty)

  const submit = async () => {
    if (saving) return
    setSaving(true)
    try {
      await onSave({
        id: forward?.id ?? '',
        name: name.trim(),
        serverId,
        localPort: Number(localPort) || 0,
        remoteHost: remoteHost.trim(),
        remotePort: Number(remotePort) || 0,
        autoStart,
      })
      onClose()
    } catch (err) {
      notify(err instanceof Error ? err.message : '保存转发失败','error')
    } finally {
      setSaving(false)
    }
  }

  return (
    <Modal
      title={forward ? '编辑转发' : '添加转发'}
      subtitle="转发监听在 127.0.0.1，出口固定为绑定的服务器；服务器的入口链路会自动生效。"
      onClose={requestClose}
      footer={
        <>
          <button className="btn btn-secondary" onClick={requestClose} disabled={saving}>取消</button>
          <button className="btn btn-primary" onClick={submit} disabled={saving}>
            {saving ? '保存中…' : '保存转发'}
          </button>
        </>
      }
    >
      <div className="form-grid">
        <label className="field form-grid-full">
          <span>名称（可选）</span>
          <input value={name} onChange={(event) => setName(event.target.value)} placeholder="例如：内网 Web" />
        </label>
        <label className="field form-grid-full">
          <span>绑定服务器</span>
          <select value={serverId} onChange={(event) => setServerId(event.target.value)}>
            {servers.length === 0 && <option value="">暂无服务器</option>}
            {servers.map((server) => (
              <option key={server.id} value={server.id}>{server.name || `${server.host}:${server.port}`}</option>
            ))}
          </select>
          <span className="field-hint">
            {!selectedServer
              ? '请选择服务器。'
              : entryRoute
                ? `入口链：${entryRoute.name}；连接服务器时会自动展开。`
                : '该服务器直连，没有入口链。'}
          </span>
        </label>
        <label className="field">
          <span>本地端口</span>
          <input value={localPort} onChange={(event) => setLocalPort(event.target.value)} inputMode="numeric" placeholder="18080" />
        </label>
        <label className="field">
          <span>远端主机</span>
          <input value={remoteHost} onChange={(event) => setRemoteHost(event.target.value)} placeholder="10.0.0.10" />
        </label>
        <label className="field">
          <span>远端端口</span>
          <input value={remotePort} onChange={(event) => setRemotePort(event.target.value)} inputMode="numeric" placeholder="80" />
        </label>
        <label className="field checkbox-field">
          <input type="checkbox" checked={autoStart} onChange={(event) => setAutoStart(event.target.checked)} />
          <span>应用启动时自动运行（继承服务器的入口链和连接确认）</span>
        </label>
      </div>

      {confirmNode}
    </Modal>
  )
}
