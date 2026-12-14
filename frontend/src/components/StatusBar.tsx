import type { BrowserView, ForwardView } from '../types'

interface StatusBarProps {
  browsers: BrowserView[]
  forwards: ForwardView[]
  dataDir: string
  version?: string
}

export function StatusBar({ browsers, forwards, dataDir, version = '' }: StatusBarProps) {
  const connected = browsers.filter((b) => !b.localOnly && b.status === 'connected').length
  const retrying = browsers.filter(
    (b) => !b.localOnly && (b.status === 'connecting' || b.status === 'retrying' || b.status === 'waiting'),
  ).length
  const failed = browsers.filter((b) => !b.localOnly && b.status === 'failed').length
  const runningForwards = forwards.filter((f) => f.running).length

  return (
    <footer className="statusbar">
      <div className="statusbar-left">
        {connected > 0 && (
          <span className="statusbar-item">
            <i className="dot dot-green" />
            {connected} 个浏览器已连接
          </span>
        )}
        {retrying > 0 && (
          <span className="statusbar-item">
            <i className="dot dot-amber" />
            {retrying} 个连接中
          </span>
        )}
        {failed > 0 && (
          <span className="statusbar-item">
            <i className="dot dot-red" />
            {failed} 个连接失败
          </span>
        )}
        {runningForwards > 0 && (
          <span className="statusbar-item">
            <i className="dot dot-green" />
            {runningForwards} 个转发运行中
          </span>
        )}
        {connected === 0 && retrying === 0 && failed === 0 && runningForwards === 0 && (
          <span className="statusbar-item">
            <i className="dot dot-gray" />
            暂无活动链路
          </span>
        )}
      </div>
      <div className="statusbar-right">数据目录 <span className="selectable-text" title={dataDir}>{dataDir}</span>{version ? ` · v${version}` : ''}</div>
    </footer>
  )
}
