import { useCallback, useEffect, useRef, type KeyboardEvent } from 'react'

const focusableSelector = [
  'a[href]',
  'button:not([disabled])',
  'textarea:not([disabled])',
  'input:not([disabled])',
  'select:not([disabled])',
  '[tabindex]:not([tabindex="-1"])',
].join(',')

export function useModalFocusTrap<T extends HTMLElement>(
  onClose: () => void,
  active = true,
  dismissible = true,
) {
  const ref = useRef<T | null>(null)

  useEffect(() => {
    if (!active) return
    const previous = document.activeElement instanceof HTMLElement ? document.activeElement : null
    const root = ref.current
    const frame = window.requestAnimationFrame(() => {
      if (!root) return
      const current = document.activeElement
      if (current instanceof HTMLElement && current !== root && root.contains(current)) {
        return
      }
      const preferred = root.querySelector<HTMLElement>(
        '[data-autofocus]:not([disabled]), input:not([disabled]), select:not([disabled]), textarea:not([disabled])',
      )
      ;(preferred ?? root).focus()
    })
    return () => {
      window.cancelAnimationFrame(frame)
      if (previous && document.contains(previous)) {
        previous.focus()
      }
    }
  }, [active])

  const onKeyDown = useCallback((event: KeyboardEvent<T>) => {
    if (event.key === 'Escape') {
      event.preventDefault()
      event.stopPropagation()
      if (dismissible) onClose()
      return
    }
    if (event.key !== 'Tab') return

    const root = ref.current
    if (!root) return
    const items = Array.from(root.querySelectorAll<HTMLElement>(focusableSelector)).filter(
      (element) => !element.hasAttribute('disabled') && element.getAttribute('aria-hidden') !== 'true',
    )
    if (items.length === 0) {
      event.preventDefault()
      root.focus()
      return
    }

    const first = items[0]
    const last = items[items.length - 1]
    const activeElement = document.activeElement
    if (event.shiftKey) {
      if (activeElement === first || !root.contains(activeElement)) {
        event.preventDefault()
        last.focus()
      }
    } else if (activeElement === last || !root.contains(activeElement)) {
      event.preventDefault()
      first.focus()
    }
  }, [dismissible, onClose])

  return { ref, onKeyDown }
}
