import { useRef, useState } from 'react'
import { Modal } from '../components/Modal'
import { useNotice } from '../components/Toast'
import { matchesContact } from './ContactPicker'
import { PINField } from './PaymentPIN'
import { errorText, type Request, type WalletView } from './useWallet'
import './quick.css'

export type QuickContact = { Name: string; Address: string; Trusted: boolean }
export type QuickLimits = {
  Single: string
  Total: string
  TrustedOnly: boolean
  MaxFee: string
  AllowRental: boolean
  RentalSingle: string
  RentalTotal: string
}
export type QuickView = {
  Contacts: QuickContact[] | null
  Limits: QuickLimits
  Supported: boolean
  Active: boolean
  Used: string
  Remaining: string
  RemainingRental: string
  Revision: number
}

type Props = {
  wallet: WalletView
  request: Request
  onClose: () => void
  onUpdate: (v: WalletView) => void
  transferTo?: string
  forRental?: boolean
}

function trustedRows(rows: QuickContact[]) {
  return JSON.stringify(rows.filter(row => row.Trusted).map(({ Name, Address }) => [Name, Address]))
}

export function QuickSettingsDialog({ wallet, ...props }: Props) {
  if (!wallet.Quick) return null
  const scope = [wallet.Open.ID, wallet.Number, wallet.Network, wallet.Quick.Revision].join('/')
  return <QuickEditor key={scope} wallet={wallet} quick={wallet.Quick} {...props} />
}

function QuickEditor({ wallet, request, onUpdate, onClose, quick, transferTo, forRental }: Props & { quick: QuickView }) {
  const notify = useNotice()
  const [book, setBook] = useState(!quick.Supported || (transferTo === undefined && !quick.Active && !quick.Contacts?.length))
  const [contacts, setContacts] = useState<QuickContact[]>(quick.Contacts || [])
  const [limits, setLimits] = useState(quick.Limits)
  const [pin, setPIN] = useState('')
  const [busy, setBusy] = useState(false)
  const form = useRef<HTMLFormElement>(null)
  const network = wallet.Catalog.find(n => n.ID === wallet.Network)!
  const trustChanged = trustedRows(contacts) !== trustedRows(quick.Contacts || [])
  const contactsChanged = JSON.stringify(contacts) !== JSON.stringify(quick.Contacts || [])
  const limitsChanged = JSON.stringify(limits) !== JSON.stringify(quick.Limits)
  const needPIN = !book || trustChanged || limitsChanged
  const missingPIN = needPIN && !wallet.PINSet
  const trusted = contacts.filter(row => row.Trusted)
  const added = trusted.filter(row => !quick.Contacts?.some(saved => saved.Trusted && saved.Address === row.Address))
  const noTrustedRecipient = limits.TrustedOnly && !trusted.length
  const missingRental = limits.AllowRental && !wallet.Rental
  const batchBusy = network.Tron && wallet.BatchBusy === true
  const validAddress = network.Tron ? /^T[1-9A-HJ-NP-Za-km-z]{33}$/ : /^0x[0-9a-f]{40}$/i
  const recipient = transferTo && validAddress.test(transferTo) ? transferTo : ''
  const contact = recipient ? contacts.find(row => network.Tron ? row.Address === recipient : row.Address.toLowerCase() === recipient.toLowerCase()) : undefined
  const newContact = !!contact && !quick.Contacts?.some(row => row.Address === contact.Address)
  const currentUntrusted = limits.TrustedOnly && !!recipient && !contact?.Trusted
  const enableBlocked = batchBusy || noTrustedRecipient || currentUntrusted || missingRental
  const active = quick.Active

  function editLimits(change: Partial<QuickLimits>) {
    setLimits(previous => ({ ...previous, ...change }))
    setPIN('')
  }
  function editContacts(rows: QuickContact[]) {
    setContacts(rows)
    setPIN('')
  }
  function tab(showBook: boolean) {
    if (showBook === book) return
    setBook(showBook)
    setPIN('')
  }
  function trustCurrent(checked: boolean) {
    if (!contact) {
      editContacts([...contacts, { Name: '', Address: recipient, Trusted: true }])
      return
    }
    if (!checked && !contact.Name && newContact) {
      editContacts(contacts.filter(row => row !== contact))
      return
    }
    editContacts(contacts.map(row => row === contact ? { ...row, Trusted: checked } : row))
  }
  async function save(action: 'quick-enable' | 'quick-disable' | 'quick-save') {
    if (busy || (action === 'quick-enable' && (book || enableBlocked))) return
    if (action === 'quick-save' && !contactsChanged && !limitsChanged) {
      onClose()
      return
    }
    if (action !== 'quick-disable') {
      if (missingPIN || (needPIN && pin.length !== 6)) return
      if (contacts.some(row => !row.Address.trim() || !row.Name.trim())) {
        tab(true)
        notify('请补全收款人备注和地址。', 'info')
        return
      }
    }
    setBusy(true)
    const profile = { Revision: quick.Revision, Contacts: contacts, Limits: limits }
    const scope = { ID: wallet.Open.ID, Number: wallet.Number, Network: wallet.Network }
    try {
      const next = await request<WalletView>(action, action === 'quick-disable' ? scope : {
        ...scope,
        Quick: { [wallet.Network]: profile },
        PIN: needPIN ? pin : '',
        To: wallet.Rental?.Address || '',
        Amount: wallet.Rental?.Amount || '',
      })
      onUpdate(next)
      onClose()
      const message = action === 'quick-disable' ? '已关闭免密' : action === 'quick-enable' ? '小额免密已开启' : book && !limitsChanged ? '地址簿已保存' : '支付设置已保存'
      notify(message, 'success')
    } catch (error) {
      notify(errorText(error), 'error')
    } finally {
      setPIN('')
      setBusy(false)
    }
  }
  const decimal = (field: 'Single' | 'Total' | 'MaxFee' | 'RentalSingle' | 'RentalTotal', label: string) => (
    <label>{label}
      <input required inputMode="decimal" maxLength={80} value={limits[field]} onChange={e => editLimits({ [field]: e.target.value })} />
    </label>
  )
  return (
    <Modal
      title={quick.Supported ? '支付设置' : '地址簿'}
      subtitle={`${wallet.Open.Name} · 账户 ${wallet.Number} · ${network.Name}`}
      width={640}
      className="quick-window"
      dismissible={!busy}
      closeDisabled={busy}
      onClose={onClose}
      footer={
        <>
          <div className="quick-auth-field wallet-form">
            {missingPIN ? <p className="wallet-notice">请先设置支付 PIN</p> : needPIN && (
              <PINField form="wallet-quick-form" value={pin} onChange={setPIN} disabled={busy}
                autoFocus={!book && !enableBlocked && !active && quick.Revision > 0} />
            )}
          </div>
          <button type="button" className="btn btn-secondary" disabled={busy} onClick={onClose}>取消</button>
          {!book && (limitsChanged || contactsChanged) && (
            <button type="button" className="btn btn-secondary" disabled={busy || missingPIN}
              onClick={() => { if (form.current?.reportValidity()) void save('quick-save') }}>仅保存设置</button>
          )}
          <button
            className="btn btn-primary"
            type="submit"
            form="wallet-quick-form"
            value={book ? 'save' : 'enable'}
            disabled={busy || missingPIN || (!book && enableBlocked)}
          >
            {busy ? '处理中…' : book ? (limitsChanged ? '保存全部设置' : '保存地址簿') : active ? '更新免密' : '开启免密'}
          </button>
        </>
      }
    >
      <div className="quick-dialog">
        {quick.Supported && (
          <div className="wallet-tabs" aria-label="支付设置">
            <button type="button" className={book ? 'is-active' : ''} aria-pressed={book} disabled={busy} onClick={() => tab(true)}>地址簿</button>
            <button type="button" className={!book ? 'is-active' : ''} aria-pressed={!book} disabled={busy} onClick={() => tab(false)}>小额免密</button>
          </div>
        )}
        {quick.Supported && (active || (!book && quick.Used && quick.Used !== '0')) && (
          <div className="quick-active">
            <div>
              <strong>今日剩余 {quick.Remaining} USDT</strong>
              {quick.Used && <span>已用 {quick.Used} USDT</span>}
            </div>
            {active && <button type="button" className="btn btn-secondary btn-small" disabled={busy} onClick={() => void save('quick-disable')}>关闭免密</button>}
          </div>
        )}
        <form ref={form} id="wallet-quick-form" className="wallet-form" autoComplete="off" onSubmit={event => {
          event.preventDefault()
          void save(book ? 'quick-save' : 'quick-enable')
        }}>
          <fieldset className="quick-fields" disabled={busy}>
            {book ? (
              <>
                <AddressBook contacts={contacts} supported={quick.Supported} onChange={editContacts} />
                {quick.Supported && added.length > 0 && !batchBusy && (
                  <button type="button" className="btn btn-secondary btn-small quick-continue" onClick={() => tab(false)}>继续设置免密</button>
                )}
                {limitsChanged && <p className="wallet-notice">将同时保存修改后的免密额度和收款范围。</p>}
              </>
            ) : (
              <>
                {batchBusy && <p className="wallet-notice" role="status">波场批量转账任务进行中，任务结束后可开启免密。</p>}
                <div className="quick-grid quick-limits">
                  {decimal('Single', '单笔免密上限（USDT）')}
                  {decimal('Total', '每日免密上限（USDT）')}
                </div>
                <section className="quick-section">
                  <div className="quick-rule">
                    <label className="wallet-rent-auto">
                      <input type="checkbox" checked={limits.TrustedOnly} onChange={e => {
                        if (newContact && !contact.Name.trim()) trustCurrent(false)
                        editLimits({ TrustedOnly: e.target.checked })
                      }} />
                      仅限受信收款人
                    </label>
                    <button type="button" className="btn btn-secondary btn-small" onClick={() => tab(true)}>管理收款人（{trusted.length}）</button>
                  </div>
                  {!limits.TrustedOnly && <p className="wallet-notice quick-warning">额度内的任意收款地址都可使用免密。</p>}
                  {limits.TrustedOnly && recipient && (
                    <div className="quick-current">
                      <label className="wallet-rent-auto">
                        <input type="checkbox" aria-label="允许当前收款人免密" checked={!!contact?.Trusted} onChange={e => trustCurrent(e.target.checked)} />
                        允许当前收款人免密{contact?.Name && <strong>{contact.Name}</strong>}
                      </label>
                      <code className="selectable-text" dir="ltr">{recipient}</code>
                      {contact?.Trusted && newContact && (
                        <input aria-label="当前收款人备注" placeholder="收款人备注，开启时一并保存到地址簿" required maxLength={48}
                          value={contact.Name} onChange={e => editContacts(contacts.map(row => row === contact ? { ...row, Name: e.target.value } : row))} />
                      )}
                    </div>
                  )}
                  {noTrustedRecipient && !recipient && <p className="wallet-notice quick-warning">请在地址簿勾选允许免密的收款人，可在此一起授权。</p>}
                  {contactsChanged && <p className="wallet-notice">开启时将一并保存地址簿中的更改。</p>}
                  {added.filter(row => !limits.TrustedOnly || row !== contact).map(row => (
                    <div className="quick-added" key={row.Address}>
                      <span>新增受信收款人 · {row.Name}</span>
                      <code className="selectable-text" dir="ltr">{row.Address}</code>
                    </div>
                  ))}
                </section>
                <details className="quick-advanced">
                  <summary>{network.Tron ? '网络费与能量租用' : '网络费设置'}</summary>
                  <div className="quick-fee">
                    {decimal('MaxFee', '每笔网络费上限（' + network.Native + '）')}
                    {network.Tron && (
                      <label className="wallet-rent-auto">
                        <input type="checkbox" checked={limits.AllowRental} onChange={e => editLimits({ AllowRental: e.target.checked })} />
                        配套租用能量也免密
                      </label>
                    )}
                  </div>
                  {network.Tron && limits.AllowRental && (
                    <div className="quick-grid">
                      {decimal('RentalSingle', '单次租金上限（TRX）')}
                      {decimal('RentalTotal', '每日租金上限（TRX）')}
                    </div>
                  )}
                </details>
                {forRental && !limits.AllowRental && <p className="wallet-notice quick-warning">可在网络费与能量租用中开启配套免密。</p>}
                {network.Tron && limits.AllowRental && (
                  <p className="wallet-notice quick-provider">{wallet.Rental ? <>
                    免密租金 {wallet.Rental.Amount} TRX / 次 · <code className="selectable-text">{wallet.Rental.Address}</code>
                  </> : '请先在波场资源中配置租赁服务与金额。'}</p>
                )}
              </>
            )}
            {active && (contactsChanged || limitsChanged) && <p className="wallet-notice quick-footnote">仅保存设置会关闭免密，今日已用额度会保留。</p>}
          </fieldset>
        </form>
      </div>
    </Modal>
  )
}

type AddressBookProps = {
  contacts: QuickContact[]
  supported: boolean
  onChange: (contacts: QuickContact[]) => void
}

function AddressBook({ contacts, supported, onChange }: AddressBookProps) {
  const list = useRef<HTMLDivElement>(null)
  const [query, setQuery] = useState('')
  const [editing, setEditing] = useState<number>()
  // Keep the current edit and required fields reachable even when the text no longer matches.
  const visible = contacts.map((row, index) => ({ row, index })).filter(({ row, index }) =>
    index === editing || !row.Name || !row.Address || matchesContact(row, query),
  )
  function search(text: string) {
    setQuery(text)
    setEditing(undefined)
    list.current?.scrollTo(0, 0)
  }
  function edit(index: number, change: Partial<QuickContact>) {
    setEditing(index)
    onChange(contacts.map((row, i) => i === index ? { ...row, ...change } : row))
  }
  function add() {
    setQuery('')
    setEditing(contacts.length)
    onChange([...contacts, { Name: '', Address: '', Trusted: false }])
  }
  function remove(index: number) {
    setEditing(undefined)
    onChange(contacts.filter((_, i) => i !== index))
  }
  return (
    <>
      <div className="quick-book-tools">
        {!!contacts.length && (
          <input
            type="search"
            aria-label="搜索地址簿"
            placeholder="搜索备注或收款地址"
            spellCheck={false}
            value={query}
            onChange={event => search(event.target.value)}
            onKeyDown={event => {
              if (event.nativeEvent.isComposing) return
              if (event.key === 'Enter') event.preventDefault()
              if (event.key === 'Escape' && query) {
                event.preventDefault()
                event.stopPropagation()
                search('')
              }
            }}
          />
        )}
        <button className="btn btn-secondary quick-add" type="button" onClick={add}>添加收款人</button>
      </div>
      {contacts.length ? (
        <div
          className="wallet-scroll quick-scroll quick-contact-list"
          ref={list}
          role="group"
          aria-label="地址簿收款人"
          data-long={contacts.length > 2}
        >
          {!visible.length && <p className="wallet-notice" role="status">没有匹配的收款人。</p>}
          {visible.map(({ row, index }) => (
            <div key={index} className="quick-contact">
              <div className="quick-contact-head">
                <label>收款人备注
                  <input required autoFocus={index === editing} maxLength={48} value={row.Name} onChange={e => edit(index, { Name: e.target.value })} />
                </label>
                {supported && (
                  <label className="wallet-rent-auto">
                    <input type="checkbox" checked={row.Trusted} disabled={!row.Address.trim()} onChange={e => edit(index, { Trusted: e.target.checked })} />
                    允许免密
                  </label>
                )}
                <button className="btn btn-secondary btn-small" type="button" onClick={() => remove(index)}>移除</button>
              </div>
              <label>收款地址
                <input required spellCheck={false} maxLength={64} value={row.Address} onChange={e => edit(index, { Address: e.target.value, Trusted: false })} />
              </label>
            </div>
          ))}
        </div>
      ) : (
        <p className="wallet-notice">当前账户在此网络还没有常用收款人。</p>
      )}
    </>
  )
}
