import { Modal } from './Modal'
import type { ComponentRuntimeState } from '../hooks/useComponentRuntime'
import './BrowserRuntimeDialog.css'

const phaseText = {
  checking: '正在检查…',
  downloading: '正在下载…',
  verifying: '正在校验…',
  extracting: '正在解包…',
  testing: '正在试开标签…',
  installing: '正在安装…',
  cancelling: '正在取消…',
} as const

export function ComponentRuntimeDialog({ label, name, state, browser = false, onCancel, onDownload }: {
  label: string
  name: string
  state: ComponentRuntimeState
  browser?: boolean
  onCancel: () => void
  onDownload: () => void
}) {
  const confirmation = state.phase === 'missing' || state.phase === 'cancelled'
  const failed = state.phase === 'failed' || state.phase === 'incompatible'
  const update = state.phase === 'update-available'
  const ready = state.phase === 'ready'
  const actionable = confirmation || failed || update
  const installed = state.installedVersion || (ready ? state.version : '')
  const downloading = state.phase === 'downloading'
  const percent = downloading && state.total > 0
    ? Math.min(100, Math.max(0, Math.floor(state.downloaded / state.total * 100)))
    : undefined

  return (
    <Modal
      key={actionable || ready ? 'confirmation' : 'preparing'}
      title={confirmation ? `下载${label.startsWith('Tor') ? ' ' : ''}${label}` : label}
      width={400}
      onClose={onCancel}
      dismissible={actionable || ready}
      footer={(
        <>
          <button className="btn btn-secondary" data-autofocus disabled={state.phase === 'cancelling'} onClick={onCancel}>{update ? '稍后' : ready || failed ? '关闭' : '取消'}</button>
          {actionable && <button className="btn btn-primary" onClick={onDownload}>{update ? '更新' : confirmation ? '下载' : browser ? '修复组件' : '重试'}</button>}
        </>
      )}
    >
      {browser && (actionable || ready) && <dl className="browser-runtime-versions">
        <div><dt>已安装版本</dt><dd>{installed || (state.phase === 'missing' ? '未安装' : '未能识别')}</dd></div>
        <div><dt>山水·子房支持版本</dt><dd>{state.version || '未知'}</dd></div>
      </dl>}
      {ready ? (
        <p className="browser-runtime-notice">当前内核已通过校验。</p>
      ) : update ? (
        <p className="browser-runtime-notice">关闭已打开的浏览器窗口后可更新内核。选择“稍后”可继续使用当前版本。</p>
      ) : confirmation ? (
        <p className="browser-runtime-notice">{name}{state.total > 0 && ` · ${(state.total / 1048576).toFixed(1)} MiB`}</p>
      ) : failed ? (
        <div className="browser-runtime-error selectable-text" role="alert">{state.error || '准备失败，请重试。'}</div>
      ) : (
        <div className="browser-runtime-download">
          <div className="browser-runtime-status" role="status">
            <span>{downloading && state.resumed ? '正在继续下载…' : phaseText[state.phase]}</span>
            {percent !== undefined && <span className="browser-runtime-percent">{percent}%</span>}
          </div>
          <div
            className={'browser-runtime-progress' + (percent === undefined ? ' is-indeterminate' : '')}
            role="progressbar"
            aria-label={`${label}准备进度`}
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={percent}
          >
            <span style={percent === undefined ? undefined : { width: percent + '%' }} />
          </div>
        </div>
      )}
    </Modal>
  )
}
