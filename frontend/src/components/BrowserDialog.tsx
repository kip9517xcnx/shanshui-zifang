import {useNotice} from './Toast'
import { useState } from 'react'
import timeZones from '../../../internal/browseridentity/timezones.json'
import type { BrowserSavePayload, BrowserSessionRestoreMode, BrowserView, RouteView } from '../types'
import { Modal } from './Modal'
import { useDirtyDialog } from './useDirtyDialog'
import { useFormDirty } from './useFormDirty'

interface BrowserDialogProps {
  browser?: BrowserView | null
  routeLocked?: boolean
  routes: RouteView[]
  onClose: () => void
  onSave: (payload: BrowserSavePayload) => Promise<void>
}

export function BrowserDialog({ browser, routeLocked, routes, onClose, onSave }: BrowserDialogProps) {
  const [name, setName] = useState(browser?.name ?? '')
  const [routeId, setRouteId] = useState(browser?.fixedLocal ? '' : browser?.routeId ?? '')
  const [timeZone, setTimeZone] = useState(browser?.timeZone ?? '')
  const [domainCheck, setDomainCheck] = useState(!browser?.disableDomainWhitelist)
  const [sessionRestoreMode, setSessionRestoreMode] = useState<BrowserSessionRestoreMode>(browser?.sessionRestoreMode ?? 'ask')
  const [restoreTemporaryTabs, setRestoreTemporaryTabs] = useState(browser?.restoreTemporaryTabs ?? false)
  const [saving, setSaving] = useState(false)
  const notify=useNotice()
  const selectedRoute = routes.find((route) => route.id === routeId)
  const egress = selectedRoute?.expanded?.length
    ? selectedRoute.expanded[selectedRoute.expanded.length - 1]?.name
    : undefined
  const dirty = useFormDirty({ name, routeId, timeZone, domainCheck, sessionRestoreMode, restoreTemporaryTabs })
  const { requestClose, confirmNode } = useDirtyDialog(onClose, dirty)

  const submit = async () => {
    if (saving) return
    setSaving(true)
    try {
      await onSave({
        id: browser?.id ?? '',
        name: name.trim() || '浏览器',
        routeId,
        timeZone,
        disableDomainWhitelist: routeId !== '' && !domainCheck,
        sessionRestoreMode,
        restoreTemporaryTabs: sessionRestoreMode !== 'never' && restoreTemporaryTabs,
      })
      onClose()
    } catch (err) {
      notify(err instanceof Error ? err.message : '保存浏览器失败','error')
    } finally {
      setSaving(false)
    }
  }

  return (
    <Modal
      title={browser ? '编辑浏览器' : '新建浏览器'}
      subtitle="每个浏览器的资料和登录状态独立。多个浏览器可共用一条链路。"
      onClose={requestClose}
      footer={
        <>
          <button className="btn btn-secondary" onClick={requestClose} disabled={saving}>取消</button>
          <button className="btn btn-primary" onClick={submit} disabled={saving}>
            {saving ? '保存中…' : '保存浏览器'}
          </button>
        </>
      }
    >
      <div className="form-grid">
        <label className="field">
          <span>浏览器名称</span>
          <input value={name} onChange={(event) => setName(event.target.value)} placeholder="例如：A 浏览器" />
        </label>
        <label className="field">
          <span>网站时区</span>
          <select value={timeZone} onChange={(event) => setTimeZone(event.target.value)}>
            {Object.entries(timeZones).map(([id, label]) => <option key={id} value={id}>{label}</option>)}
          </select>
          <span className="field-hint">{timeZone ? '自选时区会改变指纹保护配置，页面尺寸留白仍保留。' : '默认 UTC，有助于与其他用户保持一致的时区特征。'}</span>
          {browser && timeZone !== (browser.timeZone ?? '') && <span className="field-hint">重新打开这个浏览器后生效。</span>}
        </label>
        <label className="field form-grid-full">
          <span>绑定链路</span>
          <select value={routeId} disabled={browser?.fixedLocal || routeLocked} onChange={(event) => setRouteId(event.target.value)}>
            <option value="">不绑定（仅本机）</option>
            {routes.map((route) => (
              <option key={route.id} value={route.id}>{route.name}</option>
            ))}
          </select>
          {browser?.fixedLocal
            ? <span className="field-hint">内置本机浏览器固定使用本机转发。访问外部站点请新建浏览器。</span>
            : routeLocked && <span className="field-hint">关闭这个浏览器窗口后可更换链路。</span>}
          {selectedRoute && (
            <span className="field-hint">
              {selectedRoute.hops.length} 个显式节点 · 最后一跳出口：{egress ?? '未展开'}
            </span>
          )}
          {selectedRoute?.warnings?.length ? (
            <span className="field-hint warning">{selectedRoute.warnings[0]}</span>
          ) : null}
        </label>
      </div>
      <label className="field form-grid-full">
        <span>关闭时仍打开的标签</span>
        <select value={sessionRestoreMode} onChange={(event) => setSessionRestoreMode(event.target.value as BrowserSessionRestoreMode)}>
          <option value="ask">每次打开浏览器时询问</option>
          <option value="always">始终自动恢复</option>
          <option value="never">不再询问，直接打开起始页</option>
        </select>
        <span className="field-hint">恢复时会重新核对当前白名单和本机转发。</span>
      </label>
      {sessionRestoreMode !== 'never' && (
        <label className="field checkbox-field">
          <input type="checkbox" checked={restoreTemporaryTabs} onChange={event => setRestoreTemporaryTabs(event.target.checked)} />
          <span>同时保存临时标签的网址以供恢复。重开后使用全新的临时资料。</span>
        </label>
      )}
      {routeId && (
        <label className="field checkbox-field">
          <input type="checkbox" checked={domainCheck} onChange={(event) => setDomainCheck(event.target.checked)} />
          <span>启用域名白名单</span>
        </label>
      )}
      {routeId && !domainCheck && (
        <div className="hint">关闭后外部网站不再按域名白名单拦截；本机地址仍然拦截。</div>
      )}
      <div className="hint">
        {routeId
          ? '外部访问仅通过这条链路。链路断开时，浏览器会阻止外部访问。'
          : '仅本机浏览器只能访问 127.0.0.1 的转发端口，不能访问外部网站。'}
      </div>

      {confirmNode}
    </Modal>
  )
}
