import { useEffect, useState, type ReactNode } from 'react'
import { Window } from '@wailsio/runtime'
import { BrandMark } from '../icons'

export function TitleBar({ children, actions }: { children?: ReactNode; actions?: ReactNode }) {
  const [maximised, setMaximised] = useState(false)

  useEffect(() => {
    let timer: number | undefined
    const refresh = () => { void Window.IsMaximised().then(setMaximised).catch(() => {}) }
    const resize = () => { window.clearTimeout(timer); timer = window.setTimeout(refresh, 80) }
    refresh()
    window.addEventListener('resize', resize)
    return () => { window.clearTimeout(timer); window.removeEventListener('resize', resize) }
  }, [])

  const toggleMaximise = async () => {
    try {
      const isMax = await Window.IsMaximised()
      if (isMax) {
        await Window.UnMaximise()
      } else {
        await Window.Maximise()
      }
      setMaximised(!isMax)
    } catch {
      /* ignore */
    }
  }

  return (
    <div className="titlebar">
      <div className="titlebar-brand">
        {children ?? <>
          <BrandMark size={22} />
          <span className="titlebar-name">山水·子房</span>
          <span className="titlebar-sub">· 安全链路</span>
        </>}
      </div>
      {actions}
      <div className="titlebar-controls">
        <button className="titlebar-btn" aria-label="最小化" onClick={() => Window.Minimise()}>
          <svg width="12" height="12" viewBox="0 0 12 12" aria-hidden="true">
            <path d="M2 6h8" stroke="currentColor" strokeWidth="1" />
          </svg>
        </button>
        <button className="titlebar-btn" aria-label={maximised ? '还原' : '最大化'} onClick={toggleMaximise}>
          {maximised ? (
            <svg width="12" height="12" viewBox="0 0 12 12" aria-hidden="true">
              <path d="M3.5 3.5h6v6h-6z" fill="none" stroke="currentColor" strokeWidth="1" />
              <path d="M1.5 1.5h6v6" fill="none" stroke="currentColor" strokeWidth="1" />
            </svg>
          ) : (
            <svg width="12" height="12" viewBox="0 0 12 12" aria-hidden="true">
              <rect x="2.5" y="2.5" width="7" height="7" fill="none" stroke="currentColor" strokeWidth="1" />
            </svg>
          )}
        </button>
        <button className="titlebar-btn titlebar-close" aria-label="关闭" onClick={() => Window.Close()}>
          <svg width="12" height="12" viewBox="0 0 12 12" aria-hidden="true">
            <path d="m2 2 8 8M10 2l-8 8" stroke="currentColor" strokeWidth="1.1" />
          </svg>
        </button>
      </div>
    </div>
  )
}
