import { useMemo, useRef, useState } from 'react'
import { Modal } from '../components/Modal'
import { Icon } from '../icons'
import { BusyLabel } from './PaymentFlow'
import { batchLimit, csvRow, modes, parseRecipients, maximumRent, type BatchMode, type BatchTask, type Recipient } from './BatchRows'
import { BatchRental, tronFeeHint } from './BatchRental'
import { readBatchFile } from './BatchWorkbook'
import { errorText, networkTitle, type Network, type WalletView } from './useWallet'

export interface BatchDraft {
  Name: string
  Batch: { Mode: BatchMode; Contract: string; FeeLimit: string; Rows: Recipient[] }
}

interface EditorProps {
  wallet: WalletView
  network: Network
  source?: BatchTask
  onSave: (draft: BatchDraft) => Promise<void>
  onClose: () => void
}

export function BatchEditor({ wallet, network, source, onSave, onClose }: EditorProps) {
  const [name, setName] = useState(source ? source.Name.slice(0, 77) + ' 副本' : '')
  const [mode, setMode] = useState<BatchMode>(source?.Mode || (network.Tron ? 'rent' : 'direct'))
  const [contract, setContract] = useState(source?.Contract || '')
  const [limit, setLimit] = useState(source?.FeeLimit || '')
  const [text, setText] = useState(() => source?.Rows.map(row => csvRow([row.To, row.Amount, row.Note])).join('\n') || '')
  const [unified, setUnified] = useState(false)
  const [amount, setAmount] = useState('')
  const [duplicatesAccepted, setDuplicatesAccepted] = useState(false)
  const [busy, setBusy] = useState<'reading' | 'saving' | null>(null)
  const [error, setError] = useState('')
  const [readError, setReadError] = useState('')
  const fileInput = useRef<HTMLInputElement>(null)
  const sharedAmount = unified ? amount : null
  const result = useMemo(() => parseRecipients(text, sharedAmount, network.Tron), [text, sharedAmount, network.Tron])
  const { rows, total, errors, duplicates } = result
  const blocked = busy !== null || !!readError || !!errors.length || !rows.length || (!!duplicates.length && !duplicatesAccepted)
  function replaceText(next: string) {
    setError('')
    setReadError('')
    setDuplicatesAccepted(false)
    setText(next)
  }
  async function load(file: File) {
    if (busy) return
    setBusy('reading')
    try {
      replaceText(await readBatchFile(file))
    } catch (err) {
      setReadError(errorText(err))
    } finally {
      setBusy(null)
    }
  }
  async function save() {
    if (blocked) return
    setBusy('saving')
    try {
      await onSave({
        Name: name.trim(),
        Batch: { Mode: mode, Contract: mode === 'contract' ? contract.trim() : '', FeeLimit: limit.trim(), Rows: rows },
      })
    } catch (err) {
      setError(errorText(err))
      setBusy(null)
    }
  }
  const rental = wallet.Rental
  return <Modal title={source ? '复制转账任务' : '新建转账任务'} width={740} className="batch-dialog"
    subtitle={`${wallet.Open.Name} · 账户 ${wallet.Number} · ${networkTitle(network)} · USDT`}
    closeDisabled={!!busy} dismissible={!busy} onClose={() => { if (!busy) onClose() }}
    footer={<>
      <button type="button" className="btn btn-secondary" disabled={!!busy} onClick={onClose}>取消</button>
      <button type="submit" form="batch-draft" className="btn btn-primary" disabled={blocked}>
        {busy === 'saving' ? <BusyLabel>正在保存</BusyLabel> : '保存草稿'}
      </button>
    </>}>
    <form className="wallet-form" id="batch-draft" autoComplete="off" onSubmit={event => { event.preventDefault(); void save() }}>
      {source && <p className="batch-caution">副本包含原任务的全部收款人，含已付款明细。请核对后再保存。</p>}
      <div className="batch-fields">
        <label>任务名称<input autoFocus required maxLength={80} disabled={!!busy} value={name} onChange={e => setName(e.target.value)} placeholder="例如，十二月结算" /></label>
        {network.Tron ? <label>执行方式<input value={modes.rent} readOnly /></label> :
          <label>执行方式<select disabled={!!busy} value={mode} onChange={e => setMode(e.target.value as BatchMode)}>
            <option value="direct">{modes.direct}</option><option value="contract">{modes.contract}</option>
          </select></label>}
      </div>
      {mode === 'contract' && <label>山水分发合约地址
        <input value={contract} onChange={e => setContract(e.target.value)} disabled={!!busy} required spellCheck={false} placeholder="已部署的分发合约地址 0x…" />
        <span>合约分发需要代币授权，同组收款信息可在同一笔公开交易中查看。</span>
      </label>}
      <div className="batch-source">
        <div className="batch-line">
          <label htmlFor="batch-text">收款清单</label>
          <button type="button" className="btn btn-secondary btn-small" disabled={!!busy} onClick={() => fileInput.current?.click()}>
            <Icon name="import" size={13} />{busy === 'reading' ? '读取中…' : text ? '重新导入文件' : '导入文件'}
          </button>
          <input ref={fileInput} aria-label="导入收款清单" type="file" hidden accept=".csv,.tsv,.txt,.xlsx" onChange={event => {
            const selected = event.currentTarget.files?.[0]
            event.currentTarget.value = ''
            if (selected) void load(selected)
          }} />
        </div>
        <textarea id="batch-text" className="wallet-scroll" spellCheck={false} value={text} disabled={!!busy} required rows={6} dir="ltr" wrap="off"
          placeholder={'收款地址,金额,备注（选填）\n可直接粘贴 Excel 的多行数据'} onChange={e => replaceText(e.target.value)} />
        <span className="desktop-muted">每行一笔，最多 {batchLimit} 笔。支持单工作表 XLSX 和 UTF-8 CSV、TSV、TXT。金额建议用文本格式。</span>
      </div>
      <div className="batch-line">
        <label className="wallet-rent-auto"><input type="checkbox" disabled={!!busy} checked={unified} onChange={e => {
          setUnified(e.target.checked)
          setDuplicatesAccepted(false)
        }} />统一金额</label>
        {unified && <input className="batch-uniform" aria-label="每笔 USDT 金额" value={amount} required disabled={!!busy} inputMode="decimal" placeholder="每个地址的 USDT 金额"
          onChange={e => { setAmount(e.target.value); setDuplicatesAccepted(false) }} />}
        {unified && <span className="batch-caution">将覆盖清单中的原金额</span>}
      </div>
      {readError && <div className="wizard-error" role="alert">
        {readError}
        {text && <button type="button" className="btn btn-secondary btn-small" disabled={!!busy} onClick={() => setReadError('')}>沿用原清单</button>}
      </div>}
      {errors.length > 0 ? <div className="wizard-error" role="alert">{errors.map(message => <div key={message}>{message}</div>)}</div> : <>
        {duplicates.length > 0 && <label className="wallet-rent-auto batch-caution"><input type="checkbox" checked={duplicatesAccepted} disabled={!!busy} onChange={e => setDuplicatesAccepted(e.target.checked)} />
          <span>有 {duplicates.length} 笔地址重复（{duplicates.slice(0, 2).join('、')}），确认保留并逐笔支付</span>
        </label>}
        <div className="batch-line"><strong>共 {rows.length} 笔 · {total} USDT</strong></div>
      </>}
      <label>全批网络费预算上限（{network.Native}）
        <input inputMode="decimal" required maxLength={90} disabled={!!busy} value={limit} placeholder={network.Tron ? '不含租金' : '含合约授权和转账费用'} onChange={e => setLimit(e.target.value)} />
      </label>
      {network.Tron && <p className="desktop-muted">{tronFeeHint}</p>}
      {network.Tron && (rental ? <BatchRental tiers={rental.Tiers} address={rental.Address}
        maxRent={maximumRent(rental.Tiers, rental.Amount)} count={errors.length ? undefined : rows.length} label="首轮租金上限" />
        : <p className="batch-caution">请先在波场资源中设置租金地址和金额。</p>)}
      {error && <div className="wizard-error" role="alert">{error}</div>}
    </form>
  </Modal>
}
