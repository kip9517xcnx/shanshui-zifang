import { Icon, type IconName } from '../icons'
import type { Asset, Network } from './useWallet'
import eth from './logos/ethereum.svg'
import base from './logos/base.svg'
import bsc from './logos/bsc.svg'
import polygon from './logos/polygon.svg'
import tron from './logos/tron.svg'
import tether from './logos/usdt.svg'
import usdt0 from './logos/usdt0.svg'
import usdc from './logos/usdc.svg'

const logos = { eth, base, bsc, polygon, tron, tether, usdt0, usdc }
type Brand = keyof typeof logos
const networkMarks: Partial<Record<string, Brand>> = {
  ethereum: 'eth', sepolia: 'eth', base: 'base', 'base-sepolia': 'base',
  bsc: 'bsc', polygon: 'polygon', tron: 'tron', nile: 'tron',
}
const tokenMarks: Partial<Record<string, Brand>> = { USDT: 'tether', USDT0: 'usdt0', USDC: 'usdc' }

function brandFor(network?: Network, asset?: Asset) {
  // The wallet catalog sets Source only for a known contract on its own network.
  if (asset?.Contract) return asset.Source ? tokenMarks[asset.Symbol] : undefined
  const chain = network && networkMarks[network.ID]
  return asset && chain === 'base' ? 'eth' : chain
}

export function WalletMark({
  network,
  asset,
  icon = 'wallet',
}: {
  network?: Network
  asset?: Asset
  icon?: IconName
}) {
  const brand = brandFor(network, asset)
  const fallback = asset?.Contract ? 'coin' : network ? 'globe' : icon
  return (
    <span className="wallet-mark" data-mark={brand || fallback} aria-hidden="true">
      {brand ? <img src={logos[brand]} alt="" draggable={false} /> : <Icon name={fallback} size={18} />}
    </span>
  )
}
