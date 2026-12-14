import { hopKindLabel } from '../types'
import type { RouteView, RouteProxyView, ServerView } from '../types'

const referenceLabels: Record<string, string> = {
  'server-upstream': '服务器入口',
  'proxy-upstream': '代理入口',
  browser: '浏览器',
}

export type RouteRow = ReturnType<typeof buildRouteRows>[number]

// The backend expands the first hop's entry chain. Never reconstruct that
// order from the available nodes, including while a resource list is loading.
export function buildRouteRows(
  routes: RouteView[], servers: ServerView[], proxies: RouteProxyView[], nodeRevisions?: ReadonlyMap<string, number>,
) {
  const routeNames = new Map(routes.map(route => [route.id, route.name]))
  const nodes = new Map<string, ServerView | RouteProxyView>()
  for (const server of servers) nodes.set(`server:${server.id}`, server)
  for (const proxy of proxies) nodes.set(`proxy:${proxy.id}`, proxy)

  return routes.map(route => {
    const expanded = !route.error && route.expanded?.length ? route.expanded : undefined
    const hops = (expanded ?? route.hops ?? []).map((hop, index) => {
      const detail = expanded?.[index]
      const node = nodes.get(`${hop.kind}:${hop.id}`)
      const address = detail?.address || (node ? `${node.host}:${node.port}` : '')
      const name = hop.kind === 'tor' ? 'Tor 网络' : node?.name || detail?.name || address || '缺失节点'
      const entry = detail?.inserted ? routeNames.get(detail.originRouteId ?? '') || '入口链' : ''
      return { kind: hop.kind, name, address, entry }
    })
    const refs = (route.usedBy ?? []).map(ref => ({ ...ref, label: referenceLabels[ref.kind] || '引用' }))
    const path = hops.map(hop => hop.name).join(' → ')
    const search = [route.name, ...hops.map(hop => `${hopKindLabel[hop.kind]} ${hop.name} ${hop.address} ${hop.entry}`),
      ...refs.map(ref => `${ref.label} ${ref.name || ref.id}`)].join(' ')
    // Include saved connection settings, but ignore unrelated runtime ticks,
    // changes to the list of dependants, and any other routes' tests.
    const revision = JSON.stringify([route.hops, route.expanded, route.error,
      (expanded ?? route.hops ?? []).map(hop => {
        const key = `${hop.kind}:${hop.id}`
        const node = nodes.get(key)
        if (!node) return null
        const settings = 'authType' in node
          ? [node.user, node.authType, node.keyPath]
          : [node.type, node.username]
        return [node.host, node.port, node.upstreamRouteId, ...settings, nodeRevisions?.get(key)]
      })])
    return { id: route.id, route, hops, refs, path, search, revision }
  })
}
