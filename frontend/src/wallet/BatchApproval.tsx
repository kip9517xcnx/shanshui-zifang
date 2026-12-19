import { useState } from 'react'
import { Modal } from '../components/Modal'
import { modes, totalAmount, type BatchTask } from './BatchRows'
import { BatchRental, TronBatchFees, tronFeeHint } from './BatchRental'
import { BusyLabel } from './PaymentFlow'
import { PINField } from './PaymentPIN'
import { errorText, networkTitle, type Network } from './useWallet'

export type BatchAction = 'batch-start' | 'batch-retry' | 'batch-revoke' | 'batch-stop'
interface Props {
  action: BatchAction
  task: BatchTask
  network: Network
  onConfirm: (pin: string, feeLimit: string) => Promise<void>
  onClose: () => void
}
const captions = {
  'batch-start': '确认并执行', 'batch-retry': '重试失败项', 'batch-revoke': '撤销剩余授权', 'batch-stop': '终止任务',
}

export function BatchApproval({ task, action, network, onConfirm, onClose }: Props) {
  const [pin, setPin] = useState('')
  const [feeLimit, setFeeLimit] = useState(task.FeeLimit)
  const [error, setError] = useState('')
  const [submitting, setSubmitting] = useState(false)
  const retry = action === 'batch-retry'
  const stop = action === 'batch-stop'
  const revoke = action === 'batch-revoke'
  const rows = task.Rows.map((row, i) => ({ ...row, number: i + 1 })).filter(row =>
    retry ? row.State === 'failed' : row.State !== 'confirmed' && row.State !== 'failed')
  const rents = rows.filter(row => retry || !row.RentalHash).length
  async function confirm() {
    if (submitting) return
    setSubmitting(true)
    setPin('')
    try {
      await onConfirm(pin, feeLimit.trim())
    } catch (err) {
      setError(errorText(err))
      setSubmitting(false)
    }
  }
  return <Modal title={captions[action]} subtitle={task.Name} width={stop ? 440 : 740} className="batch-dialog"
    dismissible={!submitting} closeDisabled={submitting} onClose={() => { if (!submitting) onClose() }}
    footer={<>
      <button className="btn btn-secondary" type="button" onClick={onClose} disabled={submitting}>取消</button>
      <button type="submit" className={stop ? 'btn btn-danger' : 'btn btn-primary'} form="batch-approve" disabled={submitting}>
        {submitting ? <BusyLabel>正在处理</BusyLabel> : captions[action]}
      </button>
    </>}>
    <form className="wallet-form" id="batch-approve" autoComplete="off" onSubmit={event => { event.preventDefault(); void confirm() }}>
      {stop ? <p>终止后，本任务中尚未签名的明细将停止执行。已签名的交易仍可能上链，相关记录会保留。</p> : <>
        <div className="batch-details" data-autofocus tabIndex={-1}>
          <strong>{networkTitle(network)} · USDT · {modes[task.Mode]}</strong>
          <span>付款地址　<code className="selectable-text">{task.From}</code></span>
          {task.Contract && <span>分发合约　<code className="selectable-text">{task.Contract}</code></span>}
          {network.Tron ? <TronBatchFees task={task} approval /> :
            <span>网络费已预留 {task.FeeUsed || '0'} / {task.FeeLimit} {network.Native}</span>}
          {task.Mode === 'rent' && <BatchRental tiers={task.Tiers} address={task.RentalAddress}
            maxRent={task.RentalAmount} count={rents} label="本次租金上限" />}
        </div>
        {revoke ? <p>将此账户对该分发合约的 USDT 剩余额度设为零。请确认其他任务无需使用此额度。</p> : <>
          <div className="batch-line"><strong>{retry ? '本次仅重试' : '本次待付'} {rows.length} 笔 · {totalAmount(rows)} USDT</strong></div>
          <div className="batch-review wallet-scroll">
            <table className="desktop-table" aria-label="本次授权清单">
              <thead><tr><th>序号</th><th>收款地址及备注</th><th>金额 USDT</th></tr></thead>
              <tbody>{rows.map(row => <tr key={row.number}>
                <td>{row.number}</td><td><code className="selectable-text">{row.To}</code>{row.Note && <small>{row.Note}</small>}</td><td>{row.Amount}</td>
              </tr>)}</tbody>
            </table>
          </div>
          {retry && network.Tron && <p className="batch-caution">重试失败项会为每笔重新支付租金。</p>}
          {task.Mode === 'contract' && <p>本次授权包括所需的 USDT 合约授权和分发。同组收款清单会在链上公开。</p>}
          <p className="desktop-muted">输入一次 PIN 授权本次清单，有效期 30 分钟，含排队时间。
            {network.Tron ? tronFeeHint : '网络费按签名上限预留，实际扣费以回执为准。'}</p>
        </>}
        <label>本任务网络费累计上限（{network.Native}）
          <input inputMode="decimal" value={feeLimit} required disabled={submitting} onChange={e => {setFeeLimit(e.target.value); setPin('')}} />
        </label>
        <PINField value={pin} onChange={setPin} disabled={submitting} />
      </>}
      {error && <div className="wizard-error" role="alert">{error}</div>}
    </form>
  </Modal>
}
