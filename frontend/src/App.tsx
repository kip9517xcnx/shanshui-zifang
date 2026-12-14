import type { WalletNotification, WalletTarget } from './wallet/useWallet'
import { useCallback, useEffect, useRef, useState } from 'react'
import { Events, JSONStream } from '@wailsio/runtime'
import { TitleBar } from './components/TitleBar'
import { Sidebar } from './components/Sidebar'
import { StatusBar } from './components/StatusBar'
import { ToastStack, NoticeContext, useToasts } from './components/Toast'
import { Modal } from './components/Modal'
import { ComponentRuntimeDialog } from './components/ComponentRuntimeDialog'
import { useComponentRuntime } from './hooks/useComponentRuntime'
import { useBrowserWindows } from './hooks/useBrowserWindows'
import { ConfirmDialog } from './components/ConfirmDialog'
import { PasswordModal } from './components/PasswordModal'
import { useModalFocusTrap } from './components/useModalFocusTrap'
import { ServersPage } from './pages/ServersPage'
import { ProxiesPage } from './pages/ProxiesPage'
import { RoutesPage } from './pages/RoutesPage'
import { WalletPage } from './wallet/WalletPage'
import { TorPage } from './pages/TorPage'
import { ForwardsPage } from './pages/ForwardsPage'
import { BrowsersPage } from './pages/BrowsersPage'
import { LogsPage } from './pages/LogsPage'
import { SettingsPage } from './pages/SettingsPage'
import { savedTheme, useWindowTheme, type ThemePreference } from './lib/theme'
import { newRequestId, requestWithAck } from './lib/requests'
import type {
  BrowserAddSiteRequest,
  BrowserSavePayload,
  BrowserView,
  ForwardView,
  HostKeyPrompt,
  TestOutcome,
  LogLine,
  MigrationReport,
  PageKey,
  ProfileBackup,
  RouteHop,
  RoutePreview,
  RouteProxyView,
  RouteView,
  ServerView,
} from './types'
import type { ServerSavePayload } from './components/ServerDialog'
import type { ProxySavePayload } from './components/ProxyDialog'
import type { ForwardSavePayload } from './components/ForwardDialog'

type AppSettingsState = {
  autoConnectOnLaunch: boolean
  launchAtLogin: boolean
  defaultKeepLogin: boolean
  closeToTray: boolean
  keepAliveSeconds: number
}

export default function App() {
  const browserRuntime = useComponentRuntime('browser')
  const torRuntime = useComponentRuntime('tor')
  const [page, setPage] = useState<PageKey>('servers')
  const [walletTarget, setWalletTarget] = useState<WalletTarget | null>(null)
  const clearWalletTarget = useCallback(() => setWalletTarget(null), [])
  const [routeSelection, setRouteSelection] = useState<string | null>(null)
  const [servers, setServers] = useState<ServerView[]>([])
  const [proxies, setProxies] = useState<RouteProxyView[]>([])
  const [routes, setRoutes] = useState<RouteView[]>([])
  const [nodeRevisions, setNodeRevisions] = useState<ReadonlyMap<string, number>>(() => new Map())
  const [forwards, setForwards] = useState<ForwardView[]>([])
  const [browsers, setBrowsers] = useState<BrowserView[]>([])
  const [browserSelection, setBrowserSelection] = useState<string | null>(null)
  const { windows, pending, launchTimes, launch } = useBrowserWindows()
  const [listsLoaded, setListsLoaded] = useState({
    servers: false,
    proxies: false,
    routes: false,
    forwards: false,
    browsers: false,
    backups: false,
    logs: false,
  })
  const [settings, setSettings] = useState<AppSettingsState>({
    autoConnectOnLaunch: true,
    launchAtLogin: false,
    defaultKeepLogin: true,
    closeToTray: true,
    keepAliveSeconds: 30,
  })
  const [settingsSaving, setSettingsSaving] = useState(false)
  const settingsRef = useRef(settings)
  const settingsSaveSeq = useRef(0)
  const [profileBackups, setProfileBackups] = useState<ProfileBackup[]>([])
  const [logs, setLogs] = useState<LogLine[]>([])
  const [theme, setTheme] = useState<ThemePreference>(savedTheme)
  const [dataDir, setDataDir] = useState('…/data')
  const [appVersion, setAppVersion] = useState('')
  const [runtimeVersion, setRuntimeVersion] = useState('')
  const [runtimeInstalled, setRuntimeInstalled] = useState(false)

  const [startupLocked, setStartupLocked] = useState(false)
  const [startupPassword, setStartupPassword] = useState('')

  const [startupRecoverMode, setStartupRecoverMode] = useState(false)
  const [startupRecoveryKey, setStartupRecoveryKey] = useState('')
  const [startupNewPassword, setStartupNewPassword] = useState('')
  const [startupBusy, setStartupBusy] = useState(false)
  const [recoveryKeyToSave, setRecoveryKeyToSave] = useState('')
  const [recoverySaveConfirmed, setRecoverySaveConfirmed] = useState(false)
  const [browserCreateRequest, setBrowserCreateRequest] = useState(false)
  const clearBrowserCreateRequest = useCallback(() => setBrowserCreateRequest(false), [])
  const [addSiteRequest, setAddSiteRequest] = useState<BrowserAddSiteRequest | null>(null)
  const clearAddSiteRequest = useCallback(() => setAddSiteRequest(null), [])
  const startupLockTrap = useModalFocusTrap<HTMLDivElement>(() => {}, startupLocked)
  const recoveryKeyTrap = useModalFocusTrap<HTMLDivElement>(() => {}, Boolean(recoveryKeyToSave))

  useEffect(() => {
    const onKeyDown = (event: KeyboardEvent) => {
      if (!event.ctrlKey || !event.shiftKey || event.key.toLowerCase() !== 'n') return
      const target = event.target as HTMLElement | null
      if (target && target.closest('input, textarea, select, [contenteditable="true"]')) return
      if (document.querySelector('.modal-overlay')) return
      event.preventDefault()
      setPage('browsers')
      setBrowserCreateRequest(true)
    }
    window.addEventListener('keydown', onKeyDown)
    return () => window.removeEventListener('keydown', onKeyDown)
  }, [])

  const [passwordModal, setPasswordModal] = useState<{ browserId: string; browserName: string } | null>(null)

  const [hostKeys, setHostKeys] = useState<HostKeyPrompt[]>([])
  const [migrationReport, setMigrationReport] = useState<MigrationReport | null>(null)
  const [quitPrompt, setQuitPrompt] = useState<{ message: string } | null>(null)
  const { toasts, showToast, closeToast } = useToasts()
  useEffect(() => {
    const listen = (event: Event) => {
      const n = (event as CustomEvent<WalletNotification>).detail
      if (!n) return
      const open = () => {
        setWalletTarget({ ID: n.Wallet, Number: n.Number, Network: n.Network, Asset: n.Asset, Hash: n.Hash, Event: n.Event || '', Kind: n.Kind || '' })
        setPage('wallet')
      }
      if (n.Action === 'open') { open(); return }
      if (n.Action === 'refresh') {
        const tone = n.RefreshState === 'complete' ? 'success' : n.RefreshState === 'failed' ? 'error' : 'info'
        showToast(n.Message, tone, { dismiss: n.RefreshState === 'partial' || tone === 'error' ? 'click' : 'auto', key: ['wallet-refresh', n.Wallet, n.Network, n.Number].join('/') })
        return
      }
      showToast(n.Message, 'info', { title: [n.WalletName, n.AccountName], dismiss: 'click', action: open, key: [n.Wallet, n.Number, n.Network, n.Asset, n.Hash, n.Event, n.Kind].join('/') })
    }
    window.addEventListener('shanshui-wallet-notice', listen)
    return () => window.removeEventListener('shanshui-wallet-notice', listen)
  }, [showToast])


  useEffect(() => {
    const openFromTray = (payload: { browserId: string; url?: string; siteName?: string; siteId?: string }, needsTor = false) => {
      return launch(payload.browserId, JSON.stringify([payload.siteId, payload.url, payload.siteName]), async active => {
        if (needsTor && !await torRuntime.ensureReady()) return
        if (!active() || !await browserRuntime.ensureReady() || !active()) return
        await request('browser:open', payload, 'browser:opened', 'browser:open-error', newRequestId(), 120000)
      })
    }
    const failed = (error: unknown) => showToast(error instanceof Error ? error.message : '启动失败', 'error')
    const offBrowser = Events.On('browser:tray-open', (event: any) => {
      if (event.data?.request) void openFromTray(event.data.request).catch(failed)
    })
    const offTor = Events.On('tor:tray-action', (event: any) => {
      const data = event.data
      void (async () => {
        if (data?.action === 'browser') await openFromTray(data.request, true)
        else if (data?.action === 'forward' && await torRuntime.ensureReady()) {
          await request('forward:start', { id: data.id }, 'forward:started', 'forward:error', newRequestId())
        }
      })().catch(failed)
    })
    return () => { offBrowser(); offTor() }
  }, [torRuntime.ensureReady, browserRuntime.ensureReady, launch, showToast])

  useWindowTheme(theme)

  useEffect(() => {
    settingsRef.current = settings
  }, [settings])

  useEffect(() => {
    const offEnv = Events.On('app:env', (event: any) => {
      const dir = event?.data?.dataDir
      if (typeof dir === 'string' && dir.length > 0) setDataDir(dir)
      if (typeof event?.data?.runtimeVersion === 'string') setRuntimeVersion(event.data.runtimeVersion)
      if (typeof event?.data?.version === 'string') setAppVersion(event.data.version)
      if (typeof event?.data?.runtimeInstalled === 'boolean') setRuntimeInstalled(event.data.runtimeInstalled)
    })
    const offServers = Events.On('server:list', (event: any) => {
      setServers(Array.isArray(event?.data) ? event.data : [])
      setListsLoaded((previous) => ({ ...previous, servers: true }))
    })
    const offProxies = Events.On('routeproxy:list', (event: any) => {
      setProxies(Array.isArray(event?.data) ? event.data : [])
      setListsLoaded((previous) => ({ ...previous, proxies: true }))
    })
    // A credential-only save leaves every public field unchanged. Keep an in-memory
    // revision per node so a completed or pending test can be invalidated by ID.
    const nodeSaved = (kind: 'server' | 'proxy') => ({ data }: { data: { id?: string } }) => {
      if (!data?.id) return
      const key = `${kind}:${data.id}`
      setNodeRevisions(current => new Map(current).set(key, (current.get(key) ?? 0) + 1))
    }
    const offServerSaved = Events.On('server:saved', nodeSaved('server'))
    const offProxySaved = Events.On('routeproxy:saved', nodeSaved('proxy'))
    const offRoutes = Events.On('route:list', (event: any) => {
      setRoutes(Array.isArray(event?.data) ? event.data : [])
      setListsLoaded((previous) => ({ ...previous, routes: true }))
    })
    const offForwards = Events.On('forward:list', (event: any) => {
      setForwards(Array.isArray(event?.data) ? event.data : [])
      setListsLoaded((previous) => ({ ...previous, forwards: true }))
    })
    const offBrowsers = Events.On('browser:list', (event: any) => {
      setBrowsers(Array.isArray(event?.data) ? event.data : [])
      setListsLoaded((previous) => ({ ...previous, browsers: true }))
    })
    const offAddSiteRequest = Events.On('browser:add-site-request', (event: any) => {
      const { browserId, url, title } = event.data ?? {}
      if (typeof browserId !== 'string' || !browserId || typeof url !== 'string' || !url) return
      if (document.querySelector('[role="dialog"][aria-modal="true"]')) {
        showToast('请先完成当前对话框，再按 Ctrl+D 添加站点', 'info')
        return
      }
      setAddSiteRequest({ browserId, url, title: typeof title === 'string' ? title : '' })
      setPage('browsers')
    })
    const offBrowserRouteStatus = Events.On('browser:route-status', (event: any) => {
      const data = event?.data
      if (!data?.browserId || typeof data.status !== 'string') return
      const status = data.status
      const tor = Array.isArray(data.hops) ? data.hops.find((hop: any) => hop.kind === 'tor' && hop.state === 'connecting' && typeof hop.bootstrap === 'number') : undefined
      setBrowsers((previous) =>
        previous.map((browser) =>
          browser.id === data.browserId ? { ...browser, status, error: data.error ?? '', torBootstrap: tor?.bootstrap } : browser,
        ),
      )
    })
    const offHostKey = Events.On('server:hostkey', (event: any) => {
      const data = event?.data
      if (!data?.address || !data?.fingerprint) return
      setHostKeys((previous) => {
        if (previous.some((item) => item.address === data.address && item.fingerprint === data.fingerprint)) {
          return previous
        }
        return [...previous, {
          address: String(data.address),
          fingerprint: String(data.fingerprint),
          serverIds: Array.isArray(data.serverIds) ? data.serverIds.map(String) : [],
          createdAt: Number(data.createdAt) || undefined,
        }]
      })
    })
    const offHostKeyResolved = Events.On('server:hostkey-resolved', (event: any) => {
      const address = event?.data?.address
      if (typeof address === 'string') {
        setHostKeys((previous) => previous.filter((item) => item.address !== address))
      }
    })
    const offBrowserError = Events.On('browser:error', (event: any) => {
      const message = typeof event?.data?.message === 'string' ? event.data.message : '浏览器操作失败'
      showToast(message, 'error')
    })
    const offForwardError = Events.On('forward:error', (event: any) => {
      const message = typeof event?.data?.message === 'string' ? event.data.message : '转发操作失败'
      showToast(message, 'error')
    })
    const offSiteError = Events.On('site:error', (event: any) => {
      const message = typeof event?.data?.message === 'string' ? event.data.message : '站点操作失败'
      showToast(message, 'error')
    })
    const offHostKeyError = Events.On('server:hostkey-error', (event: any) => {
      const message = typeof event?.data?.message === 'string' ? event.data.message : '主机密钥操作失败'
      showToast(message, 'error')
    })
    const offMigration = Events.On('migration:report', (event: any) => {
      if (event?.data?.migrated) setMigrationReport(event.data as MigrationReport)
    })
    const offStopAll = Events.On('ui:stop-all', () => {
      showToast('已停止全部服务器、浏览器链路和转发')
    })
    const offProfileBackups = Events.On('profile:backups', (event: any) => {
      const rows = Array.isArray(event?.data) ? event.data : []
      setProfileBackups(rows.map((row: any) => ({
        name: String(row.name ?? ''),
        size: Number(row.size) || 0,
        modified: String(row.modified ?? ''),
        portable: row.portable === true,
      })))
      setListsLoaded((previous) => ({ ...previous, backups: true }))
    })
    const offSettingsData = Events.On('settings:data', (event: any) => {
      if (!event?.data) return
      const nextSettings = {
        autoConnectOnLaunch: Boolean(event.data.autoConnectOnLaunch),
        launchAtLogin: Boolean(event.data.launchAtLogin),
        defaultKeepLogin: event.data.defaultKeepLogin === undefined ? true : Boolean(event.data.defaultKeepLogin),
        closeToTray: event.data.closeToTray === undefined ? true : Boolean(event.data.closeToTray),
        keepAliveSeconds: typeof event.data.keepAliveSeconds === 'number' ? event.data.keepAliveSeconds : 30,
      }
      setSettings(nextSettings)
      const backendTheme = event.data.theme
      if (backendTheme === 'system' || backendTheme === 'light' || backendTheme === 'dark') {
        setTheme(backendTheme)
        try { window.localStorage.setItem('shanshui.theme', backendTheme) } catch {}
      }
    })
    const offSettingsSaved = Events.On('settings:saved', (event: any) => {
      showToast(typeof event?.data?.message === 'string' ? event.data.message : '设置已保存', event?.data?.warning ? 'error' : 'success')
    })
    const offSettingsError = Events.On('settings:error', (event: any) => {
      showToast(typeof event?.data?.message === 'string' ? event.data.message : '设置保存失败', 'error')
    })
    const offVaultAuthFailed = Events.On('vault:auth-failed', (event: any) => {
      const message = typeof event?.data?.message === 'string' ? event.data.message : '主密码错误'
      showToast(message, 'error')
      setStartupBusy(false)
    })
    const offAppLocked = Events.On('app:locked', () => {
      setStartupLocked(true)
      setPasswordModal(null)

      setStartupBusy(false)
    })
    const offAppUnlocked = Events.On('app:unlocked', () => {
      setStartupLocked(false)
      setStartupPassword('')

      setStartupBusy(false)
    })
    const offAppLockError = Events.On('app:lock-error', (event: any) => {
      showToast(typeof event?.data?.message === 'string' ? event.data.message : '无法解锁加密数据','error')
      setStartupBusy(false)
    })
    const offRecoverError = Events.On('app:recover-error', (event: any) => {
      showToast(typeof event?.data?.message === 'string' ? event.data.message : '恢复密钥无效或文件损坏','error')
      setStartupBusy(false)
    })
    const offPortableRecovered = Events.On('portable:recovered', (event: any) => {
      const key = typeof event?.data?.recoveryKey === 'string' ? event.data.recoveryKey : ''
      setStartupLocked(false)
      setStartupRecoverMode(false)
      setStartupRecoveryKey('')
      setStartupNewPassword('')

      setStartupBusy(false)
      setRecoveryKeyToSave(key)
      setRecoverySaveConfirmed(false)
    })
    const offTrayHint = Events.On('app:tray-hint', (event: any) => {
      showToast(typeof event?.data?.message === 'string' ? event.data.message : '山水·子房已最小化到托盘')
    })
    const offQuitRequest = Events.On('app:quit-request', (event: any) => {
      const message = typeof event?.data?.message === 'string' ? event.data.message : '确定退出山水·子房？'
      setQuitPrompt((previous) => previous ?? { message })
    })
    const logLine = (row: any): LogLine => ({
      id: `${Date.now()}-${Math.random().toString(36).slice(2)}`,
      time: typeof row?.time === 'string' ? row.time : new Date().toLocaleTimeString('zh-CN', { hour12: false }),
      level: row?.level === 'WARN' || row?.level === 'ERROR' ? row.level : 'INFO',
      source: typeof row?.source === 'string' ? row.source : 'app',
      text: typeof row?.text === 'string' ? row.text : String(row ?? ''),
    })
    const offLogsList = Events.On('logs:list', (event: any) => {
      setLogs((Array.isArray(event?.data) ? event.data : []).map(logLine))
      setListsLoaded((previous) => ({ ...previous, logs: true }))
    })
    const offAppLog = Events.On('app:log', (event: any) => {
      if (event?.data) setLogs((previous) => [...previous, logLine(event.data)].slice(-500))
    })
    const offLogsExported = Events.On('logs:exported', (event: any) => {
      const path = typeof event?.data?.path === 'string' ? event.data.path : ''
      showToast(path ? `日志已导出：${path}` : '日志已导出', 'success')
    })
    const offLogsExportError = Events.On('logs:export-error', (event: any) => {
      showToast(typeof event?.data?.message === 'string' ? event.data.message : '日志导出失败', 'error')
    })

    // ui:ready publishes all five runtime lists together. Each legacy list
    // request would ask the backend to rebuild that entire snapshot again.
    for (const request of ['ui:ready', 'profile:backups-request', 'logs:list-request', 'settings:request']) {
      Events.Emit(request, {}).catch(() => {})
    }
    return () => {
      offEnv(); offServers(); offProxies(); offRoutes(); offForwards(); offBrowsers(); offAddSiteRequest()
      offServerSaved(); offProxySaved()
      offBrowserRouteStatus(); offHostKey(); offHostKeyResolved(); offBrowserError()
      offForwardError(); offSiteError(); offHostKeyError(); offMigration(); offStopAll(); offProfileBackups()
      offSettingsData(); offSettingsSaved(); offSettingsError(); offVaultAuthFailed()
      offAppLocked(); offAppUnlocked(); offAppLockError(); offRecoverError(); offPortableRecovered()
      offTrayHint(); offLogsList(); offAppLog(); offLogsExported(); offLogsExportError(); offQuitRequest()
    }
  }, [showToast])

  const request = useCallback(async <T,>(name: string, payload: any, success: string, error: string, requestId: string, timeoutMs = 20000): Promise<T> => {
    return requestWithAck<T>({
      request: name,
      payload: { ...payload, requestId },
      successEvent: success,
      errorEvent: error,
      match: (data) => data?.requestId === requestId,
      timeoutMs,
    })
  }, [])

  const saveServer = async (payload: ServerSavePayload) => {
    const requestId = newRequestId()
    const result = await request<{ id?: string }>('server:save', payload, 'server:saved', 'server:save-error', requestId)
    showToast('服务器已保存', 'success')
    return result?.id
  }
  const deleteServer = async (id: string) => {
    const requestId = newRequestId()
    await request('server:delete', { id }, 'server:deleted', 'server:delete-error', requestId)
    showToast('服务器已删除', 'success')
  }
  const ensureRouteReady = (id?: string) => {
    const route = routes.find((item) => item.id === id)
    return route?.expanded?.some((hop) => hop.kind === 'tor') ? torRuntime.ensureReady() : Promise.resolve(true)
  }
  const ensureServerReady = (id?: string) => ensureRouteReady(servers.find((s) => s.id === id)?.upstreamRouteId)
  const cancelledTest: TestOutcome = { ok: false, steps: [], cancelled: true }

  const connectServer = async (id: string) => {
    if (!await ensureServerReady(id)) return
    const requestId = newRequestId()
    try {
      await request('server:connect', { id }, 'server:connected', 'server:connect-error', requestId)
      showToast('正在连接服务器')
    } catch (error) {
      showToast(error instanceof Error ? error.message : '连接服务器失败', 'error')
    }
  }
  const openTerminal = async (id: string) => {
    if (!await ensureServerReady(id)) return
    try {
      await request('terminal:open', { id }, 'terminal:opened', 'terminal:open-error', newRequestId())
    } catch (error) {
      showToast(error instanceof Error ? error.message : '打开终端失败', 'error')
    }
  }
  const stopServer = async (id: string) => {
    const requestId = newRequestId()
    try {
      await request('server:stop', { id }, 'server:stopped', 'server:stop-error', requestId)
      showToast('服务器已停止')
    } catch (error) {
      showToast(error instanceof Error ? error.message : '停止服务器失败', 'error')
    }
  }
  const testServer = async (id: string): Promise<TestOutcome> => {
    if (!await ensureServerReady(id)) return cancelledTest
    const requestId = newRequestId()
    return request<TestOutcome>('server:test', { id }, 'server:test-result', 'server:test-error', requestId, 190000)
  }
  const testServerDraft = async (payload: ServerSavePayload) => {
    if (!await ensureRouteReady(payload.upstreamRouteId)) return cancelledTest
    return request<TestOutcome>('server:test-draft', payload, 'server:test-result', 'server:test-error', newRequestId(), 190000)
  }

  const resetHostKey = async (address: string) => {
    await requestWithAck({
      request: 'server:reset-hostkey',
      payload: { address },
      successEvent: 'server:hostkey-reset',
      errorEvent: 'server:hostkey-error',
      match: (data) => data?.address === address,
    })
    showToast('已重置主机指纹')
  }

  const saveProxy = async (payload: ProxySavePayload) => {
    const requestId = newRequestId()
    const result = await request<{ id?: string }>('routeproxy:save', payload, 'routeproxy:saved', 'routeproxy:save-error', requestId)
    showToast('代理已保存', 'success')
    return result?.id
  }
  const deleteProxy = async (id: string) => {
    const requestId = newRequestId()
    await request('routeproxy:delete', { id }, 'routeproxy:deleted', 'routeproxy:delete-error', requestId)
    showToast('代理已删除', 'success')
  }
  const testProxy = async (id: string): Promise<TestOutcome> => {
    if (!await ensureRouteReady(proxies.find((p) => p.id === id)?.upstreamRouteId)) return cancelledTest
    const requestId = newRequestId()
    return request<TestOutcome>('routeproxy:test', { id }, 'routeproxy:test-result', 'routeproxy:test-error', requestId, 190000)
  }

  const saveRoute = async (payload: { id: string; name: string; hops: RouteHop[] }) => {
    const requestId = newRequestId()
    const result = await request<{ id?: string }>('route:save', payload, 'route:saved', 'route:save-error', requestId)
    showToast('链路已保存', 'success')
    return result?.id
  }
  const deleteRoute = async (id: string) => {
    const requestId = newRequestId()
    await request('route:delete', { id }, 'route:deleted', 'route:delete-error', requestId)
    showToast('链路已删除', 'success')
  }
  const testRoute = async (id: string): Promise<TestOutcome> => {
    if (!await ensureRouteReady(id)) return cancelledTest
    const requestId = newRequestId()
    return request<TestOutcome>('route:test', { id }, 'route:test-result', 'route:test-error', requestId, 190000)
  }
  const previewRoute = async (hops: RouteHop[]): Promise<RoutePreview> => {
    const requestId = newRequestId()
    return request<RoutePreview>('route:preview', { hops }, 'route:preview-result', 'route:preview-error', requestId)
  }

  const saveForward = async (payload: ForwardSavePayload) => {
    const requestId = newRequestId()
    const result = await request<{ id?: string }>('forward:save', payload, 'forward:saved', 'forward:save-error', requestId)
    showToast('转发已保存', 'success')
    return result?.id
  }
  const deleteForward = async (id: string) => {
    const requestId = newRequestId()
    await request('forward:delete', { id }, 'forward:deleted', 'forward:delete-error', requestId)
    showToast('转发已删除', 'success')
  }
  const startForward = async (id: string) => {
    if (!await ensureServerReady(forwards.find((f) => f.id === id)?.serverId)) return
    const requestId = newRequestId()
    try {
      await request('forward:start', { id }, 'forward:started', 'forward:error', requestId)
      showToast('转发已启动', 'success')
    } catch (error) {
      showToast(error instanceof Error ? error.message : '启动转发失败', 'error')
    }
  }
  const stopForward = async (id: string) => {
    const requestId = newRequestId()
    try {
      await request('forward:stop', { id }, 'forward:stopped', 'forward:error', requestId)
      showToast('转发已停止')
    } catch (error) {
      showToast(error instanceof Error ? error.message : '停止转发失败', 'error')
    }
  }

  const saveBrowser = async (payload: BrowserSavePayload) => {
    const requestId = newRequestId()
    const saved = await request<{ id: string }>('browser:save', payload, 'browser:saved', 'browser:save-error', requestId)
    if (saved.id) setBrowserSelection(saved.id)
    showToast('浏览器已保存', 'success')
  }
  const deleteBrowser = async (id: string, removeProfile: boolean) => {
    const requestId = newRequestId()
    await request('browser:delete', { id, removeProfile }, 'browser:deleted', 'browser:delete-error', requestId, 120000)
    showToast('浏览器已删除', 'success')
  }
  const openBrowser = (id: string, url?: string, siteName?: string, siteId?: string) => {
    const browser = browsers.find(b => b.id === id)
    const expectedRouteId = browser?.routeId
    return launch(id, JSON.stringify([siteId, url, siteName]), async active => {
      try {
        if (!await ensureRouteReady(expectedRouteId) || !active()) return
        if (!await browserRuntime.ensureReady() || !active()) return
        await request('browser:open', { browserId: id, expectedRouteId, siteId, url: url ?? '', siteName: siteName ?? '' }, 'browser:opened', 'browser:open-error', newRequestId(), 120000)
      } catch (error) {
        if (active()) showToast(error instanceof Error ? error.message : '打开浏览器失败', 'error', { title: browser?.name })
      }
    })
  }

  const saveSite = async (payload: {
    id: string
    name: string
    browserId: string
    url: string
    keepLogin: boolean
    loginMode: string
    allowedPermissions: string[]
    allowWebRTC: boolean
  }) => {
    const requestId = newRequestId()
    const result = await request<{ warning?: string }>('site:save', payload, 'site:saved', 'site:save-error', requestId, 65000)
    if (result.warning) showToast(result.warning, 'error', { dismiss: 'click' })
    else showToast('站点已保存', 'success')
  }
  const deleteSite = async (id: string) => {
    const requestId = newRequestId()
    const result = await request<{ warning?: string }>('site:delete', { id }, 'site:deleted', 'site:delete-error', requestId, 65000)
    if (result.warning) showToast(result.warning, 'error', { dismiss: 'click' })
    else showToast('站点已删除', 'success')
  }

  const saveWhitelist = async (browserId: string, hosts: string[]) => {
    const requestId = newRequestId()
    await request('browser:whitelist-save', { browserId, hosts }, 'browser:whitelist-saved', 'browser:whitelist-error', requestId)
    showToast('白名单已保存', 'success')
  }

  const persistSettings = async (next: AppSettingsState, themeOverride?: ThemePreference) => {
    const requestId = newRequestId()
    await request('settings:save', { ...next, theme: themeOverride ?? theme }, 'settings:saved', 'settings:request-error', requestId)
  }
  const saveSettings = (next: AppSettingsState) => {
    const previous = settingsRef.current
    const seq = ++settingsSaveSeq.current
    settingsRef.current = next
    setSettings(next)
    setSettingsSaving(true)
    persistSettings(next)
      .catch((error) => {
        if (seq !== settingsSaveSeq.current) return
        settingsRef.current = previous
        setSettings(previous)
        showToast(error instanceof Error ? error.message : '设置保存失败', 'error')
      })
      .finally(() => {
        if (seq === settingsSaveSeq.current) setSettingsSaving(false)
      })
  }
  const changeTheme = async (next: ThemePreference) => {
    const previous = theme
    setTheme(next)
    try { window.localStorage.setItem('shanshui.theme', next) } catch {}
    try {
      await persistSettings(settingsRef.current, next)
    } catch (error) {
      setTheme(previous)
      try { window.localStorage.setItem('shanshui.theme', previous) } catch {}
      showToast(error instanceof Error ? error.message : '主题保存失败', 'error')
    }
  }
  const restoreBackup = async (name: string, password: string) => {
    await new Promise<void>((resolve, reject) => {
      const conn = JSONStream('profile-restore')
      conn.onopen = () => conn.send({ name, password })
      conn.onerror = conn.onclose = () => reject(new Error('备份验证连接已关闭'))
      conn.onmessage = ({data}) => {
        conn.onclose = conn.onerror = null
        conn.close()
        if (data.error) reject(new Error(data.error))
        else resolve()
      }
    })
    showToast('备份已验证，将在下次启动时恢复', 'success')
    Events.Emit('profile:backups-request', {}).catch(() => {})
  }
  const submitStartupUnlock = () => {
    if (startupBusy) return
    if (!startupPassword) {
      showToast('请输入主密码','error')
      return
    }

    setStartupBusy(true)
    Events.Emit('vault:unlock', { password: startupPassword }).catch(() => {
      setStartupBusy(false)
      showToast('解锁请求发送失败','error')
    })
  }
  const submitStartupRecovery = () => {
    if (startupBusy) return
    if (!startupRecoveryKey.trim() || startupNewPassword.length < 12) {
      showToast('请输入恢复密钥，并设置至少 12 个字符的新主密码','error')
      return
    }

    setStartupBusy(true)
    Events.Emit('portable:recover', {
      recoveryKey: startupRecoveryKey,
      newPassword: startupNewPassword,
    }).catch(() => {
      setStartupBusy(false)
      showToast('恢复请求发送失败','error')
    })
  }

  const hostKey = hostKeys[0]

  return (
    <div className="app">
      <NoticeContext.Provider value={showToast}>
      <TitleBar />
      {startupLocked && (
        <div className="modal-overlay startup-lock-overlay">
          <div
            ref={startupLockTrap.ref}
            className="modal startup-lock"
            role="dialog"
            aria-modal="true"
            aria-label="解锁可移植密码库"
            tabIndex={-1}
            onKeyDown={startupLockTrap.onKeyDown}
          >
            <div className="wizard-header">
              <div>
                <h2>解锁可移植密码库</h2>
                <p>山水·子房需要对 profiles.dpapi 进行主密码解密后才能加载服务器、链路和浏览器。</p>
              </div>
            </div>
            <div className="startup-lock-body">
              {startupRecoverMode ? (
                <>
                  <label className="field">
                    <span>恢复密钥</span>
                    <input autoFocus disabled={startupBusy} value={startupRecoveryKey} onChange={(event) => setStartupRecoveryKey(event.target.value)} placeholder="XXXX-XXXX-XXXX-..." />
                  </label>
                  <label className="field">
                    <span>新的主密码（至少 12 个字符）</span>
                    <input type="password" disabled={startupBusy} value={startupNewPassword} onChange={(event) => setStartupNewPassword(event.target.value)} onKeyDown={(event) => { if (event.key === 'Enter') submitStartupRecovery() }} placeholder="设置新的主密码" />
                  </label>

                  <div className="startup-lock-actions">
                    <button className="btn btn-secondary" disabled={startupBusy} onClick={() => { setStartupRecoverMode(false) }}>返回</button>
                    <button className="btn btn-primary" disabled={startupBusy} onClick={submitStartupRecovery}>{startupBusy ? '解锁中…' : '用恢复密钥解锁'}</button>
                  </div>
                  <p className="startup-lock-note">恢复后会生成新的恢复密钥，旧密钥立即失效。</p>
                </>
              ) : (
                <>
                  <label className="field">
                    <span>主密码</span>
                    <input type="password" autoFocus disabled={startupBusy} value={startupPassword} onChange={(event) => setStartupPassword(event.target.value)} onKeyDown={(event) => { if (event.key === 'Enter') submitStartupUnlock() }} placeholder="输入可移植模式主密码" />
                  </label>

                  <div className="startup-lock-actions">
                    <button className="btn btn-secondary" disabled={startupBusy} onClick={() => { setStartupRecoverMode(true) }}>使用恢复密钥</button>
                    <button className="btn btn-primary" disabled={startupBusy} onClick={submitStartupUnlock}>{startupBusy ? '解锁中…' : '解锁'}</button>
                  </div>
                  <p className="startup-lock-note">解锁前不会启动链路，也不会恢复转发。</p>
                </>
              )}
            </div>
          </div>
        </div>
      )}
      {recoveryKeyToSave && (
        <div className="modal-overlay startup-lock-overlay">
          <div
            ref={recoveryKeyTrap.ref}
            className="modal startup-lock"
            role="dialog"
            aria-modal="true"
            aria-label="请保存新的恢复密钥"
            tabIndex={-1}
            onKeyDown={recoveryKeyTrap.onKeyDown}
          >
            <div className="wizard-header">
              <div>
                <h2>请保存新的恢复密钥</h2>
                <p>旧恢复密钥已失效；这个新密钥只显示一次。</p>
              </div>
            </div>
            <div className="startup-lock-body">
              <div className="recovery-key mono">{recoveryKeyToSave}</div>
              <button className="btn btn-small btn-secondary" onClick={() => navigator.clipboard?.writeText(recoveryKeyToSave).then(
                () => showToast('恢复密钥已复制', 'success'),
                () => showToast('复制恢复密钥失败', 'error'),
              )}>复制恢复密钥</button>
              <label className="recovery-confirm">
                <input type="checkbox" checked={recoverySaveConfirmed} onChange={(event) => setRecoverySaveConfirmed(event.target.checked)} />
                我已把新的恢复密钥保存到安全位置
              </label>
              <div className="startup-lock-actions">
                <button className="btn btn-primary" disabled={!recoverySaveConfirmed} onClick={() => { setRecoveryKeyToSave(''); setRecoverySaveConfirmed(false) }}>完成</button>
              </div>
            </div>
          </div>
        </div>
      )}
      <div className="app-body">
        <Sidebar page={page} onNavigate={(next) => {
          if (next === 'routes') setRouteSelection(null)
          setPage(next)
        }} />
        <main className="main">
          {page === 'servers' && (
            <ServersPage servers={servers} routes={routes} loading={!listsLoaded.servers} onSave={saveServer} onDelete={deleteServer} onConnect={connectServer} onStop={stopServer} onOpenTerminal={openTerminal} onTest={testServer} onTestDraft={testServerDraft} onResetHostKey={resetHostKey} />
          )}
          {page === 'proxies' && (
            <ProxiesPage proxies={proxies} routes={routes} loading={!listsLoaded.proxies} onSave={saveProxy} onDelete={deleteProxy} onTest={testProxy} />
          )}
          {page === 'wallet' && !startupLocked && (
            <WalletPage routes={routes} ensureRoute={ensureRouteReady} target={walletTarget} clearTarget={clearWalletTarget}
              browsers={listsLoaded.browsers && listsLoaded.routes ? browsers : undefined} openBrowser={openBrowser} />
          )}
          {page === 'tor' && (
            <TorPage runtime={torRuntime.state} routes={routes} servers={servers} proxies={proxies} browsers={browsers} loadingRoutes={!listsLoaded.routes}
              onPrepare={() => { void torRuntime.ensureReady() }}
              onOpenRoute={(id) => { setRouteSelection(id); setPage('routes') }} />
          )}
          {page === 'routes' && (
            <RoutesPage initialSelectedId={routeSelection} nodeRevisions={nodeRevisions} routes={routes} servers={servers} proxies={proxies} loading={!listsLoaded.routes} onSave={saveRoute} onDelete={deleteRoute} onTest={testRoute} onPreview={previewRoute} onCreateServer={saveServer} onTestServerDraft={testServerDraft} onCreateProxy={saveProxy} />
          )}
          {page === 'forwards' && (
            <ForwardsPage forwards={forwards} servers={servers} routes={routes} loading={!listsLoaded.forwards} onSave={saveForward} onDelete={deleteForward} onStart={startForward} onStop={stopForward} />
          )}
          {page === 'browsers' && (
            <BrowsersPage browsers={browsers} routes={routes} windows={windows} pending={pending} launchTimes={launchTimes}
              selectedId={browserSelection} onSelect={setBrowserSelection}
              onOpenRoute={id => { setRouteSelection(id); setPage('routes') }}
              createRequest={browserCreateRequest} addSiteRequest={addSiteRequest} onAddSiteRequestHandled={clearAddSiteRequest} defaultKeepLogin={settings.defaultKeepLogin} loading={!listsLoaded.browsers} onCreateRequestHandled={clearBrowserCreateRequest} onSave={saveBrowser} onDelete={deleteBrowser} onOpen={openBrowser} onSaveSite={saveSite} onDeleteSite={deleteSite} onSaveWhitelist={saveWhitelist} onShowPasswords={(browserId, browserName) => setPasswordModal({ browserId, browserName })} />
          )}
          {page === 'logs' && (
            <LogsPage logs={logs} loading={!listsLoaded.logs} onExport={() => Events.Emit('logs:export-request', {}).catch(() => {})} onRefresh={() => Events.Emit('logs:list-request', {}).catch(() => {})} />
          )}
          {page === 'settings' && (
            <SettingsPage
              theme={theme}
              onThemeChange={changeTheme}
              dataDir={dataDir}
              appVersion={appVersion}
              runtimeVersion={runtimeVersion}
              runtimeInstalled={runtimeInstalled}
              browserRuntime={browserRuntime.state}
              torRuntime={torRuntime.state}
              onPrepareTorRuntime={() => { void torRuntime.ensureReady() }}
              onPrepareBrowserRuntime={() => { void browserRuntime.ensureReady(true) }}
              profileBackups={profileBackups}
              loadingBackups={!listsLoaded.backups}
              onRefreshBackups={() => Events.Emit('profile:backups-request', {}).catch(() => {})}
              onRestoreBackup={restoreBackup}
              browserSummary={{
                total: browsers.length,
                connected: browsers.filter((browser) => !browser.localOnly && browser.status === 'connected').length,
                failed: browsers.filter((browser) => !browser.localOnly && browser.status === 'failed').length,
                localOnly: browsers.filter((browser) => browser.localOnly).length,
              }}
              onRefreshBrowserStatus={() => Events.Emit('browser:list-request', {}).catch(() => {})}
              settings={settings}
              savingSettings={settingsSaving}
              onSettingsChange={saveSettings}
              onOpenDataDir={() => Events.Emit('app:open-data-dir', {}).catch(() => {})}
            />
          )}
        </main>
      </div>
      <StatusBar browsers={browsers} forwards={forwards} dataDir={dataDir} version={appVersion} />
      {torRuntime.visible && <ComponentRuntimeDialog label="Tor 网络组件" name="Tor Expert Bundle" state={torRuntime.state} onCancel={torRuntime.cancel} onDownload={torRuntime.download} />}
      {browserRuntime.visible && <ComponentRuntimeDialog browser label="浏览器组件" name="Mullvad Browser" state={browserRuntime.state} onCancel={browserRuntime.cancel} onDownload={browserRuntime.download} />}
      {migrationReport && (
        <Modal
          title="旧隧道已迁移"
          subtitle="旧数据已转换为服务器 / 链路 / 转发 / 浏览器；原 profile 和备份仍然保留。"
          onClose={() => setMigrationReport(null)}
          width={600}
          footer={<button className="btn btn-primary" onClick={() => setMigrationReport(null)}>知道了</button>}
        >
          <div className="migration-grid">
            <div className="migration-stat"><span>旧隧道</span><strong>{migrationReport.profiles}</strong></div>
            <div className="migration-stat"><span>服务器</span><strong>{migrationReport.servers}</strong></div>
            <div className="migration-stat"><span>代理</span><strong>{migrationReport.proxies}</strong></div>
            <div className="migration-stat"><span>链路</span><strong>{migrationReport.routes}</strong></div>
            <div className="migration-stat"><span>转发</span><strong>{migrationReport.forwards}</strong></div>
            <div className="migration-stat"><span>浏览器</span><strong>{migrationReport.browsers}</strong></div>
          </div>
          {(migrationReport.warnings?.length ?? 0) > 0 && (
            <div className="migration-warnings">
              <div className="migration-warnings-title">迁移警告（{migrationReport.warnings?.length}）</div>
              <ul>
                {migrationReport.warnings?.slice(0, 8).map((warning, index) => <li key={index}>{warning}</li>)}
              </ul>
              {(migrationReport.warnings?.length ?? 0) > 8 && <p className="hint">请到日志页查看全部警告。</p>}
            </div>
          )}
          <p className="hint">原隧道字段没有被删除；旧版本仍可读取配置。迁移前的文件备份为 `.pre-route.bak`。</p>
        </Modal>
      )}
      {hostKey && (
        <Modal
          title="首次连接主机"
          subtitle={hostKey.serverIds?.length
            ? `服务器：${hostKey.serverIds.map((id) => servers.find((server) => server.id === id)?.name || id).join('、')}`
            : hostKey.address}
          onClose={() => {
            Events.Emit('server:hostkey-reject', { address: hostKey.address, reason: '用户关闭确认窗口' }).catch(() => {})
            setHostKeys((previous) => previous.slice(1))
            showToast('已拒绝主机密钥')
          }}
          width={560}
          dismissible={false}
          footer={
            <>
              <button className="btn btn-secondary" onClick={() => {
                Events.Emit('server:hostkey-reject', { address: hostKey.address, reason: '用户拒绝' }).catch(() => {})
                setHostKeys((previous) => previous.slice(1))
                showToast('已拒绝主机密钥')
              }}>取消连接</button>
              <button className="btn btn-primary" onClick={() => {
                Events.Emit('server:hostkey-confirm', { address: hostKey.address, fingerprint: hostKey.fingerprint }).catch(() => {})
                setHostKeys((previous) => previous.slice(1))
                showToast('已信任主机密钥，正在重新连接')
              }}>信任并保存</button>
            </>
          }
        >
          <p>请与服务器管理员核对以下 SHA256 主机密钥指纹。确认后才会保存到本机 known_hosts。</p>
          <code className="hostkey-fingerprint">{hostKey.fingerprint}</code>
          <p className="hint">{hostKey.address}</p>
          {hostKeys.length > 1 && <p className="hint">还有 {hostKeys.length - 1} 个待确认主机。</p>}
        </Modal>
      )}
      <ToastStack items={toasts} onClose={closeToast} />
      {quitPrompt && (
        <ConfirmDialog
          title="退出山水·子房"
          message={quitPrompt.message}
          confirmLabel="退出山水·子房"
          busyLabel="正在退出…"
          elevated
          onCancel={() => setQuitPrompt(null)}
          onConfirm={() => {
            setQuitPrompt(null)
            Events.Emit('ui:quit', {}).catch(() => showToast('退出请求发送失败', 'error'))
          }}
        />
      )}
      {passwordModal && (
        <PasswordModal
          key={passwordModal.browserId}
          browserId={passwordModal.browserId}
          browserName={passwordModal.browserName}
          onClose={() => setPasswordModal(null)}
        />
      )}
      </NoticeContext.Provider>
    </div>
  )
}
