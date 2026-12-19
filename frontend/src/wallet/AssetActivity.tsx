import { Icon } from '../icons'
import type { Activity, Asset } from './useWallet'

const addressKey = (address: string) => /^0x/i.test(address) ? address.toLowerCase() : address
export const paymentKey = (a: Pick<Activity, 'Hash' | 'Asset'>) => ['payment', a.Hash.toLowerCase(), addressKey(a.Asset)].join('/')
export function activityKey(a: Pick<Activity, 'Hash' | 'Asset' | 'Event' | 'Kind' | 'Local' | 'PaymentEvent'> & Partial<Pick<Activity, 'From' | 'To' | 'Amount'>>) {
  if (a.Local) return paymentKey(a) + (a.PaymentEvent ? '/' + a.PaymentEvent : '')
  const key = [a.Hash.toLowerCase(), addressKey(a.Asset), a.Event || '', a.Kind || ''].join('/')
  if (!a.Event && a.Asset !== 'native' && a.From && a.To && a.Amount) {
    return ['legacy', key, addressKey(a.From), addressKey(a.To), a.Amount].join('/')
  }
  return key
}
export function direction(r: Activity, owner: string, tron: boolean) {
  if (r.Kind === 'approval') return '授权变更'
  const same = (a: string) => (tron ? a === owner : a.toLowerCase() === owner.toLowerCase())
  return same(r.From) ? (same(r.To) ? '自转' : '转出') : '转入'
}
// An ERC-20 transaction may produce several logs. Replace only the one that
// matches the locally signed payment, retaining every other activity.
export function mergedActivities(local: Activity[], history: Activity[], tron: boolean) {
  const rows = [...history]
  const eq = (a: string, b: string) => (tron ? a === b : a.toLowerCase() === b.toLowerCase())
  for (const p of local) {
    const i = rows.findIndex(
      (t) =>
        !t.Local && (t.Kind || '') === (p.Kind || '') &&
        t.Hash.toLowerCase() === p.Hash.toLowerCase() &&
        t.Asset === p.Asset &&
        t.Amount === p.Amount &&
        eq(t.From, p.From) &&
        eq(t.To, p.To),
    )
    if (i >= 0) {
      const event = rows[i]
      const final = event.State === 'confirmed' || event.State === 'failed'
      rows[i] = {
        ...p,
        Local: true,
        State: final ? event.State : p.State,
        CanRetry: !final && p.CanRetry,
        Height: event.Height ?? p.Height,
        Event: event.Event,
        At: event.At,
      }
    } else rows.push({ ...p, Local: true })
  }
  return rows.sort((a, b) => b.At - a.At)
}
export function AssetActivity({
  asset,
  rows,
  owner,
  tron,
  at,
  onOpen,
  stateName,
}: {
  asset: Asset
  rows: Activity[]
  owner: string
  tron: boolean
  at: number
  onOpen: (r?: Activity) => void
  stateName: (s: string) => string
}) {
  return (
    <section className="desktop-detail-section wallet-activity" aria-label="最近活动">
      <div className="wallet-activity-heading">
        <h3>最近活动</h3>
        {(rows.length > 0 || at > 0) && (
          <button type="button" className="wallet-activity-more" onClick={() => onOpen()}>
            查看全部
            <Icon name="chevronRight" size={12} />
          </button>
        )}
      </div>
      <div className="wallet-activity-list scroll-area">
        {rows.length ? (
          rows.slice(0, 5).map((r) => (
            <button key={activityKey(r)} type="button" onClick={() => onOpen(r)}>
              <span>
                <strong>{direction(r, owner, tron)}</strong>
                <small>
                  {new Date(r.At).toLocaleString('zh-CN', {
                    month: '2-digit',
                    day: '2-digit',
                    hour: '2-digit',
                    minute: '2-digit',
                  })}
                </small>
              </span>
              <span>
                <b>
                  {r.Amount} {asset.Symbol}
                </b>
                <small>{stateName(r.State)}</small>
              </span>
            </button>
          ))
        ) : (
          <span className="desktop-muted">{at ? '暂无该币种活动' : '等待首次同步'}</span>
        )}
      </div>
      {at > 0 && (
        <small className="wallet-activity-updated">上次同步 {new Date(at).toLocaleString('zh-CN')}</small>
      )}
    </section>
  )
}
