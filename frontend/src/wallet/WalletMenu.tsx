import { Fragment, useId, useLayoutEffect, useRef, useState, type KeyboardEvent, type ReactNode } from 'react'
import { Icon } from '../icons'
import './wallet-menu.css'

export interface MenuChoice {
  id: string
  label: string
  mark?: ReactNode
  detail?: string
  renderRow?: (choice: ReactNode) => ReactNode
}
export interface MenuGroup {
  label?: string
  items: MenuChoice[]
}
interface MenuProps {
  label: string
  caption?: string
  value: string
  mark?: ReactNode
  current?: string
  groups: MenuGroup[]
  commands?: MenuChoice[]
  disabled?: boolean
  onChoose: (id: string) => void
}

// The top layer keeps menus attached to their control without clipping them at
// the edge of the scrolling asset pane or the body of a modal dialog.
export function WalletMenu({
  label,
  caption,
  value,
  mark,
  current,
  groups,
  commands = [],
  disabled,
  onChoose,
}: MenuProps) {
  const [expanded, setExpanded] = useState(false)
  const trigger = useRef<HTMLButtonElement>(null),
    panel = useRef<HTMLDivElement>(null)
  const menuId = useId(),
    startLast = useRef(false),
    typed = useRef({ text: '', at: 0 })
  const isOpen = expanded && !disabled
  function close(restore = false) {
    setExpanded(false)
    if (restore) trigger.current?.focus({ preventScroll: true })
  }
  useLayoutEffect(() => {
    if (!isOpen) {
      if (disabled) setExpanded(false)
      return
    }
    const anchor = trigger.current!,
      menu = panel.current!
    menu.popover = 'manual'
    menu.showPopover()
    function place() {
      const r = anchor.getBoundingClientRect(),
        edge = 8,
        gap = 5
      const below = innerHeight - r.bottom - gap - edge,
        above = r.top - gap - edge
      menu.style.width = Math.min(innerWidth - edge * 2, Math.max(276, r.width)) + 'px'
      menu.style.maxHeight = '410px'
      const upward = below < menu.offsetHeight && above > below
      menu.style.maxHeight = Math.max(0, Math.min(410, upward ? above : below)) + 'px'
      menu.style.left = Math.max(edge, Math.min(r.left, innerWidth - menu.offsetWidth - edge)) + 'px'
      menu.style.top = (upward ? r.top - gap - menu.offsetHeight : r.bottom + gap) + 'px'
    }
    function outside(e: Event) {
      if (e.target instanceof Node && !anchor.contains(e.target) && !menu.contains(e.target)) setExpanded(false)
    }
    function followScroll(e: Event) {
      if (e.target instanceof Element && e.target.contains(anchor)) {
        const r = anchor.getBoundingClientRect(),
          parent = e.target.getBoundingClientRect()
        if (r.bottom <= parent.top || r.top >= parent.bottom) {
          setExpanded(false)
          return
        }
      }
      if (e.target instanceof Node && !menu.contains(e.target)) place()
    }
    place()
    const choices = menu.querySelectorAll<HTMLButtonElement>('button[data-search]')
    const first =
      menu.querySelector<HTMLButtonElement>('[aria-checked="true"]') ??
      choices[startLast.current ? choices.length - 1 : 0]
    first?.focus({ preventScroll: true })
    first?.scrollIntoView({ block: 'nearest' })
    typed.current = { text: '', at: 0 }
    document.addEventListener('pointerdown', outside, true)
    document.addEventListener('focusin', outside, true)
    document.addEventListener('scroll', followScroll, true)
    window.addEventListener('resize', place)
    return () => {
      document.removeEventListener('pointerdown', outside, true)
      document.removeEventListener('focusin', outside, true)
      document.removeEventListener('scroll', followScroll, true)
      window.removeEventListener('resize', place)
      if (menu.matches(':popover-open')) menu.hidePopover()
    }
  }, [isOpen, disabled])
  function keyDown(e: KeyboardEvent<HTMLDivElement>) {
    if (e.key === 'Escape') {
      e.preventDefault()
      e.stopPropagation()
      close(true)
      return
    }
    if (e.key === 'Tab') {
      close(true)
      return
    }
    const buttons = Array.from(e.currentTarget.querySelectorAll<HTMLButtonElement>('button[data-search]')),
      count = buttons.length
    if (!count) return
    const i = buttons.indexOf(document.activeElement as HTMLButtonElement)
    let next: number
    switch (e.key) {
      case 'ArrowDown':
        next = (i + 1) % count
        break
      case 'ArrowUp':
        next = (i - 1 + count) % count
        break
      case 'Home':
        next = 0
        break
      case 'End':
        next = count - 1
        break
      default: {
        if (e.key.length !== 1 || e.key === ' ' || e.ctrlKey || e.altKey || e.metaKey || e.nativeEvent.isComposing)
          return
        const now = performance.now(),
          key = e.key.toLocaleLowerCase()
        const text = (now - typed.current.at < 600 ? typed.current.text : '') + key
        typed.current = { text, at: now }
        next = buttons.findIndex((b) =>
          b.dataset.search?.split(/[\s()·|/]+/u).some((name) => name.startsWith(text)),
        )
        if (next < 0) return
      }
    }
    e.preventDefault()
    buttons[next].focus({ preventScroll: true })
    buttons[next].scrollIntoView({ block: 'nearest' })
  }
  const row = (item: MenuChoice, command = current === undefined) => (
    <button
      key={item.id}
      type="button"
      tabIndex={-1}
      role={command ? 'menuitem' : 'menuitemradio'}
      aria-checked={command ? undefined : item.id === current}
      aria-label={item.label}
      aria-description={item.detail}
      title={item.detail ? item.label + ' · ' + item.detail : item.label}
      data-search={(item.label + '|' + (item.detail ?? '')).toLocaleLowerCase()}
      onClick={() => {
        close(true)
        if (command || item.id !== current) onChoose(item.id)
      }}
    >
      {item.mark && <span className="wallet-menu-mark">{item.mark}</span>}
      <span className="wallet-menu-name">{item.label}</span>
      {item.detail && <small>{item.detail}</small>}
      {!command && (
        <span className="wallet-menu-check">{item.id === current && <Icon name="check" size={15} />}</span>
      )}
    </button>
  )
  return (
    <div className={'wallet-picker' + (caption ? ' wallet-context-picker' : '')}>
      <button
        ref={trigger}
        className="wallet-picker-trigger"
        type="button"
        disabled={disabled}
        aria-label={label + '，' + value + (caption ? '，' + caption : '')}
        title={value}
        aria-haspopup="menu"
        aria-expanded={isOpen}
        aria-controls={isOpen ? menuId : undefined}
        onClick={() => {
          startLast.current = false
          setExpanded(!isOpen)
        }}
        onKeyDown={(e) => {
          if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
            e.preventDefault()
            startLast.current = e.key === 'ArrowUp'
            setExpanded(true)
          }
        }}
      >
        {mark}
        <span className="wallet-picker-text">
          {caption && <small>{caption}</small>}
          <strong>{value}</strong>
        </span>
        <Icon className="wallet-picker-chevron" name="chevronDown" size={15} />
      </button>
      {isOpen && (
        <div id={menuId} ref={panel} role="menu" aria-label={label} className="wallet-menu" onKeyDown={keyDown}>
          <div className="wallet-menu-scroll">
            {groups
              .filter((g) => g.items.length)
              .map((group, i) => (
                <div role="group" aria-label={group.label} className="wallet-menu-group" key={group.label ?? i}>
                  {group.label && (
                    <div className="wallet-menu-label" aria-hidden="true">
                      {group.label}
                    </div>
                  )}
                  {group.items.map((item) =>
                    item.renderRow ? <Fragment key={item.id}>{item.renderRow(row(item))}</Fragment> : row(item),
                  )}
                </div>
              ))}
          </div>
          {!!commands.length && (
            <div className="wallet-menu-commands" role="group" aria-label="操作">
              {commands.map((item) => row(item, true))}
            </div>
          )}
        </div>
      )}
    </div>
  )
}
