import { useEffect, useRef, useState } from 'react'
import { JSONStream } from '@wailsio/runtime'
import { Modal } from './Modal'
import { useNotice } from './Toast'
import { BrowserListSearch } from './BrowserListSearch'

export interface BookmarkTransfer {
  browserId: string
  browserName: string
  action: 'import' | 'export'
}

interface BookmarkItem {
  key: string
  name: string
  url: string
  duplicate?: boolean
  reason?: string
  canUpdate?: boolean
}

type TransferReply =
  | { items: BookmarkItem[]; filename?: string }
  | { retained: true }
  | { fileError: string }
  | { cancelled: true }
  | { done: true; count: number; skipped?: number; updated?: number }
  | { error: string }

export function BookmarkTransferDialog({ browserId, browserName, action, onClose }: BookmarkTransfer & { onClose: () => void }) {
  const notify = useNotice()
  const socket = useRef<ReturnType<typeof JSONStream> | null>(null)
  const [items, setItems] = useState<BookmarkItem[]>([])
  const [filename, setFilename] = useState('')
  const [selected, setSelected] = useState<Set<string>>(() => new Set())
  const [updates, setUpdates] = useState<Set<string>>(() => new Set())
  const [query, setQuery] = useState('')
  const [onlySelected, setOnlySelected] = useState(false)
  const [phase, setPhase] = useState<'loading' | 'ready' | 'choosing' | 'saving' | 'error'>('loading')
  const [error, setError] = useState('')
  const importing = action === 'import'
  const verb = importing ? '导入' : '导出'

  useEffect(() => {
    const conn = JSONStream('browser-bookmarks')
    socket.current = conn
    let finished = false
    const fail = (message: string) => {
      if (finished) return
      finished = true
      setError(message)
      setPhase('error')
    }
    conn.onopen = () => {
      try {
        conn.send({ browserId, action })
      } catch {
        fail('无法读取站点，请重新打开。')
      }
    }
    conn.onmessage = ({ data }: MessageEvent<TransferReply>) => {
      if (finished) return
      if ('error' in data) {
        fail(data.error)
      } else if ('items' in data) {
        socket.current = conn
        setFilename(data.filename ?? '')
        setItems(data.items)
        setSelected(new Set(data.items.filter(item => !item.duplicate && !item.reason).map(item => item.key)))
        setUpdates(new Set())
        setQuery('')
        setOnlySelected(false)
        setPhase('ready')
      } else if ('fileError' in data || 'retained' in data || ('cancelled' in data && !importing)) {
        socket.current = conn
        if ('fileError' in data) setError(data.fileError)
        setPhase('ready')
      } else {
        finished = true
        if ('done' in data) {
          const skipped = data.skipped ? `，跳过 ${data.skipped} 个` : ''
          const updated = data.updated ? `，更新 ${data.updated} 个名称` : ''
          notify(`已${verb} ${data.count} 个站点${updated}${skipped}`, 'success')
        }
        onClose()
      }
    }
    conn.onerror = conn.onclose = () => fail('站点传输连接已关闭，请重新打开。')
    return () => {
      finished = true
      socket.current = null
      conn.onopen = conn.onmessage = conn.onclose = conn.onerror = null
      conn.close()
    }
  }, [action, browserId, importing, notify, onClose, verb])

  const toggle = (previous: Set<string>, key: string) => {
    const next = new Set(previous)
    if (next.has(key)) next.delete(key)
    else next.add(key)
    return next
  }
  const submit = (reselect: boolean) => {
    const conn = socket.current
    if (!conn || phase !== 'ready' || (!reselect && !selected.size && !updates.size)) return
    socket.current = null // Only one submitted selection can be in flight.
    setError('')
    setPhase(reselect ? 'choosing' : 'saving')
    try {
      conn.send(reselect ? { reselect: true } : { keys: [...selected], updateKeys: [...updates] })
    } catch {
      setError('无法提交所选站点，请重新打开。')
      setPhase('error')
    }
  }
  const busy = phase === 'saving' || phase === 'choosing'
  const term = query.trim().toLowerCase()
  const visible = items.filter(item => (!onlySelected || selected.has(item.key) || updates.has(item.key)) &&
    (item.name.toLowerCase().includes(term) || item.url.toLowerCase().includes(term)))
  const selectable = visible.filter(item => !item.duplicate && !item.reason)
  const selectVisible = (checked: boolean) => {
    setSelected(previous => {
      const next = new Set(previous)
      for (const item of selectable) {
        if (checked) next.add(item.key)
        else next.delete(item.key)
      }
      return next
    })
    if (!checked && updates.size) setUpdates(previous => {
      const next = new Set(previous)
      for (const item of visible) next.delete(item.key)
      return next
    })
  }

  return <Modal title={verb + '站点'} subtitle={(importing ? '目标浏览器' : '来源浏览器') + '「' + browserName + '」 · HTML 书签'}
    className="bcl-modal" width={680} onClose={onClose} closeDisabled={busy} dismissible={!busy}
    footer={<>
      <button className="btn btn-secondary" disabled={busy} onClick={onClose}>{phase === 'error' ? '关闭' : '取消'}</button>
      {phase !== 'error' && <button className="btn btn-primary" disabled={phase !== 'ready' || (!selected.size && !updates.size)} onClick={() => submit(false)}>
        {phase === 'saving' ? (importing ? '正在导入…' : '正在导出…') : (importing ? (!selected.size && updates.size ? '更新所选名称' : '导入所选站点') : '导出所选站点…')}
      </button>}
    </>}>
    {phase === 'loading' && <p role="status" className="hint">{importing ? '请选择要导入的 HTML 书签文件…' : '正在读取站点…'}</p>}
    {importing && (phase === 'ready' || busy) && <div className="bcl-toolbar">
      <span className="bcl-summary bcl-filename" title={filename}>{filename || '请选择 HTML 书签文件'}</span>
      <button className="btn btn-small btn-secondary" disabled={busy} onClick={() => submit(true)}>{phase === 'choosing' ? '正在选择…' : '重新选择…'}</button>
    </div>}
    {error && <p className="desktop-error selectable-text" role="alert">{error}{phase === 'ready' && filename && '。已保留原文件和选择。'}</p>}
    {(phase === 'ready' || busy) && (items.length ? <>
      <div className="bcl-toolbar">
        <BrowserListSearch label="搜索站点名称或网址" value={query} onChange={setQuery} />
        <button className="btn btn-small btn-secondary" aria-pressed={onlySelected} onClick={() => setOnlySelected(!onlySelected)}>只看已选</button>
      </div>
      <div className="bcl-toolbar">
        <span className="bcl-summary" role="status">已选 {selected.size} 个{importing ? '新站点' : '站点'}{updates.size > 0 && `，更新 ${updates.size} 个名称`} · 列表 {visible.length} / {items.length} 个</span>
        <div className="bcl-actions">
          <button className="btn btn-small btn-secondary" disabled={busy || selectable.every(item => selected.has(item.key))} onClick={() => selectVisible(true)}>全选可见项</button>
          <button className="btn btn-small btn-secondary" disabled={busy || !visible.some(item => selected.has(item.key) || updates.has(item.key))} onClick={() => selectVisible(false)}>取消可见项</button>
        </div>
      </div>
      <div className="bcl-list scroll-area" role="group" aria-label="站点选择">
        {visible.map(item => <div key={item.key} className="bcl-row" data-selected={selected.has(item.key) || updates.has(item.key)}>
          <label className="bcl-choice">
            <input type="checkbox" checked={selected.has(item.key)} disabled={!!item.reason || item.duplicate || busy} onChange={() => setSelected(previous => toggle(previous, item.key))} />
            <span className="bcl-main"><strong className="bcl-title">{item.name || item.url}</strong><span className="bcl-meta mono">{item.url}</span></span>
          </label>
          {item.reason ? <span className="bcl-status">{item.reason}</span> : item.duplicate && (importing && item.canUpdate ? (
            <button className="btn btn-small btn-secondary" disabled={busy} aria-pressed={updates.has(item.key)} title="仅更新名称，保留已有权限和登录设置"
              onClick={() => setUpdates(previous => toggle(previous, item.key))}>{updates.has(item.key) ? '撤销更新' : '更新已有名称'}</button>
          ) : <span className="bcl-status">重复，跳过</span>)}
        </div>)}
        {!visible.length && <div className="bcl-empty"><span>{onlySelected && !selected.size && !updates.size ? '还没有选中的站点。' : '没有匹配的站点。'}</span>
          <button className="btn btn-small btn-secondary" onClick={() => { setQuery(''); setOnlySelected(false) }}>显示全部站点</button></div>}
      </div>
    </> : (!importing || filename) && <p className="bcl-empty">{importing ? '文件中没有可导入的站点。' : '此浏览器还没有保存站点。'}</p>)}
  </Modal>
}
