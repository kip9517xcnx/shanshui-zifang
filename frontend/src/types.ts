export type PageKey = 'servers' | 'proxies' | 'tor' | 'routes' | 'forwards' | 'wallet' | 'browsers' | 'logs' | 'settings'

export type AuthType = 'key' | 'password'

export type RuntimeStatus = 'connected' | 'connecting' | 'retrying' | 'waiting' | 'failed' | 'stopped' | 'idle'

export interface Reference {
  kind: string
  id: string
  name?: string
}

export interface ServerView {
  id: string
  name: string
  host: string
  port: number
  user: string
  authType: AuthType | string
  keyPath?: string
  upstreamRouteId?: string
  hasPassword?: boolean
  hasKey?: boolean
  fingerprint?: string
  status: RuntimeStatus | string
  error?: string
  autoConnect: boolean
  ownSession: boolean
  connectedAt?: number
  hasConnected?: boolean
  retryAt?: number
  retryCount?: number
  activeSessions?: number
  usedBy?: Reference[]
  legacyTunnelId?: string
}

export interface RouteProxyView {
  id: string
  name: string
  type: string
  host: string
  port: number
  username?: string
  upstreamRouteId?: string
  hasPassword?: boolean
  usedBy?: Reference[]
}

export const hopKindLabel = { server: '服务器', proxy: '代理', tor: '网络' }

export interface RouteHop {
  kind: keyof typeof hopKindLabel
  id: string
}

export interface ExpandedHop {
  kind: RouteHop['kind']
  id: string
  name: string
  address?: string
  originRouteId?: string
  depth: number
  inserted: boolean
  index: number
}

export interface RouteView {
  id: string
  name: string
  hops: RouteHop[]
  expanded?: ExpandedHop[]
  warnings?: string[]
  usedBy?: Reference[]
  error?: string
}

export interface ForwardView {
  id: string
  name?: string
  serverId: string
  serverName?: string
  localPort: number
  remoteHost: string
  remotePort: number
  autoStart: boolean
  running: boolean
  error?: string
  routeState?: string
  routeError?: string
  routeRetryCount?: number
  routeRetryAt?: number
  routeHasConnected?: boolean
  bytesIn?: number
  bytesOut?: number
  origin?: string
}

export interface Site {
  id: string
  name: string
  tunnelId?: string
  browserId?: string
  url: string
  keepLogin: boolean
  loginMode?: 'inherit' | 'persist' | 'ephemeral'
  allowHosts?: string[]
  allowedPermissions?: string[]
  allowWebRTC?: boolean
  tunnelStatus?: string
}

export interface BrowserAddSiteRequest {
  browserId: string
  url: string
  title: string
}

export type BrowserSessionRestoreMode = 'ask' | 'always' | 'never'

export interface BrowserSavePayload {
  id: string
  name: string
  routeId: string
  timeZone: string
  disableDomainWhitelist: boolean
  restoreTemporaryTabs: boolean
  sessionRestoreMode: BrowserSessionRestoreMode
}

export interface BrowserView {
  fixedLocal?: boolean
  iconColor?: string
  iconLabel?: string
  torBootstrap?: number
  id: string
  name: string
  routeId?: string
  routeName?: string
  localOnly: boolean
  hostKey?: string
  status: RuntimeStatus | string
  error?: string
  sites?: Site[]
  whitelist?: string[]
  disableDomainWhitelist?: boolean
  timeZone?: string
  restoreTemporaryTabs?: boolean
  sessionRestoreMode?: BrowserSessionRestoreMode
  legacyTunnelId?: string
}

export type TestOutcome = { ok: boolean; steps: HopResult[]; error?: string; cancelled?: boolean }

export interface HopResult {
  step: number
  kind: string
  entityId: string
  name: string
  address?: string
  originRouteId?: string
  depth?: number
  inserted?: boolean
  ok: boolean
  error?: string
  durationMs: number
  exitUnverified?: boolean
}

export interface ProfileBackup {
  portable: boolean
  name: string
  size: number
  modified: string
}

export interface BrowserPassword {
  id: string
  origin: string
  host: string
  username: string
  lastUsed: string
  siteName?: string
}

export interface LogLine {
  id: string
  time: string
  level: 'INFO' | 'WARN' | 'ERROR'
  source: string
  text: string
}

export interface HostKeyPrompt {
  address: string
  fingerprint: string
  serverIds?: string[]
  createdAt?: number
}

export interface RoutePreview {
  expanded?: ExpandedHop[]
  warnings?: string[]
  error?: string
}

export interface MigrationReport {
  migrated: boolean
  profiles: number
  servers: number
  proxies: number
  routes: number
  forwards: number
  browsers: number
  warnings?: string[]
}
