import { useEffect, useRef, useState } from 'react'
import { DetailRows } from '../components/DesktopWorkspace'
import { useNotice } from '../components/Toast'
import { ContactPicker } from './ContactPicker'
import { PINField } from './PaymentPIN'
import { QuickPaymentOption, useQuickPayment } from './QuickPayment'
import { QuickSettingsDialog } from './QuickSettings'
import {
  BusyLabel,
  PaymentPanel,
  PaymentStatus,
  PaymentSummary,
  PaymentWindow,
  QuotedFee,
  transferSteps,
  useQuoteExpired,
} from './PaymentFlow'
import { RentalStep, type OpenRentalRecord } from './RentalPayment'
import { units } from './TronResources'
import { WalletMark } from './WalletMark'
import {
  assetKey,
  networkTitle,
  errorText,
  type Asset,
  type Network,
  type Quote,
  type Request,
  type TransferView,
  type WalletView,
} from './useWallet'

type Props = {
  wallet: WalletView
  onUpdate: (v: WalletView) => void
  onRentalRecord: OpenRentalRecord
  network: Network
  asset: Asset
  request: Request
  onClose: () => void
  onSent: (v: TransferView) => void
}

export function SendDialog({ wallet, onUpdate, onRentalRecord, network, asset, request, onClose, onSent }: Props) {
  const notify = useNotice()
  const [picking, setPicking] = useState(false)
  const [settings, setSettings] = useState(false)
  const [to, setTo] = useState('')
  const [amount, setAmount] = useState('')
  const [pin, setPIN] = useState('')
  const [quote, setQuote] = useState<Quote | null>(null)
  const [pending, setPending] = useState<'estimate' | 'after-rental' | 'send' | null>(null)
  const [renting, setRenting] = useState(false)
  const [rentalHash, setRentalHash] = useState('')
  const [rentLocked, setRentLocked] = useState(false)
  const inFlight = useRef(false)
  const mounted = useRef(true)
  useEffect(() => {
    mounted.current = true
    return () => {
      mounted.current = false
    }
  }, [])
  const expired = useQuoteExpired(quote?.Expires)
  const energy = quote?.Tron
  const shortage = energy ? Math.max(0, energy.Energy - energy.Resources.Energy) : 0
  const canSign = !(energy?.ShortTRX || (shortage > 0 && (wallet.Rental?.Auto || rentalHash)))
  const needsRequote = expired || (!!rentalHash && !canSign)
  const connected = wallet.RouteState === 'ready'
  const balance = wallet.Snapshot.Balances?.[assetKey(asset)]
  const sending = pending === 'send'
  const quickStatus = useQuickPayment(wallet.Quick, quote)
  const quick = quickStatus.allowed && !rentalHash
  const supportsQuick = wallet.Quick?.Supported && !!asset.Contract && asset.Contract === network.Assets?.[1]?.Contract &&
    asset.Symbol === 'USDT' && !rentalHash && !wallet.WaitingRental
  const openQuick = supportsQuick ? () => {
    setPIN('')
    setSettings(true)
  } : undefined
  const reading = pending === 'estimate' || pending === 'after-rental'

  function edit() {
    void request('cancel').catch(() => {})
    setRenting(false)
    setRentalHash('')
    setQuote(null)
    setPIN('')
  }
  async function estimate({ completedRental = '', rentIfNeeded = false } = {}) {
    if (inFlight.current || !connected) return
    const usingRental = completedRental || rentalHash
    setPIN('')
    inFlight.current = true
    setPending(usingRental ? 'after-rental' : 'estimate')
    try {
      const next = await request<Quote>('quote', {
        Network: network.ID,
        Asset: assetKey(asset),
        To: to,
        Amount: amount,
        ...(usingRental && { RentalHash: usingRental }),
      })
      if (!mounted.current) return
      setQuote(next)
      // Only the initial receipt callback may finish the paired payment automatically.
      if (next.Authorized && completedRental) {
        setPending('send')
        const v = await request<TransferView>('send', { Network: network.ID, QuoteID: next.ID, UsePaired: true })
        if (mounted.current) onSent(v)
        return
      }
      const needsEnergy = next.Tron && next.Tron.Energy > next.Tron.Resources.Energy
      if (needsEnergy && !usingRental && (rentIfNeeded || wallet.Rental?.Auto)) {
        setRenting(true)
      } else if (usingRental && !needsEnergy) {
        notify('可用能量已足够，已重新估算本笔转账费用', 'success')
      }
    } catch (err) {
      if (mounted.current) {
        setQuote(null)
        notify(errorText(err), 'error')
      }
    } finally {
      inFlight.current = false
      if (mounted.current) setPending(null)
    }
  }
  async function submit() {
    if (inFlight.current || !connected) return
    if (!quote || needsRequote || Date.now() >= quote.Expires) {
      await estimate()
      return
    }
    if (!canSign) return
    inFlight.current = true
    setPending('send')
    try {
      const v = await request<TransferView>('send', { Network: network.ID, QuoteID: quote.ID, UseQuick: quick, PIN: quick ? '' : pin })
      if (mounted.current) onSent(v)
    } catch (err) {
      if (mounted.current) notify(errorText(err), 'error')
    } finally {
      inFlight.current = false
      if (mounted.current) {
        setPending(null)
        setPIN('')
      }
    }
  }

  if (settings) {
    return <QuickSettingsDialog wallet={wallet} request={request} transferTo={quote?.To || to.trim()} forRental={renting}
      onClose={() => setSettings(false)} onUpdate={next => {
        onUpdate(next)
        // A session change invalidates both quotes. Return to review without sending.
        if (quote) {
          setRenting(false)
          setQuote(null)
          void estimate({ rentIfNeeded: renting })
        }
      }} />
  }
  const contacts = wallet.Quick?.Contacts ?? []
  if (picking) {
    const back = () => setPicking(false)
    return (
      <PaymentWindow title="选择收款人" locked={false} onClose={back}>
        <ContactPicker
          contacts={contacts}
          current={to}
          onBack={back}
          onChoose={address => {
            setTo(address)
            back()
          }}
        />
      </PaymentWindow>
    )
  }

  const mayRent = !rentalHash && !expired && shortage > 0 && !!(wallet.Rental || wallet.WaitingRental)
  const readLabel = pending === 'after-rental' ? '正在按当前能量重新估算转账费用' : '正在通过钱包链路估算手续费'
  const feeHint = energy?.ShortTRX
    ? '当前 TRX 余额不足以覆盖预计网络费。'
    : rentalHash
      ? '这笔转账已选择使用租用能量，可用能量仍不足。'
      : wallet.Rental?.Auto
        ? '按当前设置，先支付能量租金再确认转账。'
        : wallet.Rental
          ? '可先租用能量，或按上方预计网络费直接转账。'
          : '直接转账将使用 TRX 支付缺少能量的费用。'
  return (
    <PaymentWindow title={`转账 ${asset.Symbol}`} locked={sending || rentLocked} onClose={onClose}>
      {renting ? (
        <RentalStep
          wallet={wallet}
          request={request}
          original={quote}
          transferAmount={`${quote?.Amount || amount} ${asset.Symbol}`}
          onUpdate={onUpdate}
          onRecord={onRentalRecord}
          onQuick={openQuick}
          locked={rentLocked}
          setLocked={setRentLocked}
          onClose={edit}
          onRefreshTransfer={() => {
            setRenting(false)
            void estimate({ rentIfNeeded: true })
          }}
          onReady={(hash) => {
            setRenting(false)
            setRentalHash(hash)
            void estimate({ completedRental: hash })
          }}
        />
      ) : (
        <PaymentPanel
          steps={transferSteps}
          current={sending ? 2 : quote || reading ? 1 : 0}
          page={quote ? 'review' : 'edit'}
          footer={
            <>
              <button
                type="button"
                className="btn btn-secondary"
                disabled={sending}
                onClick={quote && !reading ? edit : onClose}
              >
                {quote && !reading ? '返回修改' : '取消'}
              </button>
              {quote && mayRent && !reading && (
                <button
                  type="button"
                  className={'btn btn-' + (canSign ? 'secondary' : 'primary')}
                  disabled={sending || !connected}
                  onClick={() => {
                    setPIN('')
                    setRenting(true)
                  }}
                >
                  {wallet.WaitingRental ? '查看已有租单' : '先租用能量'}
                </button>
              )}
              {(!quote || expired || canSign || reading || !mayRent) && (
                <button
                  className="btn btn-primary"
                  type="submit"
                  form="wallet-send-form"
                  disabled={!!pending || !connected || (!!quote && !needsRequote && !canSign)}
                >
                  {sending ? (
                    <BusyLabel>正在提交转账</BusyLabel>
                  ) : reading ? (
                    <BusyLabel>正在估算</BusyLabel>
                  ) : needsRequote ? (
                    '重新估算'
                  ) : quote ? (
                    '确认转账'
                  ) : (
                    '估算手续费'
                  )}
                </button>
              )}
            </>
          }
        >
          <form
            id="wallet-send-form"
            className="wallet-form payment-form"
            autoComplete="off"
            onSubmit={(e) => {
              e.preventDefault()
              void submit()
            }}
          >
            <PaymentSummary
              mark={<WalletMark network={network} asset={asset} />}
              label={networkTitle(network) + (asset.Contract ? ' · ' + (asset.Source || '用户导入') : '')}
              value={quote ? `${quote.Amount} ${asset.Symbol}` : asset.Symbol}
              aside={
                !quote &&
                balance && (
                  <>
                    <small>余额</small>
                    <span className="selectable-text">
                      {balance.Value} {asset.Symbol}
                    </span>
                  </>
                )
              }
            />
            {quote ? (
              <DetailRows
                rows={[
                  { label: '收款地址', value: quote.To, mono: true },
                  {
                    label: '预计网络费',
                    value: (
                      <QuotedFee
                        fee={quote.Fee}
                        disabled={!!pending || !connected || expired}
                        refresh={() => void estimate()}
                      />
                    ),
                  },
                  ...(rentalHash && quote.FeeCeiling
                    ? [{ label: '代币交易费用上限', value: quote.FeeCeiling + ' TRX' }]
                    : []),
                  ...(energy && energy.Energy > 0
                    ? [
                        {
                          label: '所需 / 可用能量',
                          value: units(energy.Energy) + ' / ' + units(energy.Resources.Energy),
                        },
                      ]
                    : []),
                ]}
              />
            ) : (
              <>
                <div className="wallet-field">
                  <div className="quick-recipient-head">
                    <label htmlFor="wallet-send-to">收款地址</label>
                    {!!contacts.length && (
                      <button
                        className="btn btn-secondary btn-small"
                        type="button"
                        aria-label="从地址簿选择收款地址"
                        disabled={reading}
                        onClick={() => setPicking(true)}
                      >
                        从地址簿选择
                      </button>
                    )}
                  </div>
                  <input
                    id="wallet-send-to"
                    autoFocus
                    required
                    readOnly={reading}
                    spellCheck={false}
                    autoCapitalize="none"
                    value={to}
                    onChange={(e) => setTo(e.target.value)}
                  />
                </div>
                <label>
                  金额
                  <span className="wallet-amount">
                    <input
                      required
                      readOnly={reading}
                      inputMode="decimal"
                      aria-label="金额"
                      value={amount}
                      onChange={(e) => setAmount(e.target.value)}
                    />
                    <span aria-hidden="true">{asset.Symbol}</span>
                  </span>
                </label>
              </>
            )}
            {!quote && openQuick && !reading && (
              <QuickPaymentOption quick={wallet.Quick} status={quickStatus} onOpen={openQuick} />
            )}
            {(quote || asset.Contract) && (
              <details className="payment-fold">
                <summary>{quote ? '交易明细' : '代币合约'}</summary>
                <DetailRows
                  rows={[
                    ...(quote ? [{ label: '付款地址', value: quote.From, mono: true }] : []),
                    ...(asset.Contract ? [{ label: '代币合约', value: asset.Contract, mono: true }] : []),
                  ]}
                />
                {quote && <p className="payment-note">{quote.FeeDetail}</p>}
              </details>
            )}
            {sending ? (
              <PaymentStatus pending text="正在签名并提交转账" />
            ) : reading ? (
              <PaymentStatus pending text={readLabel} />
            ) : !connected ? (
              <PaymentStatus warning text="等待钱包链路连接" />
            ) : quote && expired ? (
              <PaymentStatus warning text="报价已过期，重新估算后可继续" />
            ) : (
              quote && (
                <>
                  {shortage > 0 && <PaymentStatus warning text={`还差 ${units(shortage)} 能量`} detail={feeHint} />}
                  {shortage === 0 && energy?.ShortTRX && <PaymentStatus warning text={feeHint} />}
                  {canSign && <QuickPaymentOption quick={wallet.Quick} status={quickStatus} review onOpen={openQuick} />}
                  {canSign && !quick && <PINField autoFocus value={pin} onChange={setPIN} />}
                </>
              )
            )}
          </form>
        </PaymentPanel>
      )}
    </PaymentWindow>
  )
}
