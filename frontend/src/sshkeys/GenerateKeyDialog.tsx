import { useState, type FormEvent } from 'react'
import { Modal } from '../components/Modal'
import { useNotice } from '../components/Toast'
import { useKeyAction, type LocalKey } from './catalog'

interface Props { home: string; onClose: () => void; onCreated: (key: LocalKey) => void }

export function GenerateKeyDialog({ home, onClose, onCreated }: Props) {
  const [directory, setDirectory] = useState(home)
  const [filename, setFilename] = useState('id_ed25519')
  const [name, setName] = useState('')
  const [pass, setPass] = useState('')
  const [confirm, setConfirm] = useState('')
  const { busy, run } = useKeyAction()
  const notice = useNotice()

  const chooseDirectory = async () => {
    const result = await run({ action: 'directory' })
    if (result?.directory) setDirectory(result.directory)
  }
  const create = async (event: FormEvent) => {
    event.preventDefault()
    if (pass !== confirm) { notice('两次输入的口令不同', 'error'); return }
    const reply = await run({ action: 'generate', directory, filename, name, passphrase: pass })
    if (reply?.entry) {
      if (!reply.warning) notice('SSH 密钥已生成', 'success')
      onCreated(reply.entry)
    }
  }

  return <Modal title="生成 SSH 密钥" width={540} onClose={onClose} closeDisabled={!!busy} dismissible={!busy} footer={<>
    <button className="btn btn-secondary" onClick={onClose} disabled={!!busy}>返回</button>
    <button className="btn btn-primary" type="submit" form="ssh-key-generation" disabled={!!busy || !directory || !filename.trim()}>
      {busy === 'generate' ? '生成中…' : '生成密钥'}
    </button>
  </>}>
    <form id="ssh-key-generation" className="form-grid" onSubmit={create}>
      <div className="field form-grid-full">
        <label htmlFor="ssh-key-directory">保存位置</label>
        <div className="key-field-action">
          <input id="ssh-key-directory" value={directory} onChange={e => setDirectory(e.target.value)} />
          <button type="button" className="btn btn-secondary btn-small" onClick={() => void chooseDirectory()} disabled={!!busy}>选择目录…</button>
        </div>
      </div>
      <label className="field"><span>文件名</span><input value={filename} onChange={e => setFilename(e.target.value)} /></label>
      <label className="field"><span>备注名（可选）</span><input value={name} onChange={e => setName(e.target.value)} placeholder="默认使用文件名" /></label>
      <label className="field"><span>私钥口令（可选）</span><input type="password" autoComplete="new-password" value={pass}
        onChange={e => { setPass(e.target.value); if (!e.target.value) setConfirm('') }} /></label>
      <label className="field"><span>确认口令</span><input type="password" autoComplete="new-password" value={confirm} disabled={!pass} onChange={e => setConfirm(e.target.value)} /></label>
      <span className="key-format-note form-grid-full">Ed25519 · OpenSSH</span>
    </form>
  </Modal>
}
