import { useEffect, useRef } from 'react'

export function useSearchShortcut() {
  const input = useRef<HTMLInputElement>(null)
  useEffect(() => {
    function focusSearch(event: KeyboardEvent) {
      if (event.defaultPrevented || event.isComposing || !event.ctrlKey || event.altKey || event.shiftKey || event.key.toLowerCase() !== 'f') return
      if (!input.current || document.querySelector('[role="dialog"][aria-modal="true"], [aria-haspopup="menu"][aria-expanded="true"]')) return
      event.preventDefault()
      input.current.focus()
      input.current.select()
    }
    window.addEventListener('keydown', focusSearch)
    return () => window.removeEventListener('keydown', focusSearch)
  }, [])
  return input
}
