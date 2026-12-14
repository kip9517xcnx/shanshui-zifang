import { useCallback, useEffect, useLayoutEffect, useRef, useState, type MutableRefObject } from 'react'
import { JSONStream } from '@wailsio/runtime'
import type { BrowserPassword } from '../types'
import { Icon } from '../icons'
import { Modal } from './Modal'
import { PasswordTransferDialog } from './PasswordTransferDialog'
import { BrowserListSearch } from './BrowserListSearch'

interface PasswordModalProps {
  browserId: string
  browserName: string
  onClose: () => void
}

type CopyField = 'username' | 'password'
type TransferMode = 'import' | 'export'
type PasswordReply =
  | { entries: BrowserPassword[] }
  | { id: string; copied: CopyField }
  | { id?: string; copy?: CopyField; error: string }
  | { id: string; password: string }

type Reveal = { id: string; state: 'loading' } | { id: string; state: 'visible'; value: string } | { id: string; state: 'error'; message: string }
type CopyAction = { id: string; field: CopyField }
type CopyFeedback = CopyAction & ({ state: 'pending' | 'done' } | { state: 'error'; message: string })
type ListContext = { scrollTop: number; returnTo?: TransferMode }

export function PasswordModal({ browserId, browserName, onClose }: PasswordModalProps) {
  const [transfer, setTransfer] = useState<TransferMode | null>(null)
  const [query, setQuery] = useState('')
  const context = useRef<ListContext>({ scrollTop: 0 })
  const closeTransfer = useCallback(() => setTransfer(null), [])
  if (transfer) return <PasswordTransferDialog browserId={browserId} browserName={browserName} mode={transfer} onClose={closeTransfer} />
  return <PasswordList browserId={browserId} browserName={browserName} onClose={onClose} onTransfer={setTransfer}
    query={query} onQuery={setQuery} context={context} />
}

interface PasswordListProps extends PasswordModalProps {
  query: string
  onQuery: (query: string) => void
  onTransfer: (mode: TransferMode) => void
  context: MutableRefObject<ListContext>
}

function PasswordList({ browserId, browserName, onClose, onTransfer, query, onQuery, context }: PasswordListProps) {
  const [entries, setEntries] = useState<BrowserPassword[] | null>(null)
  const [listError, setListError] = useState('')
  const [attempt, setAttempt] = useState(0)
  const [reveal, setReveal] = useState<Reveal | null>(null)
  const [feedback, setFeedback] = useState<CopyFeedback | null>(null)
  const socket = useRef<ReturnType<typeof JSONStream> | null>(null)
  const pendingCopy = useRef<CopyAction | null>(null)
  const pendingReveals = useRef(new Set<string>())
  const list = useRef<HTMLDivElement>(null)
  const search = useRef<HTMLInputElement>(null)
  const importButton = useRef<HTMLButtonElement>(null)
  const exportButton = useRef<HTMLButtonElement>(null)

  const failConnection = useCallback((message: string) => {
    const conn = socket.current
    if (conn) {
      socket.current = null
      conn.onopen = conn.onmessage = conn.onclose = conn.onerror = null
      conn.close()
    }
    setListError(previous => previous || message)
    setEntries(null)
    setReveal(null)
    setFeedback(null)
    pendingCopy.current = null
    pendingReveals.current.clear()
  }, [])

  useLayoutEffect(() => {
    let conn: ReturnType<typeof JSONStream>
    try { conn = JSONStream('browser-passwords') } catch {
      failConnection('无法打开密码连接。')
      return
    }
    socket.current = conn
    conn.onopen = () => {
      try { conn.send({ browserId }) } catch { failConnection('无法读取浏览器密码。') }
    }
    conn.onmessage = ({ data }: MessageEvent<PasswordReply>) => {
      if ('entries' in data) {
        setEntries(data.entries ?? [])
      } else if ('copied' in data || ('error' in data && data.copy)) {
        const action = pendingCopy.current
        const field = 'copied' in data ? data.copied : data.copy
        if (!action || action.id !== data.id || action.field !== field) return
        pendingCopy.current = null
        setFeedback('error' in data ? { ...action, state: 'error', message: data.error } : { ...action, state: 'done' })
      } else if ('error' in data && !data.id) {
        failConnection(data.error)
      } else {
        if (!data.id || !pendingReveals.current.delete(data.id)) return
        setReveal(current => {
          if (!current || current.state !== 'loading' || current.id !== data.id) return current
          return 'error' in data ? { id: current.id, state: 'error', message: data.error } : { id: current.id, state: 'visible', value: data.password }
        })
      }
    }
    conn.onerror = conn.onclose = () => failConnection('密码连接已中断。')
    return () => {
      socket.current = null
      pendingCopy.current = null
      pendingReveals.current.clear()
      conn.onopen = conn.onmessage = conn.onclose = conn.onerror = null
      conn.close()
    }
  }, [attempt, browserId, failConnection])

  useLayoutEffect(() => {
    if (!entries && !listError) return
    if (list.current) list.current.scrollTop = context.current.scrollTop
    const mode = context.current.returnTo
    if (mode) {
      const target = mode === 'export' ? exportButton.current : importButton.current
      if (target && !target.disabled) target.focus({ preventScroll: true })
      context.current.returnTo = undefined
    }
  }, [entries, listError, context])

  useEffect(() => {
    if (feedback?.state !== 'done') return
    const timer = window.setTimeout(() => setFeedback(null), 2200)
    return () => window.clearTimeout(timer)
  }, [feedback])

  function send(id: string, copy?: CopyField) {
    const conn = socket.current
    if (!conn || conn.readyState !== conn.OPEN) {
      failConnection('密码连接已中断。')
      return
    }
    if (copy) {
      if (pendingCopy.current) return
      pendingCopy.current = { id, field: copy }
      setFeedback({ id, field: copy, state: 'pending' })
      setReveal(current => current?.id === id ? current : null)
    } else {
      setReveal({ id, state: 'loading' })
      if (pendingReveals.current.has(id)) return
      pendingReveals.current.add(id)
    }
    try { conn.send(copy ? { id, copy } : { id }) } catch { failConnection('密码操作发送失败。') }
  }

  function changeQuery(value: string) {
    setReveal(null)
    if (!pendingCopy.current) setFeedback(null)
    context.current.scrollTop = 0
    if (list.current) list.current.scrollTop = 0
    onQuery(value)
  }

  function transfer(mode: TransferMode) {
    context.current = { scrollTop: list.current?.scrollTop ?? 0, returnTo: mode }
    onTransfer(mode)
  }

  function copyButton(entry: BrowserPassword, field: CopyField) {
    const label = field === 'username' ? '复制账号' : '复制密码'
    const status = feedback?.id === entry.id && feedback.field === field ? feedback : null
    const accessibleLabel = status?.state === 'done' ? label + '成功' : status?.state === 'pending' ? label + '中' : label
    return <button type="button" className="icon-btn" disabled={feedback?.state === 'pending' || (field === 'username' && !entry.username)}
      aria-label={accessibleLabel} title={accessibleLabel} onClick={() => send(entry.id, field)}>
      <Icon name={status?.state === 'done' ? 'check' : 'copy'} size={15} />
    </button>
  }

  const term = query.trim().toLowerCase()
  const matches = entries?.filter(entry => [entry.siteName, entry.host, entry.origin, entry.username].some(value => value?.toLowerCase().includes(term))) ?? []
  return <Modal title="密码管理" subtitle={'浏览器「' + browserName + '」 · 持久会话'} width={720} className="bcl-modal" onClose={onClose} footer={<>
    <button ref={importButton} className="btn btn-secondary" onClick={() => transfer('import')}>导入密码 CSV</button>
    <button ref={exportButton} className="btn btn-secondary" disabled={!entries?.length} onClick={() => transfer('export')}>导出密码 CSV</button>
    <button className="btn btn-secondary" onClick={onClose}>关闭</button>
  </>}>
    <div className="bcl-toolbar">
      <BrowserListSearch inputRef={search} label="搜索站点、域名或账号" value={query} onChange={changeQuery} />
      {entries && <span className="bcl-summary" role="status">{term ? '匹配 ' + matches.length + ' / ' + entries.length + ' 条' : '共 ' + entries.length + ' 条'}</span>}
    </div>
    {listError ? <div className="bcl-empty"><p className="desktop-error" role="alert">{listError}</p>
      <button className="btn btn-small btn-secondary" onClick={() => { setListError(''); setAttempt(previous => previous + 1) }}>重新读取</button></div>
      : !entries ? <p className="bcl-status" role="status">正在读取浏览器密码…</p>
      : !entries.length ? <p className="bcl-empty">这个浏览器还没有保存密码。登录网站并确认保存后，可在这里查看。</p>
      : !matches.length ? <div className="bcl-empty"><span>没有匹配的账号。</span><button className="btn btn-small btn-secondary" onClick={() => { changeQuery(''); search.current?.focus() }}>清除搜索</button></div>
      : <div ref={list} className="bcl-list scroll-area" role="list" aria-label="已保存的账号">
        {matches.map(entry => {
          const current = reveal?.id === entry.id ? reveal : null
          const copyError = feedback?.id === entry.id && feedback.state === 'error' ? feedback : null
          return <div key={entry.id} className="bcl-row bcl-password-row" role="listitem" aria-label={(entry.siteName || entry.host) + ' · ' + (entry.username || '无账号')}>
            <div className="bcl-main"><strong className="bcl-title">{entry.siteName || entry.host}</strong>
              <span className="bcl-meta mono">{entry.origin}</span>
              {entry.lastUsed && <span className="bcl-meta">最后使用 · {entry.lastUsed}</span>}
            </div>
            <div className="bcl-password-field"><span className="mono">{entry.username || '（无账号）'}</span>
              <div className="bcl-pw-actions">{copyButton(entry, 'username')}</div>
              {copyError?.field === 'username' && <small className="desktop-error" role="alert">{copyError.message}</small>}
            </div>
            <div className="bcl-password-field"><span className="bcl-sensitive mono">{current?.state === 'visible' ? current.value : current?.state === 'loading' ? '读取中…' : '••••••••'}</span>
              <div className="bcl-pw-actions">{copyButton(entry, 'password')}
                <button type="button" className="icon-btn" aria-label={current?.state === 'visible' ? '隐藏密码' : current?.state === 'loading' ? '取消显示密码' : current?.state === 'error' ? '重试显示密码' : '显示密码'}
                  title={current?.state === 'visible' ? '隐藏密码' : current?.state === 'loading' ? '取消显示密码' : current?.state === 'error' ? '重试显示密码' : '显示密码'}
                  aria-pressed={current?.state === 'visible' || current?.state === 'loading'}
                  onClick={() => current && current.state !== 'error' ? setReveal(null) : send(entry.id)}>
                  <Icon name={current?.state === 'visible' ? 'eyeOff' : current?.state === 'loading' ? 'refresh' : 'eye'} size={15} />
                </button>
              </div>
              {current?.state === 'error' && <small className="desktop-error" role="alert">{current.message}</small>}
              {copyError?.field === 'password' && <small className="desktop-error" role="alert">{copyError.message}</small>}
            </div>
          </div>
        })}
      </div>}
  </Modal>
}
