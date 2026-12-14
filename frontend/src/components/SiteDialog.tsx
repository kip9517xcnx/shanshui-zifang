import {useNotice} from './Toast'
import { useState } from 'react'
import type { BrowserView, Site } from '../types'
import { Modal } from './Modal'
import { useDirtyDialog } from './useDirtyDialog'
import { useFormDirty } from './useFormDirty'

const permissionOptions = [
  { key: 'camera', label: '摄像头' },
  { key: 'microphone', label: '麦克风' },
  { key: 'geolocation', label: '定位' },
  { key: 'notifications', label: '通知' },
  { key: 'clipboard', label: '剪贴板' },
]

interface SiteDialogProps {
  browser: BrowserView
  site?: Site | null
  initial?: Pick<Site, 'name' | 'url'>
  defaultKeepLogin: boolean
  onClose: () => void
  onSave: (payload: {
    id: string
    name: string
    browserId: string
    url: string
    keepLogin: boolean
    loginMode: string
    allowedPermissions: string[]
    allowWebRTC: boolean
  }) => Promise<void>
}

export function SiteDialog({ browser, site, initial, defaultKeepLogin, onClose, onSave }: SiteDialogProps) {
  const [name, setName] = useState(site?.name ?? initial?.name ?? '')
  const [url, setURL] = useState(site?.url ?? initial?.url ?? '')
  const [loginMode, setLoginMode] = useState<'inherit' | 'persist' | 'ephemeral'>(
    site?.loginMode === 'persist' || site?.loginMode === 'ephemeral' ? site.loginMode : 'inherit',
  )
  const [permissions, setPermissions] = useState<string[]>(site?.allowedPermissions ?? [])
  const [allowWebRTC, setAllowWebRTC] = useState(Boolean(site?.allowWebRTC))
  const [saving, setSaving] = useState(false)
  const notify=useNotice()
  const dirty = useFormDirty({ name, url, loginMode, permissions, allowWebRTC })
  const { requestClose, confirmNode } = useDirtyDialog(onClose, dirty)

  const togglePermission = (key: string) => {
    setPermissions((previous) =>
      previous.includes(key) ? previous.filter((item) => item !== key) : [...previous, key],
    )
  }

  const submit = async () => {
    if (saving) return
    setSaving(true)
    try {
      await onSave({
        id: site?.id ?? '',
        name: name.trim(),
        browserId: browser.id,
        url: url.trim(),
        keepLogin: loginMode === 'persist' || loginMode === 'inherit',
        loginMode,
        allowedPermissions: permissions,
        allowWebRTC,
      })
      onClose()
    } catch (err) {
      notify(err instanceof Error ? err.message : '保存站点失败','error')
    } finally {
      setSaving(false)
    }
  }

  return (
    <Modal
      title={site ? '编辑站点' : '添加站点'}
      subtitle={`站点会保存在浏览器「${browser.name}」中，并作为标签打开。`}
      onClose={requestClose}
      footer={
        <>
          <button className="btn btn-secondary" onClick={requestClose} disabled={saving}>取消</button>
          <button className="btn btn-primary" onClick={submit} disabled={saving}>
            {saving ? '保存中…' : '保存站点'}
          </button>
        </>
      }
    >
      <div className="form-grid">
        <label className="field">
          <span>站点名称</span>
          <input value={name} onChange={(event) => setName(event.target.value)} placeholder="例如：公司 OA" />
        </label>
        <label className="field">
          <span>地址</span>
          <input value={url} onChange={(event) => setURL(event.target.value)} placeholder="https://example.com/" />
          {browser.localOnly && <span className="field-hint">仅本机浏览器建议填写 127.0.0.1 的本地转发地址。</span>}
        </label>
        <label className="field">
          <span>登录态</span>
          <select value={loginMode} onChange={(event) => {
            const value = event.target.value
            if (value === 'inherit' || value === 'persist' || value === 'ephemeral') setLoginMode(value)
          }}>
            <option value="inherit">跟随全局</option>
            <option value="persist">保留登录</option>
            <option value="ephemeral">关闭即清理</option>
          </select>
          {loginMode === 'inherit' && (
            <span className="field-hint">当前全局默认：{defaultKeepLogin ? '保留登录' : '关闭即清理'}；可在设置页修改。</span>
          )}
        </label>
        <label className="field checkbox-field">
          <input type="checkbox" checked={allowWebRTC} onChange={(event) => setAllowWebRTC(event.target.checked)} />
          <span>允许 WebRTC（可能绕过代理 UDP）</span>
        </label>
        <div className="field form-grid-full">
          <span>站点权限</span>
          <div className="permission-grid">
            {permissionOptions.map((option) => (
              <label key={option.key} className="permission-item">
                <input
                  type="checkbox"
                  checked={permissions.includes(option.key)}
                  onChange={() => togglePermission(option.key)}
                />
                <span>{option.label}</span>
              </label>
            ))}
          </div>
        </div>
      </div>

      {confirmNode}
    </Modal>
  )
}
