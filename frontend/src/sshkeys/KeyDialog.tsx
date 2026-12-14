import { useEffect, useState } from 'react'
import { Clipboard } from '@wailsio/runtime'
import { Icon } from '../icons'
import { Modal } from '../components/Modal'
import { useNotice } from '../components/Toast'
import { keyID, useKeyAction, useKeyCatalog, type LocalKey } from './catalog'
import { GenerateKeyDialog } from './GenerateKeyDialog'
import './keys.css'

interface Props {
  onClose: () => void
  selectedPath?: string
  onPick?: (key: LocalKey) => void
}

function algorithmLabel(type?: string) {
  return type?.replace(/^ssh-/, '').replace(/^ecdsa-sha2-/, 'ECDSA ').toUpperCase() || '—'
}

export function KeyDialog({ onClose, selectedPath = '', onPick }: Props) {
  const catalog = useKeyCatalog()
  const { busy, run } = useKeyAction()
  const [selection, setSelection] = useState(keyID(selectedPath))
  const [creating, setCreating] = useState(false)
  const rows = Object.values(catalog.entries).sort((a, b) => a.name.localeCompare(b.name, 'zh-CN') || a.path.localeCompare(b.path))
  const current = catalog.entries[selection]
  const firstID = rows.length ? keyID(rows[0].path) : ''
  useEffect(() => {
    if (!current && (!selection || !catalog.scanning)) setSelection(firstID)
  }, [current, selection, firstID, catalog.scanning])

  const update = (entry: LocalKey) => {
    catalog.update(entry)
    setSelection(keyID(entry.path))
    setCreating(false)
  }
  const add = async () => {
    const reply = await run({ action: 'add' })
    if (reply?.entry) update(reply.entry)
  }
  const rename = async (path: string, name: string) => {
    const reply = await run({ action: 'rename', path, name })
    if (reply?.entry) update(reply.entry)
    return !!reply?.entry
  }
  if (creating) return <GenerateKeyDialog home={catalog.home} onClose={() => setCreating(false)} onCreated={update} />

  return <Modal title={onPick ? '选择本机密钥' : '本机密钥'} width={870} onClose={onClose} closeDisabled={!!busy} dismissible={!busy}
    footer={<>
      <button className="btn btn-secondary" onClick={onClose} disabled={!!busy}>{onPick ? '取消' : '关闭'}</button>
      {onPick && <button className="btn btn-primary" disabled={!!busy || !current?.hasPrivate} onClick={() => current && onPick(current)}>
        使用此密钥
      </button>}
    </>}>
    <div className="key-actions">
      <button className="btn btn-primary btn-small" onClick={() => setCreating(true)} disabled={!!busy || !catalog.home}>
        <Icon name="plus" size={14} />生成新密钥
      </button>
      <button className="btn btn-secondary btn-small" onClick={() => void add()} disabled={!!busy}>
        <Icon name="import" size={14} />添加已有…
      </button>
      <button className="btn btn-secondary btn-small" onClick={catalog.refresh} disabled={!!busy}>
        <Icon name="refresh" size={13} />刷新
      </button>
      {catalog.scanning && rows.length > 0 && <span className="key-scan" role="status">正在查找…</span>}
    </div>
    <div className="key-panes">
      <section className="key-list scroll-area" aria-label="本机 SSH 密钥列表">
        <table className="desktop-table">
          <thead><tr><th>名称</th><th>类型</th><th>关联服务器</th></tr></thead>
          <tbody>{rows.map(entry => {
            const id = keyID(entry.path)
            return <tr key={id} data-selected={id === selection} onClick={() => setSelection(id)}
              onDoubleClick={() => { if (onPick && entry.hasPrivate && !busy) onPick(entry) }}>
              <td><button className="desktop-row-button" aria-pressed={id === selection} title={entry.file || entry.path}>{entry.name}</button></td>
              <td>{algorithmLabel(entry.algorithm)}</td>
              <td title={entry.servers?.join('、')}>{entry.servers?.join('、') || '—'}</td>
            </tr>
          })}</tbody>
        </table>
        {!rows.length && !catalog.error && <p className="key-empty">{catalog.scanning ? '正在查找用户目录中的密钥…' : '未找到本机 SSH 密钥'}</p>}
        {catalog.error && <p className="key-empty" role="alert">{catalog.error}</p>}
      </section>
      <aside className="key-details scroll-area">
        {current && <KeyDetails key={keyID(current.path)} entry={current} busy={!!busy} onRename={rename} />}
      </aside>
    </div>
  </Modal>
}

interface DetailsProps { entry: LocalKey; busy: boolean; onRename: (path: string, name: string) => Promise<boolean> }

function KeyDetails({ entry, busy, onRename }: DetailsProps) {
  const [editing, setEditing] = useState(false)
  const [name, setName] = useState(entry.name)
  const notice = useNotice()
  const copy = async () => {
    if (!entry.publicKey) return
    try { await Clipboard.SetText(entry.publicKey); notice('公钥已复制', 'success') }
    catch { notice('复制公钥失败', 'error') }
  }
  return <>
    {editing ? <form className="key-field-action" onSubmit={async e => { e.preventDefault(); if (await onRename(entry.path, name)) setEditing(false) }}>
      <input autoFocus aria-label="密钥备注名" value={name} onChange={e => setName(e.target.value)} placeholder="默认使用文件名" />
      <button className="btn btn-secondary btn-small" disabled={busy}>保存</button>
      <button type="button" className="icon-btn" aria-label="取消改名" onClick={() => setEditing(false)}><Icon name="close" size={13} /></button>
    </form> : <div className="key-name">
      <strong>{entry.name}</strong>
      <button className="icon-btn" aria-label="编辑备注名" disabled={busy} onClick={() => { setName(entry.name); setEditing(true) }}><Icon name="edit" size={14} /></button>
    </div>}
    <dl>
      <dt>文件位置</dt><dd>{entry.file || entry.path}</dd>
      {entry.fingerprint && <><dt>SHA256 指纹</dt><dd>{entry.fingerprint}</dd></>}
    </dl>
    {entry.publicKey ? <>
      <div className="key-name">
        <span>{entry.hasPrivate ? '公钥' : '仅公钥'}</span>
        <button className="btn btn-secondary btn-small" onClick={() => void copy()}><Icon name="copy" size={13} />复制公钥</button>
      </div>
      <textarea className="key-public" aria-label="SSH 公钥" readOnly value={entry.publicKey} />
    </> : <p className="key-format-note">{entry.unavailable ? '文件不可用，请检查原保存位置。' : '缺少可读取的公钥。'}</p>}
  </>
}
