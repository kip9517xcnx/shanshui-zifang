import type { HopResult } from '../types'

interface HopResultsProps {
  results: HopResult[]
  ok?: boolean
  error?: string
}

export function HopResults({ results, ok, error }: HopResultsProps) {
  const failed = results.filter((result) => !result.ok).length
  const passed = !error && (typeof ok === 'boolean' ? ok : failed === 0)
  return (
    <div className="chain-test-result">
      {!error && results.length > 0 && (
        <div className={`test-summary ${passed ? 'ok' : 'fail'}`}>
          {passed ? `全部 ${results.length} 跳通过` : `${failed} 跳失败`}
        </div>
      )}
      {results.map((result) => (
        <div key={`${result.step}-${result.entityId}`} className={`chain-step ${result.ok ? 'ok' : 'fail'}`}>
          <div className="chain-step-head">
            <span className="chain-step-index">{result.step}</span>
            <span className="chain-step-name">
              {result.kind === 'tor' ? '网络' : result.kind === 'server' ? '服务器' : result.kind === 'proxy' ? '代理' : result.kind} · {result.name || result.entityId}
            </span>
            <span className="chain-step-meta">{result.durationMs} ms</span>
          </div>
          {result.address && <div className="chain-step-detail selectable-text">{result.address}</div>}
          {result.inserted && <div className="chain-step-detail">来自首跳入口链</div>}
          {result.exitUnverified && <div className="chain-step-detail">出口未验证（仅完成代理握手）</div>}
          {result.error && <div className="chain-step-error">{result.error}</div>}
        </div>
      ))}
      {error && <div className="chain-test-error">{error}</div>}
    </div>
  )
}
