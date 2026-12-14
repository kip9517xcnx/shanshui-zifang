import {useNotice} from './Toast'
import { useState, type ReactNode } from 'react'
import { useModalFocusTrap } from './useModalFocusTrap'

interface ConfirmDialogProps {
  title: string
  children?: ReactNode
  message: string
  confirmLabel?: string
  busyLabel?: string
  danger?: boolean
  elevated?: boolean
  onCancel: () => void
  onConfirm: () => void | Promise<void>
}

export function ConfirmDialog({
  title,
  children,
  message,
  confirmLabel = '删除',
  busyLabel = '处理中…',
  danger = true,
  elevated = false,
  onCancel,
  onConfirm,
}: ConfirmDialogProps) {
  const [pending, setPending] = useState(false)
  const notify=useNotice()
  const cancel = () => {
    if (!pending) onCancel()
  }
  const { ref, onKeyDown } = useModalFocusTrap<HTMLDivElement>(cancel)

  const confirm = async () => {
    if (pending) return
    setPending(true)
    try {
      await onConfirm()
    } catch (err) {
      notify(err instanceof Error ? err.message : '操作失败','error')
    } finally {
      setPending(false)
    }
  }

  return (
    <div className={`modal-overlay${elevated ? ' modal-overlay-elevated' : ''}`} role="presentation">
      <div
        ref={ref}
        className="modal confirm-dialog"
        role="dialog"
        aria-modal="true"
        aria-label={title}
        tabIndex={-1}
        onKeyDown={onKeyDown}
      >
        <header className="site-modal-header">
          <h2>{title}</h2>
          <p>{message}</p>
        </header>

        {children && <div className="wizard-body">{children}</div>}
        <footer className="site-modal-footer">
          <button className="btn btn-secondary" autoFocus disabled={pending} onClick={cancel}>
            取消
          </button>
          <button className={danger ? 'btn btn-danger' : 'btn btn-primary'} disabled={pending} onClick={() => void confirm()}>
            {pending ? busyLabel : confirmLabel}
          </button>
        </footer>
      </div>
    </div>
  )
}
