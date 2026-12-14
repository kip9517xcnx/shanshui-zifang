import { useState } from 'react'
import { Icon } from '../icons'
import { WalletMark } from './WalletMark'
import { AccountNameRow } from './AccountNameRow'
import { WalletMenu, type MenuChoice } from './WalletMenu'
import { Modal } from '../components/Modal'
import type { WalletView } from './useWallet'

export function AccountPicker({
  view,
  busy,
  onAccount,
  onRename,
  onWallet,
  onAdd,
  onCreate,
  onImport,
}: {
  view: WalletView
  busy: boolean
  onAccount: (number: number) => void
  onRename: (number: number, name: string) => Promise<void>
  onWallet: (id: string) => void
  onAdd: () => void
  onCreate: () => void
  onImport: () => void
}) {
  const [jump, setJump] = useState(false)
  const [number, setNumber] = useState(1)
  const start = Math.floor((view.Number - 1) / 100) * 100 + 1
  const length = Math.min(view.Count - start + 1, 100)
  const accounts = Array.from({ length }, (_, i): MenuChoice => {
    const number = start + i
    const defaultName = '账户 ' + number
    const name = view.AccountNames?.[number]
    return {
      id: 'account/' + number,
      label: name || defaultName,
      detail: name ? defaultName : undefined,
      mark: <Icon name="accounts" size={16} />,
      renderRow: (choice) => (
        <AccountNameRow defaultName={defaultName} name={name} onSave={(value) => onRename(number, value)}>
          {choice}
        </AccountNameRow>
      ),
    }
  })
  const others = (view.Accounts ?? [])
    .filter((w) => w.ID !== view.Open.ID)
    .map((w) => ({
      id: 'wallet/' + w.ID,
      label: w.Name,
      detail: w.Damaged ? '文件不可读 · 从助记词恢复' : undefined,
      mark: <Icon name={view.Unlocked?.includes(w.ID) ? 'wallet' : 'lock'} size={15} />,
    }))
  const commands: MenuChoice[] = [
    ...(view.Count > 100 ? [{ id: 'jump', label: '按编号切换…', mark: <Icon name="search" size={15} /> }] : []),
    { id: 'add', label: '添加账户', mark: <Icon name="plus" size={15} /> },
    { id: 'create', label: '创建钱包…', mark: <Icon name="wallet" size={15} /> },
    { id: 'import', label: '导入钱包…', mark: <Icon name="import" size={15} /> },
  ]
  return (
    <>
      <WalletMenu
        label="钱包与账户"
        caption={'钱包 · ' + (view.AccountNames?.[view.Number] || '账户 ' + view.Number)}
        value={view.Open.Name}
        current={'account/' + view.Number}
        mark={<WalletMark />}
        disabled={busy}
        groups={[
          { label: '其他钱包', items: others },
          { label: view.Open.Name, items: accounts },
        ]}
        commands={commands}
        onChoose={(id) => {
          if (id.startsWith('account/')) onAccount(Number(id.slice(8)))
          else if (id.startsWith('wallet/')) onWallet(id.slice(7))
          else if (id === 'add') onAdd()
          else if (id === 'create') onCreate()
          else if (id === 'import') onImport()
          else {
            setNumber(view.Number)
            setJump(true)
          }
        }}
      />
      {jump && (
        <Modal
          title="切换账户"
          onClose={() => setJump(false)}
          footer={
            <button type="submit" form="wallet-jump" className="btn btn-primary">
              切换
            </button>
          }
        >
          <form
            id="wallet-jump"
            className="wallet-form"
            onSubmit={(e) => {
              e.preventDefault()
              setJump(false)
              onAccount(number)
            }}
          >
            <label>
              账户编号（1 至 {view.Count}）
              <input
                autoFocus
                required
                type="number"
                min={1}
                max={view.Count}
                value={number || ''}
                onChange={(e) => setNumber(Number(e.target.value))}
              />
            </label>
          </form>
        </Modal>
      )}
    </>
  )
}
