import { useEffect, useRef, useState } from 'react'
import { DetailRows } from '../components/DesktopWorkspace'
import { useNotice } from '../components/Toast'
import {
  BusyLabel,
  PaymentPanel,
  PaymentStatus,
  PaymentSummary,
  PaymentWindow,
  QuotedFee,
  rentalSteps,
  transferRentalSteps,
  useQuoteExpired,
} from './PaymentFlow'
import { PINField } from './PaymentPIN'
import { QuickPaymentOption, useQuickPayment } from './QuickPayment'
import { units } from './TronResources'
import { WalletMark } from './WalletMark'
import { errorText, type Quote, type Request, type TransferView, type WalletView } from './useWallet'

// Re-estimation and signing read resources again; an old dashboard snapshot must not start the transition.
function hasTransferEnergy(view: WalletView, hash: string, required: number) {
  const resources = view.Snapshot.Resources
  const paidAt = view.Payments?.find((p) => p.Hash === hash)?.At
  return required > 0 && !!resources && paidAt !== undefined && resources.At >= paidAt && resources.Energy >= required
}

function networkUSDT(wallet: WalletView) {
  return wallet.Catalog.find(n => n.ID === 'tron')?.Assets[1]?.Contract
}

export type OpenRentalRecord = (v: WalletView, hash: string) => void
type Props = {
  wallet: WalletView
  request: Request
  onUpdate: (v: WalletView) => void
  onClose: () => void
  onRecord: OpenRentalRecord
}

export function RentalPayment(props: Props) {
  const [locked, setLocked] = useState(false)
  return (
    <PaymentWindow title="租用能量" locked={locked} onClose={props.onClose}>
      <RentalStep {...props} locked={locked} setLocked={setLocked} />
    </PaymentWindow>
  )
}

export function RentalStep({
  wallet,
  request,
  onUpdate,
  onClose,
  onRecord,
  original,
  transferAmount,
  onRefreshTransfer,
  onQuick,
  onReady,
  locked,
  setLocked,
}: Props & {
  original?: Quote | null
  transferAmount?: string
  onRefreshTransfer?: () => void
  onQuick?: () => void
  onReady?: (hash: string) => void
  locked: boolean
  setLocked: (v: boolean) => void
}) {
  const notify = useNotice()
  const connected = wallet.RouteState === 'ready'
  const required = original?.Tron?.Energy || 0
  const pairID = original?.Network === 'tron' && original.Asset === networkUSDT(wallet) ? original.ID : ''
  const waitingHash = wallet.WaitingRental?.Hash
  const [sentHash, setSentHash] = useState(waitingHash || '')
  const hash = sentHash || waitingHash || ''
  const [quote, setQuote] = useState<Quote | null>(null)
  const [pin, setPin] = useState('')
  const [read, setRead] = useState<'reading' | 'idle' | 'error' | 'ended'>('reading')
  const [lastCheck, setLastCheck] = useState(0)
  const [attempt, setAttempt] = useState(0)
  const posting = useRef(false)
  const expires = quote?.LinkedTransfer ? Math.min(quote.Expires, quote.LinkedTransfer.Expires) : quote?.Expires
  const expired = useQuoteExpired(expires)
  const paused = !!hash && locked
  const ended = read === 'ended'
  const order = wallet.Payments?.find((p) => p.Hash === hash) || wallet.WaitingRental
  const quickStatus = useQuickPayment(wallet.Quick, quote)
  const quick = quickStatus.allowed
  const canContinue = !!onReady && !!hash && (!pairID || (order?.State === 'confirmed' && !waitingHash)) && hasTransferEnergy(wallet, hash, required)
  const { ID } = wallet.Open
  const { Number: number, Network: network } = wallet
  const callbacks = useRef({ onUpdate, onClose, onReady })
  useEffect(() => {
    callbacks.current = { onUpdate, onClose, onReady }
  }, [onUpdate, onClose, onReady])
  useEffect(() => {
    if (waitingHash) setSentHash(waitingHash)
  }, [waitingHash])
  useEffect(() => {
    if (!connected) {
      setQuote(null)
      setPin('')
      return
    }
    if (paused || ended) return
    if (canContinue) {
      callbacks.current.onReady?.(hash)
      return
    }
    let active = true
    let timer: number
    let reportedError = false
    const fields = { ID, Number: number, Network: network }
    async function check() {
      setRead('reading')
      try {
        if (!hash) {
          const result = await request<Quote>('quote-rental', { ...fields, Energy: required, QuoteID: pairID })
          if (active) {
            setQuote(result)
            setRead('idle')
          }
          return
        }
        const view = await request<WalletView>('check-rental', { ...fields, Hash: hash })
        if (!active) return
        callbacks.current.onUpdate(view)
        setLastCheck(Date.now())
        setRead('idle')
        reportedError = false
        if (callbacks.current.onReady && !pairID && hasTransferEnergy(view, hash, required)) {
          callbacks.current.onReady(hash)
        } else if (view.WaitingRental?.Hash === hash) {
          timer = window.setTimeout(check, 8000)
        } else if (view.Payments?.find((p) => p.Hash === hash)?.State === 'confirmed') {
          if (callbacks.current.onReady) callbacks.current.onReady(hash)
          else {
            notify('租金已确认，可用能量已更新', 'success')
            callbacks.current.onClose()
          }
        } else {
          setRead('ended')
          notify('租金交易未完成，可查看原交易', 'error')
        }
      } catch (err) {
        if (!active) return
        setRead('error')
        if (!reportedError) notify(errorText(err), 'error', { key: 'tron-rental-check' })
        reportedError = true
        if (hash) timer = window.setTimeout(check, 8000)
      }
    }
    timer = window.setTimeout(check, 0)
    return () => {
      active = false
      window.clearTimeout(timer)
    }
  }, [ID, number, network, connected, hash, required, pairID, attempt, paused, ended, canContinue, request, notify])

  function refresh() {
    if (!hash && pairID && onRefreshTransfer) {
      onRefreshTransfer()
      return
    }
    setPin('')
    setQuote(null)
    setRead('reading')
    setAttempt((n) => n + 1)
  }
  async function pay() {
    if (posting.current || locked || !connected || !quote || hash) return
    if (!expires || Date.now() >= expires) {
      refresh()
      return
    }
    posting.current = true
    setLocked(true)
    try {
      const view = await request<TransferView>('send', { Network: network, QuoteID: quote.ID, UseQuick: quick, PIN: quick ? '' : pin })
      setSentHash(view.Transfer.Hash)
      setQuote(null)
      setRead('reading')
      onUpdate(view)
      if (view.Transfer.Warning) notify(view.Transfer.Warning, 'error')
      else if (view.Transfer.State === 'unknown')
        notify('租金已签名，广播结果待确认。可查看原交易。', 'info', { dismiss: 'click' })
    } catch (err) {
      notify(errorText(err), 'error')
    } finally {
      setPin('')
      posting.current = false
      setLocked(false)
    }
  }
  async function finish() {
    if (posting.current || locked || read === 'reading') return
    posting.current = true
    setLocked(true)
    try {
      onUpdate(await request<WalletView>('finish-rental', { ID, Number: number, Network: network, Hash: hash }))
      onClose()
    } catch (err) {
      notify(errorText(err), 'error')
    } finally {
      posting.current = false
      setLocked(false)
    }
  }

  const confirmed = order?.State === 'confirmed'
  const currentEnergy = (hash ? wallet.Snapshot.Resources : quote?.Tron?.Resources)?.Energy
  const total = order?.Amount || quote?.Amount || wallet.Rental?.Amount || '—'
  const checking = connected && read === 'reading'
  const chain = wallet.Catalog.find((n) => n.ID === network)
  const lastTime = lastCheck ? new Date(lastCheck).toLocaleTimeString('zh-CN', { hour12: false }) : ''
  let progressText = confirmed ? '租金已确认，等待能量到账' : onReady ? '租金已提交，等待可用能量' : '租金已提交，等待链上确认'
  let waitDetail = checking ? '正在查询交易回执和账户能量。' : `每 8 秒自动检查${lastTime ? ' · 上次检查 ' + lastTime : ''}`
  if (ended) {
    progressText = '租金交易未完成'
    waitDetail = onReady ? '转账信息已保留。' : ''
  } else if (locked) {
    progressText = '正在结束本次等待'
    waitDetail = ''
  } else if (!connected) {
    progressText = '等待钱包链路恢复'
    waitDetail = '连接恢复后会继续检查这笔租金。'
  } else if (read === 'error') {
    progressText = '暂时无法查询到账状态'
    waitDetail = '8 秒后自动重试，也可以手动检查。'
  } else if (order?.State === 'unknown') {
    progressText = '租金已签名，正在核对广播结果'
  }

  return (
    <PaymentPanel
      steps={onReady ? transferRentalSteps : rentalSteps}
      current={onReady ? 1 : hash ? 2 : locked ? 1 : 0}
      page={hash ? 'rental-receipt' : 'rental-quote'}
      footer={
        <>
          <button type="button" className="btn btn-secondary" disabled={locked} onClick={onClose}>
            {onReady ? '返回转账' : '关闭'}
          </button>
          {hash && confirmed && !ended && (
            <button
              type="button"
              className="btn btn-secondary"
              disabled={locked || checking}
              onClick={() => void finish()}
              title="租金已支付，仅结束本次等待"
            >
              {locked ? '正在结束…' : '结束等待'}
            </button>
          )}
          {ended ? (
            <button type="button" className="btn btn-primary" onClick={() => onRecord(wallet, hash)}>
              查看租金交易
            </button>
          ) : hash ? (
            <button
              type="button"
              className="btn btn-primary"
              disabled={locked || !connected || checking}
              onClick={refresh}
            >
              {checking ? '正在检查…' : '检查到账'}
            </button>
          ) : !quote || expired ? (
            <button
              type="button"
              className="btn btn-primary"
              disabled={locked || !connected || checking}
              onClick={refresh}
            >
              {checking ? <BusyLabel>估算租金中</BusyLabel> : '重新估算租金'}
            </button>
          ) : (
            <button className="btn btn-primary" form="pay-tron-rent" type="submit" disabled={locked || !connected}>
              {locked ? <BusyLabel>正在提交租金</BusyLabel> : quote.LinkedTransfer ? '确认租用并转账' : `支付 ${quote.Amount} TRX 租金`}
            </button>
          )}
        </>
      }
    >
      <form
        className="wallet-form payment-form"
        id="pay-tron-rent"
        autoComplete="off"
        onSubmit={(e) => {
          e.preventDefault()
          void pay()
        }}
      >
        <PaymentSummary
          mark={<WalletMark network={chain} />}
          label="能量租金 · 波场 TRON"
          value={`${total} TRX`}
          aside={
            transferAmount && (
              <>
                <small>待转金额</small>
                <span className="selectable-text">{transferAmount}</span>
              </>
            )
          }
        />
        {hash ? (
          <>
            <PaymentStatus
              text={progressText}
              detail={waitDetail}
              pending={connected && read !== 'error' && !ended}
              warning={ended || !connected || read === 'error'}
            />
            {required > 0 && currentEnergy != null ? (
              <div className="payment-resource">
                <div>
                  <span>可用 / 所需能量</span>
                  <strong>
                    {units(currentEnergy)} / {units(required)}
                  </strong>
                </div>
                <div
                  className="payment-resource-track"
                  role="meter"
                  aria-label="本笔转账可用能量"
                  aria-valuenow={Math.min(currentEnergy, required)}
                  aria-valuemin={0}
                  aria-valuemax={required}
                >
                  <span style={{ width: `${Math.min(100, (currentEnergy / required) * 100)}%` }} />
                </div>
              </div>
            ) : (
              <DetailRows
                rows={[{ label: '当前可用能量', value: currentEnergy == null ? '尚未同步' : units(currentEnergy) }]}
              />
            )}
            <DetailRows rows={[{ label: '能量接收账户', value: wallet.Addresses.TRON, mono: true }]} />
            {!ended && (
              <div>
                <button
                  type="button"
                  className="btn btn-secondary btn-small"
                  disabled={locked}
                  onClick={() => onRecord(wallet, hash)}
                >
                  查看租金交易
                </button>
              </div>
            )}
          </>
        ) : (
          <>
            <DetailRows
              rows={[
                { label: '租金收款地址', value: quote?.To || wallet.Rental?.Address, mono: true },
                { label: '能量接收账户', value: wallet.Addresses.TRON, mono: true },
                ...(quote
                  ? [
                      {
                        label: '租金转账网络费',
                        value: (
                          <QuotedFee fee={quote.Fee} disabled={locked || !connected || expired} refresh={refresh} />
                        ),
                      },
                    ]
                  : []),
                ...(quote?.LinkedTransfer ? [
                  { label: 'USDT 收款地址', value: quote.LinkedTransfer.To, mono: true },
                  { label: '代币交易费用上限', value: quote.LinkedTransfer.FeeCeiling + ' TRX' },
                  { label: '租金交易费用上限', value: quote.FeeCeiling + ' TRX' },
                ] : original ? [{ label: '直接转账网络费', value: original.Fee }] : []),
                ...(required > 0 && currentEnergy != null
                  ? [{ label: '还差能量', value: units(Math.max(0, required - currentEnergy)) }]
                  : []),
              ]}
            />
            {!connected ? (
              <PaymentStatus text="等待钱包链路连接" warning />
            ) : locked ? (
              <PaymentStatus text="正在签名并提交租金交易" pending />
            ) : expired ? (
              <PaymentStatus text="租金报价已过期，请重新估算" warning />
            ) : quote ? (
              <>
                {quote.LinkedTransfer && <p className="payment-note">确认后将支付租金。租金回执、新增委托、能量和费用均符合本次授权时，自动发送上述 USDT。</p>}
                <QuickPaymentOption quick={wallet.Quick} status={quickStatus} review rental onOpen={quote.LinkedTransfer ? onQuick : undefined} />
                {!quick && <PINField autoFocus label="支付 PIN" value={pin} onChange={setPin} />}
              </>
            ) : (
              <PaymentStatus
                text={read === 'error' ? '租金报价获取失败，可重新估算' : '正在估算租金转账网络费'}
                pending={checking}
                warning={read === 'error'}
              />
            )}
          </>
        )}
      </form>
    </PaymentPanel>
  )
}
