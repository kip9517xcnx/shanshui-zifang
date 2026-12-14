import { useState } from 'react'
import { createPortal } from 'react-dom'
import { DetailRows } from '../components/DesktopWorkspace'
import { Modal } from '../components/Modal'
import type { TronResources } from './useWallet'

export const units = (value: number) => value.toLocaleString('zh-CN')

type ResourceName = '能量' | '带宽'

function ResourceMeter({ label, available, limit, onOpen }: {
  label: ResourceName
  available?: number
  limit?: number
  onOpen: () => void
}) {
  const percent = available !== undefined && limit ? Math.round(available / limit * 100) : undefined
  const detail = available === undefined ? '尚未同步' : `可用 ${units(available)}` + (limit ? ` / ${units(limit)}` : '')
  return (
    <button type="button" className="wallet-resource-meter" aria-label={`${label}，${detail}`} title={`${label} · ${detail}`} disabled={available === undefined} onClick={onOpen}>
      <span className="wallet-resource-dial" aria-hidden="true">
        <svg viewBox="0 0 48 48" focusable="false">
          <circle cx="24" cy="24" r="20.5" />
          {percent !== undefined && percent > 0 && (
            <circle className="wallet-resource-arc" cx="24" cy="24" r="20.5" pathLength="100" strokeDasharray={`${percent} 100`} transform="rotate(-90 24 24)" />
          )}
        </svg>
        <span>{percent === undefined ? '—' : <>{percent}<small>%</small></>}</span>
      </span>
      <span className="wallet-resource-value">{label}：<b>{available === undefined ? '—' : units(available)}</b></span>
    </button>
  )
}

export function TronResourceMeters({ resources }: { resources?: TronResources }) {
  const [open, setOpen] = useState<ResourceName | null>(null)
  const bandwidth = resources && resources.FreeBandwidth + resources.StakedBandwidth
  const bandwidthLimit = resources && (resources.FreeBandwidthLimit || 0) + (resources.StakedBandwidthLimit || 0)
  const bandwidthDetail = (available: number, limit?: number) =>
    bandwidthLimit ? `${units(available)} / ${units(limit || 0)}` : units(available)
  return (
    <div className="wallet-resource-meters" role="group" aria-label="波场可用资源">
      <ResourceMeter label="能量" available={resources?.Energy} limit={resources?.EnergyLimit} onOpen={() => setOpen('能量')} />
      <ResourceMeter label="带宽" available={bandwidth} limit={bandwidthLimit} onOpen={() => setOpen('带宽')} />
      {open && resources && createPortal(
        <Modal title={`${open}明细`} width={320} onClose={() => setOpen(null)}>
          <DetailRows rows={[
            ...(open === '能量'
              ? [{ label: '可用能量', value: units(resources.Energy) }, { label: '总额度', value: units(resources.EnergyLimit) }]
              : [
                { label: '免费带宽', value: bandwidthDetail(resources.FreeBandwidth, resources.FreeBandwidthLimit) },
                { label: '质押或委托', value: bandwidthDetail(resources.StakedBandwidth, resources.StakedBandwidthLimit) },
              ]),
            { label: '资源同步', value: new Date(resources.At).toLocaleString('zh-CN') },
          ]} />
        </Modal>, document.body,
      )}
    </div>
  )
}
