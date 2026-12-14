import { useEffect, useState } from 'react'
import { Events } from '@wailsio/runtime'
import type { ProfileBackup } from '../types'
import type { ComponentRuntimeState } from '../hooks/useComponentRuntime'
import { useNotice } from '../components/Toast'
import { ConfirmDialog } from '../components/ConfirmDialog'
import { useModalFocusTrap } from '../components/useModalFocusTrap'
import { DesktopWorkspace } from '../components/DesktopWorkspace'

import type { ThemePreference } from '../lib/theme'

interface BrowserRuntimeSummary {
  total: number
  connected: number
  failed: number
  localOnly: number
}

function browserRuntimeDescription(state: ComponentRuntimeState): string {
  switch (state.phase) {
    case 'ready': return '已就绪 · ' + (state.installedVersion || state.version)
    case 'missing': return '未安装浏览器组件'
    case 'update-available': return '有兼容更新 · ' + state.version
    case 'incompatible': return '安装版本与当前山水·子房不兼容，可修复到受支持版本。'
    case 'failed': return state.error || '组件检查失败，请查看并修复。'
    case 'checking': return '正在检测浏览器组件…'
    case 'cancelled': return '已取消准备组件'
    default: return '正在准备浏览器组件…'
  }
}

interface SettingsPageProps {
  theme: ThemePreference
  onThemeChange: (theme: ThemePreference) => void
  dataDir: string
  appVersion: string
  runtimeVersion: string
  runtimeInstalled: boolean
  torRuntime: ComponentRuntimeState
  onPrepareTorRuntime: () => void
  browserRuntime: ComponentRuntimeState
  onPrepareBrowserRuntime: () => void
  profileBackups: ProfileBackup[]
  loadingBackups?: boolean
  onRefreshBackups: () => void
  onRestoreBackup: (name: string, password: string) => Promise<void>
  browserSummary: BrowserRuntimeSummary
  onRefreshBrowserStatus: () => void
  settings: { autoConnectOnLaunch: boolean; launchAtLogin: boolean; defaultKeepLogin: boolean; closeToTray: boolean; keepAliveSeconds: number }
  savingSettings: boolean
  onSettingsChange: (settings: { autoConnectOnLaunch: boolean; launchAtLogin: boolean; defaultKeepLogin: boolean; closeToTray: boolean; keepAliveSeconds: number }) => void
  onOpenDataDir: () => void
}

export function SettingsPage({
  theme,
  onThemeChange,
  dataDir,
  appVersion,
  runtimeVersion,
  runtimeInstalled,
  torRuntime, onPrepareTorRuntime,
  browserRuntime,
  onPrepareBrowserRuntime,
  profileBackups,
  loadingBackups = false,
  onRefreshBackups,
  onRestoreBackup,
  browserSummary,
  onRefreshBrowserStatus,
  settings,
  savingSettings,
  onSettingsChange,
  onOpenDataDir,
}: SettingsPageProps) {
  const showToast = useNotice()
  const [portableEnabled, setPortableEnabled] = useState(false)
  const [portablePrompt, setPortablePrompt] = useState(false)
  const [portablePassword, setPortablePassword] = useState('')

  const [passwordPrompt, setPasswordPrompt] = useState(false)
  const [oldPassword, setOldPassword] = useState('')
  const [newPassword, setNewPassword] = useState('')
  const [confirmPassword, setConfirmPassword] = useState('')
  const [recoveryKey, setRecoveryKey] = useState('')
  const [recoveryConfirmed, setRecoveryConfirmed] = useState(false)
  const [restoreTarget, setRestoreTarget] = useState<ProfileBackup | null>(null)
  const [restorePassword, setRestorePassword] = useState('')
  const [restoreScheduled, setRestoreScheduled] = useState('')
  const [disablePortablePrompt, setDisablePortablePrompt] = useState(false)
  const [portableBusy, setPortableBusy] = useState(false)
  const portableTrap = useModalFocusTrap<HTMLDivElement>(() => {
    if (portableBusy) return
    setPortablePrompt(false)
    setPortablePassword('')

  }, portablePrompt)
  const passwordTrap = useModalFocusTrap<HTMLDivElement>(() => {
    if (portableBusy) return
    setPasswordPrompt(false)
    setOldPassword('')
    setNewPassword('')
    setConfirmPassword('')

  }, passwordPrompt)
  const recoveryTrap = useModalFocusTrap<HTMLDivElement>(() => {}, Boolean(recoveryKey))

  const formatBackupSize = (size: number) => {
    if (size < 1024) return `${size} B`
    if (size < 1024 * 1024) return `${(size / 1024).toFixed(1)} KB`
    return `${(size / (1024 * 1024)).toFixed(2)} MB`
  }

  useEffect(() => {
    const offStatus = Events.On('portable:status', (event: any) => {
      setPortableEnabled(Boolean(event?.data?.enabled))
    })
    const offEnabled = Events.On('portable:enabled', (event: any) => {
      const key = typeof event?.data?.recoveryKey === 'string' ? event.data.recoveryKey : ''
      setPortableEnabled(true)
      setPortablePrompt(false)
      setPortablePassword('')

      setPortableBusy(false)
      setRecoveryKey(key)
      setRecoveryConfirmed(false)
    })
    const offDisabled = Events.On('portable:disabled', (event: any) => {
      setPortableEnabled(false)

      setPortableBusy(false)
      setRecoveryKey('')
      setRecoveryConfirmed(false)
      showToast(typeof event?.data?.message === 'string' ? event.data.message : '已关闭可移植加密')
    })
    const offError = Events.On('portable:error', (event: any) => {
      const message = typeof event?.data?.message === 'string' ? event.data.message : '操作失败'
      setPortableBusy(false)
      showToast(message,'error')
    })
    const offPasswordChanged = Events.On('portable:password-changed', (event: any) => {
      setPasswordPrompt(false)
      setOldPassword('')
      setNewPassword('')
      setConfirmPassword('')

      setPortableBusy(false)
      showToast(typeof event?.data?.message === 'string' ? event.data.message : '主密码已修改')
    })
    Events.Emit('portable:status-request', {}).catch(() => {})
    return () => {
      offStatus()
      offEnabled()
      offDisabled()
      offError()
      offPasswordChanged()
    }
  }, [showToast])

  const enablePortable = () => {
    if (portablePassword.length < 12) {
      showToast('主密码至少需要 12 个字符','error')
      return
    }

    setPortableBusy(true)
    Events.Emit('portable:enable', { password: portablePassword }).catch(() => setPortableBusy(false))
  }

  const changePortablePassword = () => {
    if (!oldPassword) {
      showToast('请输入当前主密码','error')
      return
    }
    if (newPassword.length < 12) {
      showToast('新主密码至少需要 12 个字符','error')
      return
    }
    if (newPassword !== confirmPassword) {
      showToast('两次输入的新主密码不一致','error')
      return
    }

    setPortableBusy(true)
    Events.Emit('portable:change-password', { oldPassword, newPassword }).catch(() => setPortableBusy(false))
  }
  return (
    <DesktopWorkspace
      title="设置"
      description="外观、启动、连接、加密与浏览器选项。"
      className="desktop-settings-workspace"
      toolbar={savingSettings ? <span className="inline-status"><i className="dot dot-blue" />保存中…</span> : undefined}
    >
      <div className="settings-list desktop-settings">
        <section className="card settings-card">
          <h3 className="card-title">外观</h3>
          <div className="setting-row">
            <div>
              <div className="setting-name">主题</div>
              <div className="setting-desc">选择外观，也可以跟随 Windows 主题。</div>
            </div>
            <div className="segmented">
              {(['system', 'light', 'dark'] as const).map((item) => (
                <button key={item} className={theme === item ? 'active' : ''} onClick={() => onThemeChange(item)}>
                  {item === 'system' ? '跟随系统' : item === 'light' ? '浅色' : '深色'}
                </button>
              ))}
            </div>
          </div>
        </section>

        <section className="card settings-card">
          <h3 className="card-title">启动与关闭</h3>
          <div className="setting-row">
            <div>
              <div className="setting-name">关闭主窗口时</div>
              <div className="setting-desc">最小化到托盘后链路与浏览器继续运行；选择退出应用会先断开全部连接</div>
            </div>
            <div className="segmented">
              <button
                className={settings.closeToTray ? 'active' : ''}
                onClick={() => onSettingsChange({ ...settings, closeToTray: true })}
              >
                最小化到托盘
              </button>
              <button
                className={!settings.closeToTray ? 'active' : ''}
                onClick={() => onSettingsChange({ ...settings, closeToTray: false })}
              >
                退出应用
              </button>
            </div>
          </div>
          <div className="setting-row">
            <div>
              <div className="setting-name">启动后自动连接</div>
              <div className="setting-desc">启动时连接服务器，并启动设为自动启动的转发</div>
            </div>
            <div className="segmented">
              <button
                className={settings.autoConnectOnLaunch ? 'active' : ''}
                onClick={() => onSettingsChange({ ...settings, autoConnectOnLaunch: true })}
              >
                开启
              </button>
              <button
                className={!settings.autoConnectOnLaunch ? 'active' : ''}
                onClick={() => onSettingsChange({ ...settings, autoConnectOnLaunch: false })}
              >
                关闭
              </button>
            </div>
          </div>
          <div className="setting-row">
            <div>
              <div className="setting-name">开机自启</div>
              <div className="setting-desc">
                登录 Windows 后自动启动山水·子房；仅在用户主动开启时写入 HKCU Run 注册表
              </div>
            </div>
            <div className="segmented">
              <button
                className={settings.launchAtLogin ? 'active' : ''}
                onClick={() => onSettingsChange({ ...settings, launchAtLogin: true })}
              >
                开启
              </button>
              <button
                className={!settings.launchAtLogin ? 'active' : ''}
                onClick={() => onSettingsChange({ ...settings, launchAtLogin: false })}
              >
                关闭
              </button>
            </div>
          </div>
        </section>

        <section className="card settings-card">
          <h3 className="card-title">连接</h3>
          <div className="setting-row">
            <div>
              <div className="setting-name">SSH Keepalive</div>
              <div className="setting-desc">空闲连接保活间隔；关闭后不发送 keepalive。修改在下次连接时生效。</div>
            </div>
            <div className="segmented">
              {[0, 30, 60, 120].map((seconds) => (
                <button
                  key={seconds}
                  className={settings.keepAliveSeconds === seconds ? 'active' : ''}
                  onClick={() => onSettingsChange({ ...settings, keepAliveSeconds: seconds })}
                >
                  {seconds === 0 ? '关闭' : `${seconds}秒`}
                </button>
              ))}
            </div>
          </div>
        </section>

        <section className="card settings-card">
          <h3 className="card-title">加密与凭据</h3>
          <div className="setting-row">
            <div>
              <div className="setting-name">可移植主密码加密</div>
              <div className="setting-desc">
                默认使用 Windows DPAPI 本机加密。开启后 profiles、known_hosts 和代理凭据改为 Argon2id + AES-256-GCM；
                换机器/换 Windows 用户也能用主密码打开，但每次启动需要先解锁，解锁前不会自动运行转发。
                站点登录密码保存在各浏览器独立的 Mullvad 资料目录中。
              </div>
            </div>
            <div className="setting-actions">
              <span className={`chip ${portableEnabled ? 'chip-green' : 'chip-muted'}`}>
                {portableEnabled ? '已开启' : '未开启'}
              </span>
              {portableEnabled ? (
                <>
                  <button
                    className="btn btn-small btn-secondary"
                    disabled={portableBusy}
                    onClick={() => { setPasswordPrompt(true) }}
                  >
                    修改主密码
                  </button>
                  <button
                    className="btn btn-small btn-secondary"
                    disabled={portableBusy}
                    onClick={() => setDisablePortablePrompt(true)}
                  >
                    关闭
                  </button>
                </>
              ) : (
                <button className="btn btn-small btn-primary" disabled={portableBusy} onClick={() => { setPortablePrompt(true) }}>
                  {portableBusy ? '处理中…' : '开启'}
                </button>
              )}
            </div>
          </div>
          {portableEnabled && (
            <p className="card-note">
              迁移前的 DPAPI 备份保留在 data/profiles.dpapi.pre-portable.bak；请勿删除，除非确认新密码和恢复密钥可用。
            </p>
          )}

        </section>

        <section className="card settings-card">
          <h3 className="card-title">浏览器与隐私</h3>
          <div className="setting-row">
            <div>
              <div className="setting-name">站点默认登录态</div>
              <div className="setting-desc">
                适用于设为“跟随全局”的预设站点。临时资料在最后一个相关标签关闭后清理。手动新建标签使用本浏览器的持久资料。
              </div>
            </div>
            <div className="segmented">
              <button
                className={settings.defaultKeepLogin ? 'active' : ''}
                onClick={() => onSettingsChange({ ...settings, defaultKeepLogin: true })}
              >
                保留登录
              </button>
              <button
                className={!settings.defaultKeepLogin ? 'active' : ''}
                onClick={() => onSettingsChange({ ...settings, defaultKeepLogin: false })}
              >
                关闭即清理
              </button>
            </div>
          </div>
          <div className="setting-row">
            <div>
              <div className="setting-name">追踪器拦截</div>
              <div className="setting-desc">Mullvad Browser 使用 uBlock Origin 和 NoScript。各浏览器还可独立设置域名白名单。</div>
            </div>
          </div>
          <div className="setting-row">
            <div>
              <div className="setting-name">WebRTC / HTTP/3</div>
              <div className="setting-desc">WebRTC 默认关闭，可按站点授权。浏览器关闭了 HTTP/3。</div>
            </div>
          </div>
          <div className="setting-row">
            <div>
              <div className="setting-name">反指纹</div>
              <div className="setting-desc">
                Gecko 将网页尺寸调整到固定档位，窗口边缘可能留白。网站默认使用 UTC。自选时区会改变指纹保护配置。
              </div>
            </div>
          </div>
          <div className="setting-row">
            <div>
              <div className="setting-name">浏览器运行时</div>
              <div className="setting-desc">
                {browserSummary.total === 0
                  ? '还没有浏览器；在“浏览器”页新建，每个浏览器使用独立的资料、代理和任务栏身份。'
                  : `${browserSummary.total} 个浏览器 · ${browserSummary.connected} 个已连接 · ${browserSummary.localOnly} 个仅本机${browserSummary.failed > 0 ? ` · ${browserSummary.failed} 个异常` : ''}。详细状态在“浏览器”页查看。`}
              </div>
            </div>
            <div className="setting-actions">
              <button className="btn btn-small btn-secondary" onClick={onRefreshBrowserStatus}>
                刷新
              </button>
            </div>
          </div>
        </section>

        <section className="card settings-card">
          <h3 className="card-title">数据与关于</h3>
          <div className="setting-row">
            <div>
              <div className="setting-name">数据目录</div>
              <div className="setting-desc mono"><span className="selectable-text">{dataDir}</span>（绿色版，随 exe 同级）</div>
            </div>
            <button className="btn btn-small btn-secondary" onClick={onOpenDataDir}>
              打开
            </button>
          </div>
          <div className="setting-row">
            <div>
              <div className="setting-name">Mullvad Browser</div>
              <div className="setting-desc">
                {browserRuntimeDescription(browserRuntime)}
              </div>
            </div>
            <button className="btn btn-small btn-secondary" onClick={onPrepareBrowserRuntime}>检查更新</button>
          </div>
          <div className="setting-row">
            <div>
              <div className="setting-name">Tor 网络</div>
              <div className="setting-desc">{torRuntime.phase === 'ready' ? `组件已就绪 · ${torRuntime.version}` : torRuntime.phase === 'checking' ? '正在检测…' : '未安装'}</div>
            </div>
            {torRuntime.phase !== 'ready' && <button className="btn btn-small btn-secondary" onClick={onPrepareTorRuntime}>准备组件</button>}
          </div>
          <div className="setting-row">
            <div>
              <div className="setting-name">WebView2 Runtime</div>
              <div className="setting-desc">
                {runtimeInstalled
                  ? `已检测到 ${runtimeVersion || '已安装版本'}`
                  : '未检测到可用 Runtime，界面无法显示'}
              </div>
            </div>
            <span className="inline-status">
              <i className={`dot ${runtimeInstalled ? 'dot-green' : 'dot-gray'}`} />
              {runtimeInstalled ? '可用' : '缺失'}
            </span>
          </div>
          <div className="setting-row">
            <div>
              <div className="setting-name">版本</div>
              <div className="setting-desc selectable-text">{appVersion ? `山水·子房 v${appVersion}` : '山水·子房'} · WebView2 {runtimeVersion || '检测中'}</div>
            </div>
          </div>
        </section>

        <section className="card settings-card">
          <div className="card-title-row">
            <h3 className="card-title">配置备份</h3>
            <button className="btn btn-small btn-secondary" onClick={onRefreshBackups}>
              刷新
            </button>
          </div>
          <p className="card-note">
            选择备份后，将在下次启动时恢复。当前配置会另存为一份加密备份。
          </p>
          {restoreScheduled && (
            <div className="card-note">已安排恢复「{restoreScheduled}」，将在下次启动山水·子房时生效。</div>
          )}
          {loadingBackups ? (
            <div className="hint">正在读取配置备份…</div>
          ) : profileBackups.length === 0 ? (
            <div className="chain-empty">当前没有可用的配置备份。</div>
          ) : (
            <table className="data-table">
              <thead>
                <tr>
                  <th>文件</th>
                  <th>大小</th>
                  <th>时间</th>
                  <th className="col-actions">操作</th>
                </tr>
              </thead>
              <tbody>
                {profileBackups.map((backup) => (
                  <tr key={backup.name}>
                    <td className="mono">{backup.name}</td>
                    <td>{formatBackupSize(backup.size)}</td>
                    <td>{backup.modified}</td>
                    <td className="col-actions">
                      <button className="btn btn-small btn-secondary" onClick={() => { setRestorePassword(''); setRestoreTarget(backup) }}>
                        恢复
                      </button>
                    </td>
                  </tr>
                ))}
              </tbody>
            </table>
          )}
        </section>


      </div>

      {portablePrompt && (
        <div className="modal-overlay">
          <div
            ref={portableTrap.ref}
            className="modal portable-modal"
            role="dialog"
            aria-modal="true"
            aria-label="开启可移植主密码加密"
            tabIndex={-1}
            onKeyDown={portableTrap.onKeyDown}
          >
            <div className="wizard-header">
              <div>
                <h2>开启可移植主密码加密</h2>
                <p>设置后每次启动都需输入此密码；密码无法找回，但会生成恢复密钥。</p>
              </div>
            </div>
            <div className="portable-modal-body">
              <label className="field">
                <span>新的主密码（至少 12 个字符）</span>
                <input
                  type="password"
                  autoFocus
                  value={portablePassword}
                  onChange={(event) => setPortablePassword(event.target.value)}
                  placeholder="输入并牢记主密码"
                />
              </label>

              <p className="card-note">
                开启前会把当前 DPAPI 文件复制为 <span className="mono">profiles.dpapi.pre-portable.bak</span>。
                如果忘记密码，可用恢复密钥；两者都丢失则无法解密。
              </p>
              <div className="startup-lock-actions">
                <button className="btn btn-secondary" disabled={portableBusy} onClick={() => { setPortablePrompt(false); setPortablePassword('') }}>
                  取消
                </button>
                <button className="btn btn-primary" disabled={portableBusy} onClick={enablePortable}>{portableBusy ? '处理中…' : '确认开启'}</button>
              </div>
            </div>
          </div>
        </div>
      )}

      {passwordPrompt && (
        <div className="modal-overlay">
          <div
            ref={passwordTrap.ref}
            className="modal portable-modal"
            role="dialog"
            aria-modal="true"
            aria-label="修改主密码"
            tabIndex={-1}
            onKeyDown={passwordTrap.onKeyDown}
          >
            <div className="wizard-header">
              <div>
                <h2>修改主密码</h2>
                <p>只更换主密码；恢复密钥保持有效，数据 payload 不重新加密。</p>
              </div>
            </div>
            <div className="portable-modal-body">
              <label className="field">
                <span>当前主密码</span>
                <input
                  type="password"
                  autoFocus
                  value={oldPassword}
                  onChange={(event) => setOldPassword(event.target.value)}
                  placeholder="输入当前主密码"
                />
              </label>
              <label className="field">
                <span>新主密码（至少 12 个字符）</span>
                <input
                  type="password"
                  value={newPassword}
                  onChange={(event) => setNewPassword(event.target.value)}
                  placeholder="输入新主密码"
                />
              </label>
              <label className="field">
                <span>确认新主密码</span>
                <input
                  type="password"
                  value={confirmPassword}
                  onChange={(event) => setConfirmPassword(event.target.value)}
                  onKeyDown={(event) => {
                    if (event.key === 'Enter') changePortablePassword()
                  }}
                  placeholder="再次输入新主密码"
                />
              </label>

              <div className="startup-lock-actions">
                <button
                  className="btn btn-secondary"
                  disabled={portableBusy}
                  onClick={() => { setPasswordPrompt(false); setOldPassword(''); setNewPassword(''); setConfirmPassword('') }}
                >
                  取消
                </button>
                <button className="btn btn-primary" disabled={portableBusy} onClick={changePortablePassword}>{portableBusy ? '处理中…' : '确认修改'}</button>
              </div>
            </div>
          </div>
        </div>
      )}

      {recoveryKey && (
        <div className="modal-overlay">
          <div
            ref={recoveryTrap.ref}
            className="modal portable-modal"
            role="dialog"
            aria-modal="true"
            aria-label="请保存恢复密钥"
            tabIndex={-1}
            onKeyDown={recoveryTrap.onKeyDown}
          >
            <div className="wizard-header">
              <div>
                <h2>请保存恢复密钥</h2>
                <p>这个密钥只显示一次；忘记主密码时需要用它恢复数据。</p>
              </div>
            </div>
            <div className="portable-modal-body">
              <div className="recovery-key mono">{recoveryKey}</div>
              <button
                className="btn btn-small btn-secondary"
                onClick={() => navigator.clipboard?.writeText(recoveryKey).then(() => showToast('恢复密钥已复制'))}
              >
                复制恢复密钥
              </button>
              <label className="recovery-confirm">
                <input
                  type="checkbox"
                  checked={recoveryConfirmed}
                  onChange={(event) => setRecoveryConfirmed(event.target.checked)}
                />
                我已把恢复密钥保存到安全位置，并理解丢失后无法解密
              </label>
              <div className="startup-lock-actions">
                <button
                  className="btn btn-primary"
                  disabled={!recoveryConfirmed}
                  onClick={() => { setRecoveryKey(''); setRecoveryConfirmed(false) }}
                >
                  完成
                </button>
              </div>
            </div>
          </div>
        </div>
      )}
      {restoreTarget && (
        <ConfirmDialog
          title="恢复配置备份"
          message={`下次启动时将恢复「${restoreTarget.name}」。山水·子房会先保留当前配置的加密备份。`}
          confirmLabel="安排恢复"
          onCancel={() => { setRestorePassword(''); setRestoreTarget(null) }}
          onConfirm={async () => {
            const target = restoreTarget
            await onRestoreBackup(target.name, restorePassword)
            setRestorePassword('')
            setRestoreScheduled(target.name)
            setRestoreTarget(null)
          }}
        >
          {restoreTarget.portable && <label className="field"><span>此备份的主密码</span><input type="password" autoComplete="off" value={restorePassword} onChange={(e) => setRestorePassword(e.target.value)} /></label>}
        </ConfirmDialog>
      )}
      {disablePortablePrompt && (
        <ConfirmDialog
          title="关闭可移植主密码加密"
          message="关闭后会恢复为当前 Windows 用户的 DPAPI 本机加密；换机器或换 Windows 用户后可能无法打开数据。确认关闭？"
          confirmLabel="关闭可移植加密"
          onCancel={() => setDisablePortablePrompt(false)}
          onConfirm={() => {
            setDisablePortablePrompt(false)

            setPortableBusy(true)
            Events.Emit('portable:disable', {}).catch(() => {
              setPortableBusy(false)
              showToast('关闭可移植加密失败','error')
            })
          }}
        />
      )}
    </DesktopWorkspace>
  )
}
