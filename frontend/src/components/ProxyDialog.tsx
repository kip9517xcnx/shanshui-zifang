import {useNotice} from './Toast'
import { useState } from 'react'
import type { RouteProxyView, RouteView } from '../types'
import { Modal } from './Modal'
import { useDirtyDialog } from './useDirtyDialog'
import { useFormDirty } from './useFormDirty'

export interface ProxySavePayload {
  id: string
  name: string
  host: string
  port: number
  username: string
  password: string
  upstreamRouteId: string
}

interface ProxyDialogProps {
  proxy?: RouteProxyView | null
  routes: RouteView[]
  onClose: () => void
  onSave: (payload: ProxySavePayload) => Promise<string | void>
}

export function ProxyDialog({ proxy, routes, onClose, onSave }: ProxyDialogProps) {
  const [name, setName] = useState(proxy?.name ?? '')
  const [host, setHost] = useState(proxy?.host ?? '')
  const [port, setPort] = useState(String(proxy?.port ?? 1080))
  const [username, setUsername] = useState(proxy?.username ?? '')
  const [password, setPassword] = useState('')
  const [upstreamRouteId, setUpstreamRouteId] = useState(proxy?.upstreamRouteId ?? '')
  const [saving, setSaving] = useState(false)
  const notify=useNotice()
  const upstreamRoute = routes.find((route) => route.id === upstreamRouteId)
  const dirty = useFormDirty({ name, host, port, username, password, upstreamRouteId })
  const { requestClose, confirmNode } = useDirtyDialog(onClose, dirty)

  const submit = async () => {
    if (saving) return
    setSaving(true)
    try {
      await onSave({
        id: proxy?.id ?? '',
        name: name.trim(),
        host: host.trim(),
        port: Number(port) || 0,
        username: username.trim(),
        password,
        upstreamRouteId,
      })
      onClose()
    } catch (err) {
      notify(err instanceof Error ? err.message : '保存代理失败','error')
    } finally {
      setSaving(false)
    }
  }

  return (
    <Modal
      title={proxy ? '编辑代理' : '添加代理'}
      subtitle="目前支持 SOCKS5；入口链路可选。"
      onClose={requestClose}
      footer={
        <>
          <button className="btn btn-secondary" onClick={requestClose} disabled={saving}>取消</button>
          <button className="btn btn-primary" onClick={submit} disabled={saving}>
            {saving ? '保存中…' : '保存代理'}
          </button>
        </>
      }
    >
      <div className="form-grid">
        <label className="field">
          <span>名称</span>
          <input value={name} onChange={(event) => setName(event.target.value)} placeholder="例如：公司 SOCKS5" />
        </label>
        <label className="field">
          <span>类型</span>
          <select value="socks5" disabled>
            <option value="socks5">SOCKS5</option>
          </select>
        </label>
        <label className="field">
          <span>主机</span>
          <input value={host} onChange={(event) => setHost(event.target.value)} placeholder="127.0.0.1" />
        </label>
        <label className="field">
          <span>端口</span>
          <input value={port} onChange={(event) => setPort(event.target.value)} inputMode="numeric" />
        </label>
        <label className="field">
          <span>用户名（可选）</span>
          <input value={username} onChange={(event) => setUsername(event.target.value)} />
        </label>
        <label className="field">
          <span>密码（可选）</span>
          <input
            type="password"
            value={password}
            onChange={(event) => setPassword(event.target.value)}
            placeholder={proxy?.hasPassword ? '留空保留已保存密码' : '密码'}
          />
        </label>
        <label className="field form-grid-full">
          <span>入口链路（可选）</span>
          <select value={upstreamRouteId} onChange={(event) => setUpstreamRouteId(event.target.value)}>
            <option value="">直连（无入口链路）</option>
            {routes.map((route) => (
              <option key={route.id} value={route.id}>{route.name}</option>
            ))}
          </select>
          <span className="field-hint">
            {upstreamRoute
              ? '连接代理时会先展开这条链路；只有该链路首跳的入口链会继续展开。'
              : '直连；代理作为链路中间跳或出口时从本机直接连接。'}
          </span>
        </label>
      </div>

      {confirmNode}
    </Modal>
  )
}
