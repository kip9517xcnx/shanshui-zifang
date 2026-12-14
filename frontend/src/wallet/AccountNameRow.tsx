import { useLayoutEffect, useRef, useState, type FormEvent, type ReactNode } from 'react'
import { useNotice } from '../components/Toast'
import { Icon } from '../icons'
import { errorText } from './useWallet'

export function AccountNameRow({
  defaultName,
  name,
  onSave,
  children,
}: {
  defaultName: string
  name?: string
  onSave: (name: string) => Promise<void>
  children: ReactNode
}) {
  const [editing, setEditing] = useState(false)
  const [saving, setSaving] = useState(false)
  const row = useRef<HTMLDivElement>(null)
  const restoreFocus = useRef(false)
  const notify = useNotice()
  const editLabel = '重命名' + defaultName
  function finish() {
    restoreFocus.current = !!row.current?.contains(document.activeElement)
    setEditing(false)
  }
  async function saveName(e: FormEvent<HTMLFormElement>) {
    e.preventDefault()
    if (saving) return
    const value = String(new FormData(e.currentTarget).get('name') ?? '').trim()
    setSaving(true)
    try {
      await onSave(value === defaultName ? '' : value)
      finish()
    } catch (err) {
      notify(errorText(err), 'error')
    } finally {
      setSaving(false)
    }
  }
  useLayoutEffect(() => {
    if (!editing && restoreFocus.current) {
      restoreFocus.current = false
      row.current?.querySelector<HTMLButtonElement>('[role="menuitemradio"]')?.focus({ preventScroll: true })
    }
  }, [editing])
  return (
    <div
      className="wallet-account-row"
      ref={row}
      role="none"
      onKeyDown={(e) => {
        if (e.key === 'F2') {
          e.preventDefault()
          setEditing(true)
        }
      }}
    >
      {editing ? (
        <form
          className="wallet-account-edit"
          onBlur={(e) => {
            if (!e.currentTarget.contains(e.relatedTarget)) setEditing(false)
          }}
          onKeyDown={(e) => {
            e.stopPropagation()
            if (e.key === 'Escape' && !e.nativeEvent.isComposing && !saving) {
              e.preventDefault()
              finish()
            }
          }}
          onSubmit={saveName}
        >
          <input
            name="name"
            aria-label={defaultName + '的名称'}
            defaultValue={name || defaultName}
            placeholder={defaultName}
            autoFocus
            autoComplete="off"
            readOnly={saving}
            onFocus={(e) => e.currentTarget.select()}
          />
          <button type="submit" className="wallet-account-action" aria-label="保存名称" title="保存名称" aria-disabled={saving}>
            <Icon name="check" size={15} />
          </button>
          <button type="button" className="wallet-account-action" aria-label="取消编辑" title="取消编辑" onClick={finish} disabled={saving}>
            <Icon name="close" size={14} />
          </button>
        </form>
      ) : (
        <>
          {children}
          <button
            type="button"
            className="wallet-account-action"
            role="menuitem"
            tabIndex={-1}
            aria-label={editLabel}
            aria-keyshortcuts="F2"
            title={editLabel + '（F2）'}
            onClick={() => setEditing(true)}
          >
            <Icon name="edit" size={14} />
          </button>
        </>
      )}
    </div>
  )
}
