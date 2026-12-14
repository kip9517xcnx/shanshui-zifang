import { useCallback, useEffect, useLayoutEffect, useRef, useState } from 'react'
import { Clipboard } from '@wailsio/runtime'
import { FitAddon } from '@xterm/addon-fit'
import { Terminal } from '@xterm/xterm'
import { TitleBar } from '../components/TitleBar'
import { ToastStack, useToasts } from '../components/Toast'
import { Icon } from '../icons'
import { useWindowTheme } from '../lib/theme'
import { terminalSession, type Identity, type SessionStatus } from './session'
import '@xterm/xterm/css/xterm.css'
import './terminal.css'

type MenuPosition = { x: number; y: number }

export function TerminalWindow() {
  const container = useRef<HTMLDivElement>(null), terminal = useRef<Terminal>()
  const link = useRef<ReturnType<typeof terminalSession>>()
  const menuElement = useRef<HTMLDivElement>(null)
  const [identity, setIdentity] = useState<Identity>({ name: 'SSH 终端', address: '' })
  const [status, setStatus] = useState<SessionStatus>({ phase: 'connecting', text: '正在连接 SSH…' })
  const [menu, setMenu] = useState<MenuPosition | null>(null)
  const [selected, setSelected] = useState(false)
  const { toasts, showToast, closeToast } = useToasts()
  useWindowTheme()

  const copy = useCallback(() => {
    const term = terminal.current
    const text = term?.getSelection()
    setMenu(null)
    term?.focus()
    if (text) void Clipboard.SetText(text).catch(() => showToast('无法写入剪贴板', 'error', { dismiss: 'auto' }))
  }, [showToast])
  const paste = useCallback(async () => {
    const channel = link.current?.active()
    setMenu(null)
    terminal.current?.focus()
    if (!channel) return
    try {
      const text = await Clipboard.Text()
      if (link.current?.active() === channel) terminal.current?.paste(text)
    } catch { showToast('无法读取剪贴板', 'error', { dismiss: 'auto' }) }
  }, [showToast])

  useEffect(() => {
    const element = container.current!
    const term = new Terminal({
      fontFamily: 'Cascadia Mono, Consolas, Microsoft YaHei UI, monospace', fontSize: 14, lineHeight: 1.15,
      cursorBlink: true, disableStdin: true,
      theme: { background: '#000000', foreground: '#e5e5e5', cursor: '#cecece', selectionBackground: '#383838' },
    })
    terminal.current = term
    const fit = new FitAddon()
    term.loadAddon(fit)
    term.open(element)
    const session = terminalSession(term, setStatus, setIdentity)
    link.current = session
    let pending = 0
    const fitWindow = () => {
      pending = 0
      if (document.hidden || element.clientWidth <= 0 || element.clientHeight <= 0) return
      const size = fit.proposeDimensions()
      if (!size || !Number.isFinite(size.cols) || !Number.isFinite(size.rows) || size.cols <= 2 || size.rows <= 1) return
      if (size.cols !== term.cols || size.rows !== term.rows) term.resize(size.cols, size.rows)
      session.resize(size.cols, size.rows)
    }
    const scheduleFit = () => { if (!pending) pending = requestAnimationFrame(fitWindow) }
    const observer = new ResizeObserver(scheduleFit)
    observer.observe(element)
    document.addEventListener('visibilitychange', scheduleFit)
    window.addEventListener('resize', scheduleFit)
    document.fonts.addEventListener('loadingdone', scheduleFit)
    fitWindow()
    session.connect()
    term.onSelectionChange(() => setSelected(term.hasSelection()))
    term.attachCustomKeyEventHandler(event => {
      if (event.key === 'ContextMenu' || (event.shiftKey && event.key === 'F10')) {
        if (event.type === 'keydown') {
          const { left, top } = element.getBoundingClientRect()
          setMenu({ x: left + 16, y: top + 20 })
        }
        event.preventDefault(); return false
      }
      if (!event.ctrlKey || !event.shiftKey || event.altKey || !['KeyC', 'KeyV'].includes(event.code)) return true
      event.preventDefault()
      if (event.type === 'keydown') { if (event.code === 'KeyC') copy(); else void paste() }
      return false
    })
    term.focus()
    return () => {
      observer.disconnect(); cancelAnimationFrame(pending)
      document.removeEventListener('visibilitychange', scheduleFit)
      document.fonts.removeEventListener('loadingdone', scheduleFit)
      window.removeEventListener('resize', scheduleFit)
      session.close(); link.current = undefined; terminal.current = undefined; term.dispose()
    }
  }, [copy, paste])

  useLayoutEffect(() => {
    const panel = menuElement.current
    if (!menu || !panel) return
    panel.style.left = `${Math.max(0, Math.min(menu.x, innerWidth - panel.offsetWidth - 3))}px`
    panel.style.top = `${Math.max(0, Math.min(menu.y, innerHeight - panel.offsetHeight - 3))}px`
    const item = panel.querySelector<HTMLButtonElement>('button:not(:disabled)')
    const focusTarget = item ?? panel
    focusTarget.focus({ preventScroll: true })
    const outside = (e: PointerEvent) => { if (!panel.contains(e.target as Node)) setMenu(null) }
    const dismiss = () => setMenu(null)
    document.addEventListener('pointerdown', outside); window.addEventListener('blur', dismiss)
    return () => { document.removeEventListener('pointerdown', outside); window.removeEventListener('blur', dismiss) }
  }, [menu])

  return <main className="ssh-terminal">
    <TitleBar actions={<div className="terminal-connection">
      <span className="desktop-state" role="status" aria-label={status.text} title={status.text} data-state={{ ready: 'connected', connecting: 'connecting', ended: 'stopped', offline: 'failed' }[status.phase]}>
        {status.phase === 'offline' ? '已断开' : status.text}
      </span>
      {(status.phase === 'offline' || status.phase === 'ended') && <button type="button" className="btn btn-small" onClick={() => link.current?.connect()}>{status.phase === 'ended' ? '新会话' : '重新连接'}</button>}
    </div>}>
      <Icon name="terminal" size={17} /><span className="titlebar-name" title={identity.name}>{identity.name}</span>
      <span className="titlebar-sub" title={identity.address}>{identity.address}</span>
    </TitleBar>
    <div className="ssh-terminal-screen" ref={container} onContextMenuCapture={event => {
      event.preventDefault()
      if (terminal.current?.modes.mouseTrackingMode !== 'none' && !event.shiftKey) return
      event.stopPropagation(); setMenu({ x: event.clientX, y: event.clientY })
    }} />
    {menu && <div ref={menuElement} role="menu" tabIndex={-1} aria-label="终端操作" className="terminal-menu" onKeyDown={e => {
      if (e.key === 'Escape') { e.preventDefault(); setMenu(null); terminal.current?.focus() }
      if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
        e.preventDefault()
        const items = Array.from(e.currentTarget.querySelectorAll<HTMLButtonElement>('button:not(:disabled)'))
        if (items.length) items[(items.indexOf(document.activeElement as HTMLButtonElement) + (e.key === 'ArrowDown' ? 1 : -1) + items.length) % items.length].focus()
      }
    }} onBlur={e => { if (!e.currentTarget.contains(e.relatedTarget)) setMenu(null) }}>
      <button type="button" role="menuitem" disabled={!selected} onClick={copy}>复制<kbd>Ctrl+Shift+C</kbd></button>
      <button type="button" role="menuitem" disabled={status.phase !== 'ready'} onClick={() => void paste()}>粘贴<kbd>Ctrl+Shift+V</kbd></button>
    </div>}
    <ToastStack items={toasts} onClose={closeToast} />
  </main>
}
