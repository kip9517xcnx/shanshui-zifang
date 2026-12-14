import {useNotice} from './Toast'
import { useState } from 'react'
import { KeyDialog } from '../sshkeys/KeyDialog'
import { keyID } from '../sshkeys/catalog'
import type { RouteView, ServerView, TestOutcome } from '../types'
import { HopResults } from './HopResults'
import { Modal } from './Modal'
import { useDirtyDialog } from './useDirtyDialog'
import { useFormDirty } from './useFormDirty'

export interface ServerSavePayload {
  id: string
  name: string
  host: string
  port: number
  user: string
  authType: string
  password: string
  keyPath: string
  keyPassphrase: string
  upstreamRouteId: string
  autoConnect: boolean
}

interface ServerDialogProps {
  server?: ServerView | null
  routes: RouteView[]
  onClose: () => void
  onSave: (payload: ServerSavePayload) => Promise<string | void>
  onTest: (payload: ServerSavePayload) => Promise<TestOutcome>
}

export function ServerDialog({ server, routes, onClose, onSave, onTest }: ServerDialogProps) {
  const [name, setName] = useState(server?.name ?? '')
  const [host, setHost] = useState(server?.host ?? '')
  const [port, setPort] = useState(String(server?.port ?? 22))
  const [user, setUser] = useState(server?.user ?? '')
  const [authType, setAuthType] = useState(server?.authType === 'key' ? 'key' : 'password')
  const [password, setPassword] = useState('')
  const [keyPath, setKeyPath] = useState(server?.keyPath ?? '')
  const [keyPassphrase, setKeyPassphrase] = useState('')
  const [choosingKey, setChoosingKey] = useState(false)
  const [keyName, setKeyName] = useState('')
  const changeKey = (path: string, label = '') => {
    if (keyID(path) !== keyID(keyPath)) setKeyPassphrase('')
    setKeyPath(path); setKeyName(label)
  }
  const [upstreamRouteId, setUpstreamRouteId] = useState(server?.upstreamRouteId ?? '')
  const [autoConnect, setAutoConnect] = useState(server?.autoConnect ?? true)
  const [working, setWorking] = useState<'save' | 'test' | null>(null)
  const notify=useNotice()
  const [testResult, setTestResult] = useState<{ draft: string; outcome: TestOutcome } | null>(null)
  const upstreamRoute = routes.find((route) => route.id === upstreamRouteId)
  const dirty = useFormDirty({
    name, host, port, user, authType, password, keyPath, keyPassphrase, upstreamRouteId, autoConnect,
  })
  const { requestClose, confirmNode } = useDirtyDialog(onClose, dirty)

  const payload: ServerSavePayload = {
    id: server?.id ?? '', name: name.trim(), host: host.trim(), port: Number(port), user: user.trim(),
    authType, password, keyPath: keyPath.trim(), keyPassphrase, upstreamRouteId, autoConnect,
  }
  const draft = JSON.stringify(payload)
  const outcome = testResult?.draft === draft ? testResult.outcome : null

  const run = async (action: 'save' | 'test') => {
    if (working) return
    if (!Number.isInteger(payload.port) || payload.port < 1 || payload.port > 65535) {
      notify('端口必须是 1–65535 的整数','error')
      return
    }
    setWorking(action)
    try {
      if (action === 'test') {
        setTestResult(null)
        const outcome = await onTest(payload)
        if (!outcome.cancelled) setTestResult({ draft, outcome })
      } else {
        await onSave(payload)
        onClose()
      }
    } catch (err) {
      notify(err instanceof Error ? err.message : action === 'test' ? '测试连接失败' : '保存服务器失败','error')
    } finally {
      setWorking(null)
    }
  }

  return (
    <>
    <Modal
      title={server ? '编辑服务器' : '添加服务器'}
      subtitle="服务器只描述 SSH 连接；入口链路可选。"
      onClose={requestClose}
      footer={
        <>
          <button className="btn btn-secondary" onClick={requestClose}>取消</button>
          <button className="btn btn-secondary" onClick={() => void run('test')} disabled={working !== null}>
            {working === 'test' ? '测试中…' : '测试连接'}
          </button>
          <button className="btn btn-primary" onClick={() => void run('save')} disabled={working !== null}>
            {working === 'save' ? '保存中…' : '保存服务器'}
          </button>
        </>
      }
    >
      <div className="form-grid">
        <label className="field">
          <span>名称</span>
          <input value={name} onChange={(event) => setName(event.target.value)} placeholder="例如：公司跳板机" />
        </label>
        <label className="field">
          <span>主机</span>
          <input value={host} onChange={(event) => setHost(event.target.value)} placeholder="ssh.example.com" />
        </label>
        <label className="field">
          <span>端口</span>
          <input value={port} onChange={(event) => setPort(event.target.value)} inputMode="numeric" />
        </label>
        <label className="field">
          <span>用户名</span>
          <input value={user} onChange={(event) => setUser(event.target.value)} placeholder="root" />
        </label>
        <label className="field">
          <span>认证方式</span>
          <select value={authType} onChange={(event) => setAuthType(event.target.value)}>
            <option value="password">密码</option>
            <option value="key">私钥</option>
          </select>
        </label>
        {authType === 'password' ? (
          <label className="field">
            <span>密码</span>
            <input
              type="password"
              value={password}
              onChange={(event) => setPassword(event.target.value)}
              placeholder={server?.hasPassword ? '留空保留已保存密码' : '输入 SSH 密码'}
            />
          </label>
        ) : (
          <>
            <div className="field">
              <label htmlFor="server-key-path">{keyName ? '私钥路径 · ' + keyName : '私钥路径'}</label>
              <div className="key-field-action">
                <input id="server-key-path" value={keyPath} title={keyPath} onChange={event => changeKey(event.target.value)} placeholder="填写或选择密钥" />
                <button className="btn btn-secondary btn-small" onClick={() => setChoosingKey(true)} disabled={working !== null}>选择密钥…</button>
              </div>
            </div>
            <label className="field">
              <span>私钥口令（可选）</span>
              <input
                type="password"
                value={keyPassphrase}
                onChange={(event) => setKeyPassphrase(event.target.value)}
                placeholder={server?.hasKey && (!keyPath.trim() || keyID(keyPath.trim()) === keyID(server.keyPath ?? '')) ? '留空保留已保存口令' : '私钥口令'}
              />
            </label>
          </>
        )}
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
              ? '连接服务器时会先展开这条链路；只有该链路首跳的入口链会继续展开。转发使用此服务器时也会继承。'
              : '直连；转发绑定此服务器时同样直连。'}
          </span>
        </label>
        <label className="field checkbox-field form-grid-full">
          <input type="checkbox" checked={autoConnect} onChange={(event) => setAutoConnect(event.target.checked)} />
          <span>启动时自动连接（主机密钥未信任或会直连链路下游时跳过）</span>
        </label>
      </div>

      {outcome && <HopResults results={outcome.steps ?? []} ok={outcome.ok} error={outcome.error} />}
      {confirmNode}
    </Modal>
    {choosingKey && <KeyDialog selectedPath={keyPath} onClose={() => setChoosingKey(false)} onPick={key => { changeKey(key.path, key.name); setChoosingKey(false) }} />}
    </>
  )
}
