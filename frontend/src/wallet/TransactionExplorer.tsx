import { useLayoutEffect, useRef } from 'react'
import { Icon } from '../icons'
import type { BrowserView, RouteView } from '../types'
import type { Request } from './useWallet'
import { WalletMenu } from './WalletMenu'

export interface ExplorerTargets {
  browsers?: Pick<BrowserView, 'id' | 'name' | 'routeId' | 'localOnly'>[]
  openBrowser: (id: string, url: string) => Promise<void>
}

interface ExplorerProps extends ExplorerTargets {
  routes: RouteView[]
  transaction: { ID: string; Number: number; Network: string; Hash: string }
  request: Request
  action: (run: () => Promise<void>) => Promise<void>
  disabled: boolean
}

export function TransactionExplorer({ browsers, routes, openBrowser, transaction, request, action, disabled }: ExplorerProps) {
  const routeNames = new Map(routes.map(route => [route.id, route.name]))
  const available = browsers?.filter(b => b.id && !b.localOnly && b.routeId && routeNames.has(b.routeId)) ?? []
  // A browser may be removed or rebound while the wallet verifies a transaction.
  // A remount on transaction change also invalidates the pending destination.
  const latest = useRef<ExplorerTargets>()
  useLayoutEffect(() => {
    latest.current = { browsers: available, openBrowser }
    return () => { latest.current = undefined }
  })

  function choose(id: string) {
    void action(async () => {
      if (id === '') {
        await request('explore-transaction', transaction)
        return
      }
      const selected = available.find(b => b.id === id)
      if (!selected) return
      const url = await request<string>('transaction-explorer-url', transaction)
      const current = latest.current
      if (!current) return
      if (!current.browsers?.some(b => b.id === id && b.routeId === selected.routeId)) {
        throw new Error('浏览器或绑定链路已变更，请重新选择')
      }
      await current.openBrowser(id, url)
    })
  }

  if (!available.length) {
    return (
      <button type="button" className="btn btn-secondary btn-small wallet-explorer-action" disabled={disabled || !browsers}
        title={browsers ? '系统浏览器会使用自己的网络与资料访问区块浏览器，并提交交易编号' : '正在读取浏览器列表'}
        aria-label="查看链上详情（系统浏览器）" onClick={() => choose('')}>
        <Icon name="external" size={13} />
        使用系统浏览器查看
      </button>
    )
  }

  const nameCounts = new Map<string, number>()
  for (const browser of available) nameCounts.set(browser.name, (nameCounts.get(browser.name) ?? 0) + 1)
  const items = available.map(browser => ({
    id: browser.id,
    label: nameCounts.get(browser.name) === 1 ? browser.name : `${browser.name} · ${browser.id.slice(-6)}`,
    detail: routeNames.get(browser.routeId!),
    mark: <Icon name="globe" size={15} />,
  }))
  return (
    <WalletMenu
      label="选择浏览器" value="查看链上详情" mark={<Icon name="external" size={13} />} disabled={disabled}
      groups={[{ label: '山水·子房浏览器', items }]}
      commands={[{ id: '', label: '系统浏览器（使用其网络与资料）', mark: <Icon name="external" size={15} /> }]}
      onChoose={choose}
    />
  )
}
