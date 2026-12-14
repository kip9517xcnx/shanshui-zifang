import {useNotice} from './Toast'
import { useState } from 'react'
import type { BrowserView } from '../types'
import { Modal } from './Modal'
import { useDirtyDialog } from './useDirtyDialog'
import { useFormDirty } from './useFormDirty'

interface WhitelistDialogProps {
  browser: BrowserView
  onClose: () => void
  onSave: (hosts: string[]) => Promise<void>
}

export function WhitelistDialog({ browser, onClose, onSave }: WhitelistDialogProps) {
  const [text, setText] = useState((browser.whitelist ?? []).join('\n'))
  const [saving, setSaving] = useState(false)
  const notify=useNotice()
  const dirty = useFormDirty(text)
  const { requestClose, confirmNode } = useDirtyDialog(onClose, dirty)

  const submit = async () => {
    if (saving) return
    setSaving(true)
    try {
      const hosts = text.split(/[\n,]/).map((item) => item.trim()).filter(Boolean)
      await onSave(hosts)
      onClose()
    } catch (err) {
      notify(err instanceof Error ? err.message : '保存白名单失败','error')
    } finally {
      setSaving(false)
    }
  }

  return (
    <Modal
      title="浏览器白名单"
      subtitle={`「${browser.name}」允许访问的外部主机；书签主机会自动放行。`}
      onClose={requestClose}
      footer={
        <>
          <button className="btn btn-secondary" onClick={requestClose} disabled={saving}>取消</button>
          <button className="btn btn-primary" onClick={submit} disabled={saving}>
            {saving ? '保存中…' : '保存白名单'}
          </button>
        </>
      }
    >
      <label className="field">
        <span>主机（每行一个）</span>
        <textarea
          className="whitelist-textarea"
          value={text}
          onChange={(event) => setText(event.target.value)}
          placeholder={'example.com\ninternal.example.com'}
          rows={10}
        />
        <span className="field-hint">
          填写域名会同时放行其子域名；IP 精确匹配。不支持 * 通配符。
        </span>
      </label>

      {confirmNode}
    </Modal>
  )
}
