import { useState } from 'react'
import { Modal } from '../components/Modal'
import { useNotice } from '../components/Toast'
import { errorText, type Request, type WalletView } from './useWallet'

type Props = { wallet: WalletView; request: Request; onClose: () => void; onUpdate: (v: WalletView) => void }
const scope = (v: WalletView) => ({ ID: v.Open.ID, Number: v.Number, Network: v.Network })

export function RentalSettings({ wallet, request, onClose, onUpdate }: Props) {
  const notify = useNotice()
  const [address, setAddress] = useState(wallet.Rental?.Address || '')
  const [amount, setAmount] = useState(wallet.Rental?.Amount || '')
  const [auto, setAuto] = useState(!!wallet.Rental?.Auto)
  const [busy, setBusy] = useState(false)
  async function save(remove: boolean) {
    if (busy) return
    setBusy(true)
    try {
      const v = await request<WalletView>(remove ? 'clear-rental' : 'set-rental', {
        ...scope(wallet),
        To: remove ? '' : address.trim(),
        Amount: remove ? '' : amount.trim(),
        Auto: !remove && auto,
      })
      onUpdate(v)
      onClose()
      notify(remove ? '租用预设已清除' : '租用预设已保存', 'success')
    } catch (e) {
      notify(errorText(e), 'error')
    } finally {
      setBusy(false)
    }
  }
  return (
    <Modal
      title="能量租用设置"
      width={455}
      dismissible={!busy}
      onClose={() => {
        if (!busy) onClose()
      }}
      footer={
        <>
          {wallet.Rental && (
            <button className="btn btn-secondary" disabled={busy} onClick={() => void save(true)}>
              清除预设
            </button>
          )}
          <button className="btn btn-secondary" disabled={busy} onClick={onClose}>
            取消
          </button>
          <button className="btn btn-primary" disabled={busy} form="tron-rental-settings" type="submit">
            保存
          </button>
        </>
      }
    >
      <form
        className="wallet-form"
        id="tron-rental-settings"
        onSubmit={(e) => {
          e.preventDefault()
          void save(false)
        }}
      >
        <p className="desktop-muted">使用支持向付款地址返还能量的服务。设置仅用于当前账户和波场网络。</p>
        <label>
          租金收款地址
          <input
            autoFocus
            required
            spellCheck={false}
            autoComplete="off"
            value={address}
            onChange={(e) => setAddress(e.target.value)}
          />
        </label>
        <label>
          每次租金（TRX）
          <input
            required
            inputMode="decimal"
            autoComplete="off"
            value={amount}
            onChange={(e) => setAmount(e.target.value)}
          />
        </label>
        <label className="wallet-rent-auto">
          <input type="checkbox" checked={auto} onChange={(e) => setAuto(e.target.checked)} />
          代币转账能量不足时，自动进入租金确认
        </label>
      </form>
    </Modal>
  )
}
