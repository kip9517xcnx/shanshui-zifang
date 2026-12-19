import { Icon } from '../icons'
import type { QuickView } from './QuickSettings'
import type { Quote } from './useWallet'
import './quick.css'

export function useQuickPayment(quick: QuickView, quote: Quote | null) {
  const active = !!quick?.Active
  const allowed = active && !!quote?.QuickAllowed
  const ended = !active && (quote?.QuickAllowed || quote?.QuickReason)
  const reason = ended ? '本次免密授权已结束' : quote?.QuickReason
  return { active, allowed, reason }
}

export function QuickPaymentOption({ quick, status, onOpen, review, rental }: {
  quick: QuickView
  status: ReturnType<typeof useQuickPayment>
  onOpen?: () => void
  review?: boolean
  rental?: boolean
}) {
  const { active, allowed, reason } = status
  if (!onOpen && !reason && !allowed) return null
  const remaining = active ? `今日剩余 ${quick.Remaining} USDT` : ''
  let title = active ? '免密已开启' : '小额免密'
  let detail = active ? remaining : '设置单笔和每日上限'
  if (allowed) {
    title = rental ? '本次转账及租金可免密支付' : '本次可免密支付'
  } else if (review) {
    title = '本笔需要支付 PIN'
    detail = reason || (active ? '本笔超出授权范围' : '可在此开启小额免密')
  }
  return (
    <div className="quick-payment-option" data-active={review ? allowed : active}>
      <Icon name={allowed ? 'check' : 'shield'} size={16} />
      <div>
        <strong>{title}</strong>
        <small>{detail}</small>
      </div>
      {onOpen && (
        <button type="button" className="btn btn-secondary btn-small" onClick={onOpen}>
          {active ? '管理免密' : '开启免密'}
        </button>
      )}
    </div>
  )
}
