import { rentalBudget, type BatchTask } from './BatchRows'
import type { RentalTier } from './useWallet'

export const tronFeeHint = '租金另计。租金交易和 USDT 转账的网络费按单笔签名上限预留，确认后按回执结算并释放多余预留。'

const trx = (amount?: string) => amount ? `${amount} TRX` : '待核实'

export function TronBatchFees({ task, approval }: { task: BatchTask; approval?: boolean }) {
  return <>
    <div className="batch-line batch-meta batch-fees">
      <span>已付租金 <strong>{trx(task.RentalPaid)}</strong></span>
      <span>已结算网络费 <strong>{trx(task.FeePaid)}</strong></span>
      <span>待核实预留 <strong>{trx(task.FeeReserved || task.FeeUsed)}</strong></span>
      {!approval && <span>网络费累计上限 <strong>{trx(task.FeeLimit)}</strong></span>}
    </div>
    {task.FeeReview && <p className="batch-caution">部分网络费待补核。
      {approval ? '执行前会自动核对历史回执。' : '历史回执可分批核对。'}</p>}
  </>
}

type Props = {
  tiers?: RentalTier[]
  address: string
  maxRent: string
  count?: number
  label: string
}

export function BatchRental({ tiers, address, maxRent, count, label }: Props) {
  return <div className="batch-details" aria-label="能量租用清单">
    {tiers?.length ? <>
      <span>按每笔模拟所需能量选用足额且租金最低的套餐。超过最大档时暂停。</span>
      {tiers.map((tier, i) => <span key={i}>
        <strong>{tier.Energy.toLocaleString('zh-CN')} 能量 · {tier.Amount} TRX</strong>
        {'　'}<code className="selectable-text" dir="ltr">{tier.Address}</code>
      </span>)}
    </> : <span>租金地址　<code className="selectable-text" dir="ltr">{address}</code></span>}
    {count !== undefined && <strong>{label}　{maxRent} × {count} 笔，共 {rentalBudget(maxRent, count)} TRX</strong>}
  </div>
}
