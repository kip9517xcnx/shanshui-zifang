import { createContext, useCallback, useContext, useEffect, useRef, useState } from 'react'
import { Icon } from '../icons'

export type ToastTone = 'success' | 'error' | 'info'
export interface ToastOptions {
  title?: string | [string, string]
  dismiss?: 'auto' | 'click'
  action?: () => void
  actionLabel?: string
  key?: string
}
export type Notify = (message: string, tone?: ToastTone, options?: ToastOptions) => void
export const NoticeContext = createContext<Notify>(() => {})
export const useNotice = () => useContext(NoticeContext)
export interface ToastItem extends ToastOptions {
  id: number
  message: string
  tone: ToastTone
}
function Toast({ item, onClose }: { item: ToastItem; onClose: (id: number) => void }) {
  const [hover, setHover] = useState(false),
    [focus, setFocus] = useState(false)
  useEffect(() => {
    if (item.dismiss === 'click' || hover || focus) return
    const timer = setTimeout(() => onClose(item.id), 3600)
    return () => clearTimeout(timer)
  }, [item.id, item.dismiss, hover, focus, onClose])
  const body = (
    <>
      <Icon
        name={item.tone === 'error' ? 'warning' : item.tone === 'success' ? 'check' : 'shield'}
        size={15}
        className="toast-icon"
      />
      <span className={Array.isArray(item.title) ? 'toast-copy toast-copy-stacked' : 'toast-copy'}>
        {Array.isArray(item.title) ? (
          <strong title={item.title.join(' · ')}>
            <span>{item.title[0]}</span>{' · '}<span>{item.title[1]}</span>
          </strong>
        ) : item.title && <strong>{item.title}</strong>}
        <span>{item.message}</span>
      </span>
    </>
  )
  const click = () => {
    onClose(item.id)
    item.action?.()
  }
  return (
    <div
      className={'toast toast-' + item.tone}
      data-dismiss={item.dismiss}
      role={item.tone === 'error' ? 'alert' : 'status'}
      onMouseEnter={() => setHover(true)}
      onMouseLeave={() => setHover(false)}
      onFocus={() => setFocus(true)}
      onBlur={(e) => {
        if (!e.currentTarget.contains(e.relatedTarget)) setFocus(false)
      }}
    >
      {item.dismiss === 'click' || item.action ? (
        <button
          className="toast-content"
          type="button"
          onClick={click}
          title={item.actionLabel || (item.action ? '查看记录' : '点击关闭')}
        >
          {body}
        </button>
      ) : (
        <div className="toast-content">{body}</div>
      )}
      <button type="button" className="toast-close" aria-label="关闭提示" onClick={() => onClose(item.id)}>
        <Icon name="close" size={12} />
      </button>
    </div>
  )
}
export function ToastStack({ items, onClose }: { items: ToastItem[]; onClose: (id: number) => void }) {
  return items.length ? (
    <div className="toast-stack" aria-label="应用通知">
      {items.map((item) => (
        <Toast key={item.id} item={item} onClose={onClose} />
      ))}
    </div>
  ) : null
}

export function useToasts() {
  const [toasts, setToasts] = useState<ToastItem[]>([])
  const toastSeq = useRef(0)
  const showToast = useCallback<Notify>((message, tone = 'info', options = {}) => {
    if (!message.trim()) return
    const item: ToastItem = { id: ++toastSeq.current, message, tone, ...options, dismiss: options.dismiss ?? (tone === 'error' ? 'click' : 'auto') }
    setToasts(previous => [...previous.filter(n => item.key ? n.key !== item.key : !!n.key || n.message !== message || n.tone !== tone || n.title !== item.title), item])
  }, [])
  const closeToast = useCallback((id: number) => {
    setToasts((previous) => previous.filter((item) => item.id !== id))
  }, [])
  return { toasts, showToast, closeToast }
}
