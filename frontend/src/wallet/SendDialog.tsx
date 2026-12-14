import { useEffect, useRef, useState } from 'react'
import { DetailRows } from '../components/DesktopWorkspace'
import { useNotice } from '../components/Toast'
import { PINField } from './PaymentPIN'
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
  const connected = wallet.RouteState === 'ready'
  const balance = wallet.Snapshot.Balances?.[assetKey(asset)]
  const sending = pending === 'send'
  const reading = pending === 'estimate' || pending === 'after-rental'

  function edit() {
    setRenting(false)
    setRentalHash('')
    setQuote(null)
    setPIN('')
  }
  async function estimate(usingRental = rentalHash) {
    if (inFlight.current || !connected) return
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
      const needsEnergy = next.Tron && next.Tron.Energy > next.Tron.Resources.Energy
      if (needsEnergy && !usingRental && wallet.Rental?.Auto) {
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
    if (!quote || Date.now() >= quote.Expires) {
      await estimate()
      return
    }
    if (!canSign) return
    inFlight.current = true
    setPending('send')
    try {
      const v = await request<TransferView>('send', { Network: network.ID, QuoteID: quote.ID, PIN: pin })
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

  const mayRent = !expired && shortage > 0 && !!(wallet.Rental || wallet.WaitingRental)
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
          locked={rentLocked}
          setLocked={setRentLocked}
          onClose={edit}
          onReady={(hash) => {
            setRenting(false)
            setRentalHash(hash)
            void estimate(hash)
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
                  disabled={!!pending || !connected || (!!quote && !expired && !canSign)}
                >
                  {sending ? (
                    <BusyLabel>正在提交转账</BusyLabel>
                  ) : reading ? (
                    <BusyLabel>正在估算</BusyLabel>
                  ) : expired ? (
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
                <label>
                  收款地址
                  <input
                    autoFocus
                    required
                    readOnly={reading}
                    spellCheck={false}
                    autoCapitalize="none"
                    value={to}
                    onChange={(e) => setTo(e.target.value)}
                  />
                </label>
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
                  {canSign && <PINField autoFocus value={pin} onChange={setPIN} />}
                </>
              )
            )}
          </form>
        </PaymentPanel>
      )}
    </PaymentWindow>
  )
}
