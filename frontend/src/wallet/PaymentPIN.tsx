import { useState } from 'react'
import { Modal } from '../components/Modal'
import { useNotice } from '../components/Toast'
import { BusyLabel } from './PaymentFlow'
import { errorText, type Request, type WalletView } from './useWallet'

export function PINField({
  value,
  onChange,
  label = '支付 PIN',
  autoFocus = false,
  disabled = false,
  form,
}: {
  value: string
  onChange: (s: string) => void
  label?: string
  autoFocus?: boolean
  disabled?: boolean
  form?: string
}) {
  return (
    <label className="wallet-pin-field">
      {label}
      <input
        className="wallet-pin"
        form={form}
        type="password"
        inputMode="numeric"
        placeholder="6 位数字"
        pattern="[0-9]{6}"
        required
        disabled={disabled}
        maxLength={6}
        minLength={6}
        autoComplete="off"
        autoFocus={autoFocus}
        value={value}
        onChange={(e) => onChange(e.target.value.replace(/[^0-9]/g, ''))}
      />
    </label>
  )
}
export function PaymentPIN({
  existing,
  request,
  onClose,
  onSaved,
}: {
  existing: boolean
  request: Request
  onClose: () => void
  onSaved: (v: WalletView) => void
}) {
  const [password, setPassword] = useState(''),
    [pin, setPIN] = useState(''),
    [again, setAgain] = useState(''),
    [busy, setBusy] = useState(false)
  const notify = useNotice()
  return (
    <Modal
      title={existing ? '重设支付 PIN' : '设置支付 PIN'}
      width={380}
      dismissible={!busy}
      closeDisabled={busy}
      onClose={() => {
        if (!busy) onClose()
      }}
      footer={
        <>
          <button className="btn btn-secondary" disabled={busy} onClick={onClose}>
            取消
          </button>
          <button type="submit" form="wallet-pin-form" className="btn btn-primary" disabled={busy}>
            {busy ? <BusyLabel>正在保存</BusyLabel> : '保存'}
          </button>
        </>
      }
    >
      <form
        id="wallet-pin-form"
        className="wallet-form"
        autoComplete="off"
        onSubmit={async (e) => {
          e.preventDefault()
          if (busy) return
          if (pin !== again) {
            notify('两次输入的 PIN 不一致', 'error')
            return
          }
          setBusy(true)
          try {
            const v = await request<WalletView>('set-pin', { Password: password, PIN: pin })
            onSaved(v)
            notify('支付 PIN 已保存', 'success')
          } catch (err) {
            notify(errorText(err), 'error')
            setPassword('')
          } finally {
            setBusy(false)
          }
        }}
      >
        <label>
          钱包解锁密码
          <input
            autoFocus
            type="password"
            required
            disabled={busy}
            value={password}
            onChange={(e) => setPassword(e.target.value)}
          />
        </label>
        <PINField label="新的 6 位支付 PIN" value={pin} onChange={setPIN} disabled={busy} />
        <PINField label="再次输入支付 PIN" value={again} onChange={setAgain} disabled={busy} />
      </form>
    </Modal>
  )
}
