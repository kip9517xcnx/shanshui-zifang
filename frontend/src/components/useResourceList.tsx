import { useEffect, useRef, useState, type KeyboardEvent } from 'react'
import { useSearchShortcut } from '../hooks/useSearchShortcut'
import { Icon } from '../icons'

// Only rows the user can see are eligible targets for the detail pane and
// toolbar. Keep the explicit selection across a temporary filter or refresh.
export function useResourceList<T extends { id: string }>(
  items: T[],
  label: string,
  searchText: (item: T) => string,
  initialSelectedId: string | null = null,
) {
  const [selectedId, setSelectedId] = useState<string | null>(initialSelectedId)
  const [savedId, setSavedId] = useState<string | null>(null)
  const [query, setQuery] = useState('')
  const input = useSearchShortcut()
  const table = useRef<HTMLTableElement>(null)
  const terms = query.trim().toLowerCase().split(/\s+/).filter(Boolean)
  const visible = terms.length ? items.filter(item => {
    const text = searchText(item).toLowerCase()
    return terms.every(term => text.includes(term))
  }) : items
  const selected = savedId
    ? visible.find(item => item.id === savedId) ?? null
    : visible.find(item => item.id === selectedId) ?? visible[0] ?? null

  // The save acknowledgement and refreshed list may arrive in either order.
  // Keep actions idle until the saved item is present, unless the user moves on.
  useEffect(() => {
    if (!savedId || !items.some(item => item.id === savedId)) return
    if (!selected) setQuery('')
    setSavedId(null)
  }, [savedId, items, selected])

  function selectSaved(id: string | void) {
    if (!id) return
    setSelectedId(id)
    setSavedId(id)
  }

  useEffect(() => {
    const row = table.current?.querySelector<HTMLElement>('tr[data-selected="true"]')
    if (!row) return
    row.style.scrollMarginTop = `${table.current?.tHead?.offsetHeight ?? 0}px`
    row.scrollIntoView({ block: 'nearest' })
  }, [selected?.id, visible.length, query])

  function select(index: number) {
    const target = visible[index]
    if (!target) return
    setSavedId(null)
    setSelectedId(target.id)
    table.current?.tBodies[0].rows[index]?.querySelector('button')?.focus({ preventScroll: true })
  }

  function clear() {
    setSavedId(null)
    setQuery('')
    input.current?.focus()
  }

  function navigate(event: KeyboardEvent, index?: number) {
    if (event.ctrlKey || event.metaKey || event.altKey || event.nativeEvent.isComposing) return
    if (event.key === 'Escape' && query) {
      event.preventDefault()
      clear()
      return
    }
    if (!visible.length) return
    let next: number
    if (event.key === 'ArrowDown') next = index === undefined ? 0 : index + 1
    else if (event.key === 'ArrowUp') next = index === undefined ? visible.length - 1 : index - 1
    else if (index === undefined && event.key === 'Enter') next = selected ? visible.indexOf(selected) : 0
    else if (index !== undefined && event.key === 'Home') next = 0
    else if (index !== undefined && event.key === 'End') next = visible.length - 1
    else return
    event.preventDefault()
    select(next)
  }

  const search = (
    <label className="desktop-search" style={{ marginInlineStart: 'auto' }} title={`筛选${label} (Ctrl+F)`}>
      <Icon name="search" size={14} />
      <input ref={input} type="search" value={query} aria-label={`筛选${label}`} placeholder={`筛选${label}`}
        onChange={event => { setSavedId(null); setQuery(event.target.value) }} onKeyDown={event => navigate(event)} />
    </label>
  )
  const noMatches = (
    <div className="desktop-empty">
      <strong>没有匹配的{label}</strong>
      <button className="btn btn-secondary btn-small" onClick={clear}>清空搜索</button>
    </div>
  )
  const rowProps = (index: number) => ({
    'data-selected': selected === visible[index],
    onClick: () => select(index),
    onKeyDown: (event: KeyboardEvent<HTMLTableRowElement>) => navigate(event, index),
  })
  return { visible, selected, search, noMatches, table, rowProps, selectSaved }
}
