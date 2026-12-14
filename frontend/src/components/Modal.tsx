import { useEffect, type ReactNode } from 'react'
import { animate } from 'motion/mini'
import { Icon } from '../icons'
import { useModalFocusTrap } from './useModalFocusTrap'

interface ModalProps {
  title: string
  subtitle?: string
  children: ReactNode
  footer?: ReactNode
  onClose: () => void
  width?: number
  dismissible?: boolean
  closeDisabled?: boolean
  className?: string
}

export function Modal({ title, subtitle, children, footer, onClose, width = 560, dismissible = true, closeDisabled = false, className }: ModalProps) {
  const { ref, onKeyDown } = useModalFocusTrap<HTMLDivElement>(onClose, true, dismissible)

  useEffect(() => {
    if (!ref.current || window.matchMedia('(prefers-reduced-motion: reduce)').matches) return
    animate(ref.current, {
      opacity: [0.7, 1],
      transform: ['translateY(6px) scale(0.99)', 'translateY(0px) scale(1)'],
    }, { duration: 0.17, ease: [0.2, 0.75, 0.25, 1] })
  }, [ref])

  return (
    <div className="modal-overlay" role="presentation" onMouseDown={(event) => {
      if (dismissible && event.target === event.currentTarget) onClose()
    }}>
      <div
        ref={ref}
        className={className ? `modal ${className}` : 'modal'}
        role="dialog"
        aria-modal="true"
        aria-label={title}
        tabIndex={-1}
        onKeyDown={onKeyDown}
        style={{ width, maxWidth: '92vw' }}
      >
        <header className="wizard-header">
          <div>
            <h2>{title}</h2>
            {subtitle && <p>{subtitle}</p>}
          </div>
          <button className="btn btn-small btn-secondary" disabled={closeDisabled} onClick={onClose} aria-label="关闭">
            <Icon name="close" size={14} />
          </button>
        </header>
        <div className="wizard-body">{children}</div>
        {footer && <footer className="wizard-footer">{footer}</footer>}
      </div>
    </div>
  )
}
