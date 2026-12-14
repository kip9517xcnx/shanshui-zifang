import { useEffect, useLayoutEffect, useRef, useState, type ReactNode } from 'react'
import { Modal } from '../components/Modal'
import { Icon } from '../icons'
import './payment-flow.css'

export function PaymentWindow({
  title,
  locked,
  onClose,
  children,
}: {
  title: string
  locked: boolean
  onClose: () => void
  children: ReactNode
}) {
  return (
    <Modal
      title={title}
      className="wallet-payment-window"
      width={510}
      closeDisabled={locked}
      dismissible={!locked}
      onClose={onClose}
    >
      {children}
    </Modal>
  )
}

export const transferSteps = ['填写信息', '核对费用', '提交转账']
export const transferRentalSteps = ['填写信息', '租用能量', '提交转账']
export const rentalSteps = ['核对租金', '支付租金', '等待到账']

export function PaymentPanel({
  steps,
  current,
  page,
  children,
  footer,
}: {
  steps: string[]
  current: number
  page: string
  children: ReactNode
  footer: ReactNode
}) {
  const content = useRef<HTMLDivElement>(null)
  // Replacing or disabling the focused action can leave keyboard focus on the page behind the dialog.
  useLayoutEffect(() => {
    if (document.activeElement === document.body || document.activeElement?.matches(':disabled')) {
      content.current?.closest<HTMLElement>('[role="dialog"]')?.focus({ preventScroll: true })
    }
  })
  return (
    <>
      <ol className="payment-steps" aria-label="当前进度">
        {steps.map((label, i) => (
          <li key={label} aria-current={i === current ? 'step' : undefined} data-done={i < current}>
            <span className="payment-step-mark" aria-hidden="true">
              {i < current ? <Icon name="check" size={11} /> : i + 1}
            </span>
            {label}
          </li>
        ))}
      </ol>
      <div key={page} ref={content} className="payment-scroll scroll-area">
        {children}
      </div>
      <footer className="wizard-footer payment-footer">{footer}</footer>
    </>
  )
}

export function PaymentSummary({
  mark,
  label,
  value,
  aside,
}: {
  mark: ReactNode
  label: string
  value: string
  aside?: ReactNode
}) {
  return (
    <div className="payment-summary">
      {mark}
      <div className="payment-summary-main">
        <small>{label}</small>
        <strong className="selectable-text">{value}</strong>
      </div>
      {aside && <div className="payment-summary-aside">{aside}</div>}
    </div>
  )
}

export function PaymentStatus({
  text,
  detail,
  pending = false,
  warning = false,
}: {
  text: string
  detail?: string
  pending?: boolean
  warning?: boolean
}) {
  return (
    <div className="payment-status" role="status" data-warning={warning}>
      {pending ? (
        <span className="loading-spinner" aria-hidden="true" />
      ) : (
        <Icon name={warning ? 'warning' : 'check'} size={15} />
      )}
      <div>
        <strong>{text}</strong>
        {detail && <small>{detail}</small>}
      </div>
    </div>
  )
}

export function BusyLabel({ children }: { children: ReactNode }) {
  return (
    <>
      <span className="loading-spinner payment-button-spinner" aria-hidden="true" />
      {children}
    </>
  )
}

export function QuotedFee({ fee, disabled, refresh }: { fee: string; disabled: boolean; refresh: () => void }) {
  return (
    <span className="payment-fee">
      <strong>{fee}</strong>
      <button type="button" disabled={disabled} onClick={refresh} aria-label="重新估算网络费" title="重新估算网络费">
        <Icon name="refresh" size={13} />
      </button>
    </span>
  )
}

// Quotes change only when replaced or expired. The form needs one wake-up per quote.
export function useQuoteExpired(expires?: number) {
  const [elapsed, setElapsed] = useState<number>()
  useEffect(() => {
    if (!expires) return
    const timer = window.setTimeout(() => setElapsed(expires), Math.max(0, expires - Date.now()))
    return () => window.clearTimeout(timer)
  }, [expires])
  return !!expires && (elapsed === expires || Date.now() >= expires)
}
