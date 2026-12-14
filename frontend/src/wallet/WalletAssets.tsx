import { WalletMark } from './WalletMark'
import { assetKey, shortContract, type Asset, type Network, type USDEstimate, type WalletView } from './useWallet'

const wholeDollars = new Intl.NumberFormat('en-US')

function dollarLabel(estimate: USDEstimate) {
  if (estimate.UnderCent) return '< $0.01'
  const [whole, cents] = estimate.USD.split('.')
  return `≈ $${wholeDollars.format(BigInt(whole))}.${cents}`
}

export function WalletAssets({
  network,
  snapshot,
  estimates,
  selected,
  onSelect,
}: {
  network: Network
  snapshot: WalletView['Snapshot']
  estimates: WalletView['Estimates']
  selected: Asset
  onSelect: (key: string) => void
}) {
  return (
    <table className="desktop-table wallet-assets" aria-label="资产列表">
      <thead>
        <tr>
          <th scope="col">资产</th>
          <th scope="col">余额</th>
        </tr>
      </thead>
      <tbody>
        {network.Assets.map((a) => {
          const key = assetKey(a),
            balance = snapshot.Balances?.[key],
            estimate = estimates?.[key],
            imported = !!a.Contract && !a.Source
          const sameTicker = network.Assets.some((other) => assetKey(other) !== key && other.Symbol === a.Symbol)
          const origin = a.Contract ? a.Source || '用户导入' : '网络原生币'
          const description =
            origin + (a.Contract && (imported || sameTicker) ? ' · ' + shortContract(a.Contract) : '')
          return (
            <tr key={key} data-selected={assetKey(selected) === key} onClick={() => onSelect(key)}>
              <td>
                <button
                  className="desktop-row-button wallet-asset-row"
                  type="button"
                  aria-label={a.Symbol + (sameTicker ? ' · ' + description : '')}
                  aria-pressed={assetKey(selected) === key}
                >
                  <WalletMark network={network} asset={a} />
                  <span>
                    <strong>{a.Symbol}</strong>
                    <small title={description}>{description}</small>
                  </span>
                </button>
              </td>
              <td className="wallet-balance" data-known={!!balance}>
                <span title={balance?.Value}>{balance?.Value ?? '尚未同步'}</span>
                <small
                  title={estimate ? `1 ${a.Symbol} ≈ ${estimate.AssetUSDT} USDT · 1 USDT ≈ $${estimate.USDTUSD}\n行情时间 ${new Date(estimate.At).toLocaleString('zh-CN')}` : '暂无美元估值'}
                >
                  {balance && estimate ? dollarLabel(estimate) : '—'}
                </small>
              </td>
            </tr>
          )
        })}
      </tbody>
    </table>
  )
}
