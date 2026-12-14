import { DetailRows, DetailSection } from '../components/DesktopWorkspace'
import type { Reading } from './useServerResources'

export const percent = (n?: number) => n === undefined ? '—' : `${Math.round(n)}%`
export const memoryPercent = (r?: Reading) => r?.memory ? percent(100 * r.memory.used / r.memory.total) : '—'
function bytes(n: number) {
  const units = ['B', 'KiB', 'MiB', 'GiB', 'TiB', 'PiB']
  let i = 0
  while (n >= 1024 && i < units.length - 1) { n /= 1024; i++ }
  return `${Number(n.toFixed(i === 0 ? 0 : 1))} ${units[i]}`
}

export function ServerResourceDetails({ reading }: { reading?: Reading }) {
  const memory = reading?.memory, disk = reading?.disk
  return <DetailSection title="系统资源"><DetailRows rows={[
    { label: 'CPU 使用率', value: percent(reading?.cpu) },
    { label: '内存', value: memory ? `${bytes(memory.used)} / ${bytes(memory.total)}` : '—' },
    { label: '最忙磁盘', value: disk ? `${disk.name} · ${percent(disk.busy)}` : '—' },
    { label: '读 / 写', value: disk ? `${bytes(disk.read)}/s · ${bytes(disk.write)}/s` : '—' },
    { label: '系统盘可用', value: reading?.rootFree === undefined ? '—' : bytes(reading.rootFree) },
  ]} /></DetailSection>
}
