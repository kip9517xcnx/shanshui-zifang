import type { RouteView } from '../types'

type HopStatus = {
  index: number
  kind: string
  name: string
  state: string
  error?: string
  bootstrap?: number
  bootstrapDetail?: string
  connectedAt?: number
}

export type SessionStatus = {
  sessionKey: string
  routeId: string
  state: string
  error?: string
  retryAt?: number
  retryCount?: number
  hasConnected?: boolean
  hops: HopStatus[]
}

export type TorSession = { key: string; status: SessionStatus; hop: HopStatus }

export function includesTor(route: RouteView) {
  return route.expanded?.some(hop => hop.kind === 'tor') || route.hops?.some(hop => hop.kind === 'tor')
}

export function torSessionState({ status, hop }: TorSession, stale: boolean) {
  if (stale) return { text: '状态待更新', style: 'waiting' }
  if (status.state === 'stopped') return { text: '已停止', style: 'stopped' }
  if (status.state === 'waiting-hostkey') return { text: '等待确认', style: 'waiting' }
  if (hop.state === 'failed') return { text: 'Tor 连接失败', style: 'failed' }
  if (status.state === 'failed') return { text: hop.state === 'ready' ? '链路失败' : '上游连接失败', style: 'failed' }
  if (status.state === 'degraded' || hop.state === 'degraded') return { text: '链路异常', style: 'failed' }
  if (status.state === 'retrying') return { text: status.hasConnected ? '等待重连' : '等待重试', style: 'retrying' }
  if (hop.state === 'connecting') {
    const label = status.hasConnected ? '重连中' : '连接中'
    return { text: hop.bootstrap === undefined ? label : `${label} ${hop.bootstrap}%`, style: 'connecting' }
  }
  if (hop.state !== 'ready') return { text: '等待上游', style: 'connecting' }
  if (status.state !== 'ready') return { text: '链路连接中', style: 'connecting' }
  return { text: '已连接', style: 'connected' }
}

export function torSessionDetails(session: TorSession, stale: boolean) {
  const { status, hop } = session
  const live = !stale && status.state !== 'stopped'
  const torReady = live && hop.state === 'ready'
  const error = live ? hop.error || status.error : undefined
  const phase = live && !torReady && hop.bootstrapDetail && !error?.includes(hop.bootstrapDetail)
    ? hop.bootstrapDetail : undefined
  return {
    ...torSessionState(session, stale),
    error, phase,
    // A different owner, hop or connection must start with an empty circuit list.
    circuitKey: torReady ? `${session.key}/${hop.connectedAt ?? ''}` : undefined,
    retryAt: live && status.state === 'retrying' ? status.retryAt : undefined,
  }
}
