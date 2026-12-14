import { useEffect, useRef, useState } from 'react'
import { JSONStream } from '@wailsio/runtime'
import { Modal } from './Modal'
import { useNotice } from './Toast'
import { BrowserListSearch } from './BrowserListSearch'

interface LoginRow {
  id: string
  name: string
  url: string
  duplicate?: boolean
  imported?: boolean
}

type Command = { action: 'add' | 'remove'; id: string } | { action: 'save' | 'check' } | { action: 'import'; ids: string[] }
type Reply =
  | { entries: LoginRow[] }
  | { waiting: string } | { choosing: true }
  | { cancelled: true }
  | { added: string } | { removed: string } | { addCancelled: string }
  | { done: true; imported?: number; exported?: number; skipped?: number }
  | { error: string; closed?: boolean; imported?: number; skipped?: number; completed?: Record<string, 'imported' | 'skipped'> }

interface Props {
  browserId: string
  browserName: string
  mode: 'import' | 'export'
  onClose: () => void
}

export function PasswordTransferDialog({ browserId, browserName, mode, onClose }: Props) {
  const notify = useNotice()
  const importing = mode === 'import'
  const verb = importing ? '导入' : '导出'
  const [rows, setRows] = useState<LoginRow[] | null>(null)
  const [selected, setSelected] = useState<Set<string>>(() => new Set())
  const [query, setQuery] = useState('')
  const [onlySelected, setOnlySelected] = useState(false)
  const [busy, setBusy] = useState(false)
  const [stage, setStage] = useState<'checking' | 'waiting' | 'choosing'>('checking')
  const [closed, setClosed] = useState(false)
  const [error, setError] = useState('')
  const stream = useRef<ReturnType<typeof JSONStream> | null>(null)
  const pending = useRef<Command | null>(null)

  useEffect(() => {
    const conn = JSONStream('browser-password-transfer')
    stream.current = conn
    let finished = false
    const fail = (message: string) => {
      if (finished) return
      finished = true
      setError(message)
      setClosed(true)
      setBusy(false)
    }
    conn.onopen = () => {
      try { conn.send({ browserId, mode }) } catch { fail('打开密码文件操作失败，请重试。') }
    }
    conn.onmessage = ({ data }: MessageEvent<Reply>) => {
      if (finished) return
      const last = pending.current
      pending.current = null
      setBusy(false)
      if ('waiting' in data) {
        setStage('waiting')
        setError(data.waiting)
      } else if ('choosing' in data) {
        setStage('choosing')
        setError('')
      } else if ('error' in data) {
        const completed = data.completed
        if (completed) {
          setRows(previous => previous?.map(row => {
            if (completed[row.id] === 'imported') return { ...row, imported: true }
            if (completed[row.id] === 'skipped') return { ...row, duplicate: true }
            return row
          }) ?? null)
          setSelected(previous => new Set([...previous].filter(id => !completed[id])))
        }
        const processed = data.imported || data.skipped ? `已导入 ${data.imported ?? 0} 条，跳过 ${data.skipped ?? 0} 条。` : ''
        if (data.closed) fail(processed + data.error)
        else setError(processed + data.error)
      } else if ('entries' in data) {
        const entries = data.entries ?? []
        setRows(entries)
        setSelected(new Set(importing ? entries.filter(row => !row.duplicate).map(row => row.id) : []))
      } else if ('cancelled' in data) {
        if (last?.action !== 'save') { finished = true; onClose() }
      } else if ('done' in data) {
        finished = true
        const skipped = data.skipped ? `，跳过 ${data.skipped} 条` : ''
        notify(`已${verb} ${data.imported ?? data.exported ?? 0} 条登录记录${skipped}`, 'success')
        onClose()
      } else if ('added' in data || 'removed' in data) {
        setSelected(previous => {
          const next = new Set(previous)
          if ('added' in data) next.add(data.added)
          else next.delete(data.removed)
          return next
        })
      }
    }
    conn.onclose = conn.onerror = () => fail('密码文件操作已关闭，请重新打开。')
    return () => {
      finished = true
      stream.current = null
      pending.current = null
      conn.onopen = conn.onmessage = conn.onclose = conn.onerror = null
      conn.close()
    }
  }, [browserId, importing, mode, notify, onClose, verb])

  const send = (command: Command) => {
    const conn = stream.current
    if (pending.current || closed || !conn || conn.readyState !== conn.OPEN) return
    pending.current = command
    if (command.action === 'check') setStage('checking')
    setError('')
    setBusy(true)
    try { conn.send(command) } catch {
      pending.current = null
      setBusy(false)
      setError('无法提交操作，请重新打开。')
      setClosed(true)
    }
  }
  const toggle = (id: string) => setSelected(previous => {
    const next = new Set(previous)
    if (next.has(id)) next.delete(id)
    else next.add(id)
    return next
  })
  const disabled = busy || closed
  const term = query.trim().toLowerCase()
  const visible = (rows ?? []).filter(row => (!onlySelected || selected.has(row.id)) &&
    (row.name.toLowerCase().includes(term) || row.url.toLowerCase().includes(term)))
  const selectable = visible.filter(row => !row.duplicate && !row.imported)
  const selectVisible = (checked: boolean) => setSelected(previous => {
    const next = new Set(previous)
    for (const row of selectable) {
      if (checked) next.add(row.id)
      else next.delete(row.id)
    }
    return next
  })

  return <Modal title={verb + '密码 CSV'} subtitle={(importing ? '目标浏览器' : '来源浏览器') + '「' + browserName + '」'}
    className="bcl-modal" onClose={onClose} dismissible={!busy} closeDisabled={busy} width={680} footer={<>
      <button className="btn btn-secondary" onClick={onClose} disabled={busy}>返回密码管理</button>
      {importing && stage === 'waiting' && !closed ? <button className="btn btn-primary" disabled={busy} onClick={() => send({ action: 'check' })}>重新检查</button>
      : <button className="btn btn-primary" disabled={disabled || !selected.size} onClick={() => send(importing ? { action: 'import', ids: [...selected] } : { action: 'save' })}>
        {importing ? '确认导入' : '保存明文 CSV…'}
      </button>}
    </>}>
    <p className="hint">{importing ? '导入期间，请勿关闭保留登录的站点。同一网站的已有账号会自动跳过。' : 'CSV 包含明文密码。请逐条确认要加入的记录，再选择保存位置。'}</p>
    {error && <p className="desktop-error selectable-text" role="alert">{error}</p>}
    {rows === null && !closed && stage !== 'waiting' && <p className="hint" role="status">{!importing ? '正在读取账号列表…' : stage === 'choosing' ? '请选择 CSV 文件…' : '正在检查目标浏览器…'}</p>}
    {rows && (rows.length ? <>
      <div className="bcl-toolbar">
        <BrowserListSearch label="搜索网站或账号" value={query} onChange={setQuery} />
        <button className="btn btn-small btn-secondary" aria-pressed={onlySelected} onClick={() => setOnlySelected(!onlySelected)}>只看已选</button>
      </div>
      <div className="bcl-toolbar">
        <span className="bcl-summary" role="status">已选 {selected.size} 条 · 列表 {visible.length} / {rows.length} 条</span>
        {importing && <div className="bcl-actions">
          <button className="btn btn-small btn-secondary" disabled={disabled || selectable.every(row => selected.has(row.id))} onClick={() => selectVisible(true)}>全选可见项</button>
          <button className="btn btn-small btn-secondary" disabled={disabled || !selectable.some(row => selected.has(row.id))} onClick={() => selectVisible(false)}>取消可见项</button>
        </div>}
      </div>
      <div className="bcl-list scroll-area" role="group" aria-label="登录记录">
        {visible.map(row => {
          const details = <span className="bcl-main"><strong className="bcl-title">{row.name || '（无账号）'}</strong><span className="bcl-meta mono">{row.url}</span></span>
          return <div className="bcl-row" key={row.id} data-selected={selected.has(row.id)}>
            {importing ? <>
              <label className="bcl-choice"><input type="checkbox" checked={selected.has(row.id)} disabled={disabled || row.duplicate || row.imported} onChange={() => toggle(row.id)} />{details}</label>
              {row.imported && <span className="bcl-status">已导入</span>}
              {row.duplicate && <span className="bcl-status">重复，跳过</span>}
            </> : <>
              {details}
              <button className="btn btn-small btn-secondary" aria-pressed={selected.has(row.id)} disabled={disabled} onClick={() => send({ action: selected.has(row.id) ? 'remove' : 'add', id: row.id })}>
                {selected.has(row.id) ? '移出导出列表' : '加入导出'}
              </button>
            </>}
          </div>
        })}
        {!visible.length && <div className="bcl-empty"><span>{onlySelected && !selected.size ? '还没有选中的账号。' : '没有匹配的账号。'}</span>
          <button className="btn btn-small btn-secondary" onClick={() => { setQuery(''); setOnlySelected(false) }}>显示全部账号</button></div>}
      </div>
    </> : <p className="bcl-empty">{importing ? 'CSV 中没有可导入的登录记录。' : '此浏览器还没有保存密码。'}</p>)}
  </Modal>
}
