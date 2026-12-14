import React from 'react'
import { createRoot } from 'react-dom/client'
import { flushSync } from 'react-dom'
import { RoutesPage } from '../src/pages/RoutesPage'
import { includesTor, torSessionDetails } from '../src/pages/torSession'
import '../src/crystal.css'

const server = { id: 's', host: 'gateway.test', port: 22, name: '东京入口', user: 'test', authType: 'key' }
const proxy = { id: 'p', host: 'api.test', port: 1080, name: '香港办公', type: 'socks5' }
const first = { kind: 'server', id: 's' }, last = { kind: 'proxy', id: 'p' }, tor = { kind: 'tor', id: 'tor' }
const entry = { id: 'entry', name: '日本接入', hops: [first], expanded: [{ ...first, name: server.name, index: 0 }] }
const primary = {
  id: 'main', name: '办公网络', hops: [last],
  expanded: [{ ...entry.expanded[0], inserted: true, originRouteId: entry.id }, { ...last, name: proxy.name, index: 1 }],
  usedBy: [{ kind: 'browser', id: 'browser', name: '合作伙伴' }, { kind: 'server-upstream', id: 'work', name: '开发服务器' }],
}
const secondary = { id: 'alt', name: '隔离网络', hops: [tor], expanded: [{ ...tor, name: 'Tor 网络', index: 0 }] }
const broken = { id: 'old', name: '旧链路', hops: null, error: '入口节点已删除' }
const routes = [primary, secondary, entry, broken]

export async function run() {
  const root = createRoot(document.getElementById('root'))
  const calls = []
  function draw(list = routes, source = server, nodeRevisions = new Map()) {
    flushSync(() => root.render(<RoutesPage routes={list} servers={[source]} proxies={[proxy]} nodeRevisions={nodeRevisions}
      onPreview={async hops => ({ expanded: hops.map((hop, index) => ({ ...hop, index })) })} onSave={async () => 'created'}
      onTest={id => new Promise(resolve => calls.push({ id, resolve }))} />))
  }
  const tick = () => new Promise(resolve => setTimeout(resolve, 25))
  const assert = (value, message) => { if (!value) throw new Error(message) }
  const button = text => [...document.querySelectorAll('button')].find(el => el.textContent === text)
  const click = name => flushSync(() => button(name).click())
  const details = () => document.querySelector('.desktop-detail-pane').textContent
  const rows = () => [...document.querySelectorAll('tbody tr')]
  const input = () => document.querySelector('input[type="search"]')
  const key = (element, key, mods = {}) => flushSync(() => element.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...mods })))
  const search = value => flushSync(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input(), value)
    input().dispatchEvent(new Event('input', { bubbles: true }))
  })
  draw()
  assert(rows()[0].textContent.includes('东京入口 → 香港办公') && details().includes('日本接入'), 'entry missing from path')
  assert(details().includes('服务器入口') && details().includes('合作伙伴') && button('删除链路').disabled, 'reference details missing')
  key(window, 'f', { ctrlKey: true })
  assert(document.activeElement === input(), 'Ctrl+F did not focus the search field')
  search(' GATEWAY.test 日本接入 合作伙伴 ')
  assert(rows().length === 1 && rows()[0].textContent.includes('办公网络'), 'entry address or references not searchable')
  search('no such route')
  assert(rows().length === 0 && button('编辑').disabled && button('测试链路').disabled, 'hidden row remained actionable')
  click('清空搜索')
  key(input(), 'ArrowDown')
  key(document.activeElement, 'ArrowDown')
  assert(details().includes('隔离网络') && document.activeElement.textContent === '隔离网络', 'keyboard selection failed')
  click('旧链路')
  assert(details().includes('入口节点已删除') && button('测试链路').disabled, 'invalid configuration allowed testing')
  click('办公网络')
  click('测试链路')
  click('隔离网络')
  const passed = { ok: true, steps: [{ step: 1, name: server.name, kind: 'server', entityId: 's', ok: true, durationMs: 24 },
    { step: 2, name: proxy.name, kind: 'proxy', entityId: 'p', ok: true, durationMs: 38, exitUnverified: true }] }
  calls[0].resolve(passed)
  await tick()
  assert(!document.querySelector('[role="dialog"]') && !details().includes('上次测试') && rows()[0].textContent.includes('出口未验证'), 'test interrupted another route or overclaimed its result')
  click('办公网络')
  assert(details().includes('出口未验证') && details().includes('24 ms'), 'missing step diagnostics')
  draw(routes, { ...server, status: 'connecting' })
  assert(details().includes('24 ms'), 'runtime tick erased a valid diagnosis')
  draw(routes, { ...server, host: 'updated.test' })
  assert(!details().includes('24 ms'), 'obsolete result survived an address change')
  click('测试链路')
  draw([secondary, entry])
  draw(routes, { ...server, host: 'updated.test' })
  click('测试链路')
  calls[1].resolve(passed)
  await tick()
  assert(!details().includes('24 ms') && button('测试中…').disabled, 'deleted route regained a pending result or interrupted the new test')
  calls[2].resolve({ ok: false, error: '测试失败', steps: null })
  await tick()
  assert(details().includes('测试失败'), 'empty failure response broke the page')
  const updated = { ...server, host: 'updated.test' }
  draw(routes, updated, new Map([['proxy:s', 1]]))
  assert(details().includes('测试失败'), 'saving an unrelated node erased a valid result')
  draw(routes, updated, new Map([['server:s', 1]]))
  assert(!details().includes('测试失败'), 'saving the entry server with identical public fields kept its old result')
  click('测试链路')
  draw(routes, updated, new Map([['server:s', 1], ['proxy:p', 1]]))
  calls[3].resolve(passed)
  await tick()
  assert(button('测试链路') && !details().includes('24 ms'), 'saving the exit proxy allowed a late result to return')
  search('办公网络')
  click('新建链路')
  click('添加 Tor')
  await tick()
  click('保存链路')
  await tick()
  assert(button('编辑').disabled, 'old selection remained actionable while awaiting the new route')
  draw([...routes, { ...secondary, id: 'created', name: '新链路' }])
  await tick()
  assert(!input().value && details().includes('新链路') && button('新链路').getAttribute('aria-pressed') === 'true', 'saved route did not become the selection')
  key(input(), 'Enter')
  assert(document.activeElement === button('新链路'), 'Enter switched away from the chosen route')
  key(document.activeElement, 'Home')
  assert(document.activeElement === button('办公网络'), 'Home did not focus the first route')
  key(document.activeElement, 'End')
  assert(document.activeElement === button('新链路'), 'End did not focus the last route')
  root.unmount()

  assert(routes.filter(includesTor).length === 1 && includesTor(secondary), 'missing hop array blocked Tor routes')
  const session = (state, hop, status = {}, stale = false) => torSessionDetails({
    key: 'wallet:sample', hop: { ...tor, ...hop }, status: { state, ...status },
  }, stale)
  const connected = { state: 'ready' }
  const stale = session('ready', connected, {}, true)
  assert(!stale.circuitKey && stale.style !== 'connected', 'stale session kept polling circuits or claiming success')
  const failed = session('failed', connected, { error: '下游连接失败' })
  assert(failed.circuitKey && failed.style === 'failed' && failed.error === '下游连接失败', 'Tor readiness masked downstream failure')
  const firstConnection = session('ready', { ...connected, connectedAt: 123 })
  const replacement = session('ready', { ...connected, connectedAt: 456 })
  assert(firstConnection.style === 'connected' && firstConnection.circuitKey, 'fresh ready session lost its connected state')
  assert(firstConnection.circuitKey !== replacement.circuitKey, 'reconnected session reused old circuits')
  const other = torSessionDetails({ key: 'brw:sample', hop: { ...connected, connectedAt: 123 }, status: { state: 'ready' } }, false)
  assert(firstConnection.circuitKey !== other.circuitKey, 'another session reused old circuits')
  const progress = { state: 'connecting', bootstrap: 10, bootstrapDetail: '已连接中继' }
  assert(session('connecting', progress).text === '连接中 10%', 'initial progress missing')
  assert(session('connecting', progress, { hasConnected: true }).text === '重连中 10%', 'reconnect mislabelled')
  const retry = session('retrying', { ...progress, state: 'retrying', error: '超时（10% · 已连接中继）' }, { retryAt: 123 })
  assert(retry.text === '等待重试' && retry.retryAt === 123 && !retry.phase, 'retry time lost or phase duplicated')
  return ['expanded path, named references and deletion state', 'filter, no matches, keyboard selection and invalid route', 'late, obsolete and partial diagnostics', 'server and proxy changes with identical public settings',
    'created route selection after delayed list update, Home and End', 'Tor progress, retry, stale state and downstream failure']
}
