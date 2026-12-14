import { useState } from 'react'
import { Modal } from '../components/Modal'
import { useNotice } from '../components/Toast'
import { errorText, type Request, type WalletView } from './useWallet'

export function WalletAPIDialog({ wallet, request, onSaved, onClose }: {
  wallet: WalletView; request: Request; onSaved: (v: WalletView) => void; onClose: () => void
}) {
  const api = wallet.API!
  const [id, setID] = useState(api.Selected)
  const [key, setKey] = useState('')
  const [clearKey, setClearKey] = useState(false)
  const [busy, setBusy] = useState(false)
  const notify = useNotice()
  const choice = api.Choices.find((p) => p.ID === id)!
  const savedKey = api.HasKey && !!choice.KeyService && choice.KeyService === api.Choices.find((p) => p.ID === api.Selected)?.KeyService
  const connected = wallet.RouteState === 'ready'
  const chain = wallet.Catalog.find((n) => n.ID === wallet.Network)
  const disabled = busy || !connected || (choice.RequireKey && !key.trim() && (!savedKey || clearKey))
  async function save() {
    if (disabled) return
    setBusy(true)
    try {
      const view = await request<WalletView>('set-api', {
        ID: wallet.Open.ID, Network: wallet.Network, Provider: id, APIKey: key.trim(), ClearKey: clearKey,
      })
      setKey('')
      onSaved(view)
      notify('API 节点已验证并保存', 'success')
    } catch (err) { notify(errorText(err), 'error') }
    finally { setBusy(false) }
  }
  return <Modal title="API 节点" width={448} subtitle={chain?.Name} onClose={() => { if (!busy) onClose() }} dismissible={!busy} closeDisabled={busy}
    footer={<><button type="button" className="btn btn-secondary" disabled={busy} onClick={onClose}>取消</button>
      <button form="wallet-api-settings" className="btn btn-primary" disabled={disabled}>{busy ? '正在验证…' : '验证并保存'}</button></>}>
    <form id="wallet-api-settings" className="wallet-form" autoComplete="off" onSubmit={(e) => { e.preventDefault(); void save() }}>
      <label>节点服务<select autoFocus value={id} disabled={busy} onChange={(e) => { setID(e.target.value); setKey(''); setClearKey(false) }}>
        {api.Choices.map((p) => <option key={p.ID} value={p.ID}>{p.Name}</option>)}
      </select></label>
      <div className="desktop-muted selectable-text">{choice.URL}<br/>交易记录：{choice.Indexer}</div>
      {choice.KeyService && <label>{choice.KeyService} API Key{!choice.RequireKey && '（可选）'}
        <input type="password" spellCheck={false} autoComplete="off" readOnly={busy || clearKey} value={key} onChange={(e) => setKey(e.target.value)}
          placeholder={savedKey && !clearKey ? '已保存，留空保留' : '填写服务商提供的 API Key'} />
      </label>}
      {savedKey && !choice.RequireKey && <label className="wallet-rent-auto"><input type="checkbox" checked={clearKey} disabled={busy} onChange={(e) => { setClearKey(e.target.checked); setKey('') }}/>清除已保存的 Key</label>}
      {!connected && <p className="desktop-muted">请先连接钱包绑定的链路，再验证节点。</p>}
    </form>
  </Modal>
}
