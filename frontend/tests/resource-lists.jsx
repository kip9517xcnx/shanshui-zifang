import React from 'react'
import { createRoot } from 'react-dom/client'
import { flushSync } from 'react-dom'
import { ServersPage } from '../src/pages/ServersPage'
import { ProxiesPage } from '../src/pages/ProxiesPage'
import { ForwardsPage } from '../src/pages/ForwardsPage'
import { LogsPage } from '../src/pages/LogsPage'
import '../src/crystal.css'

export async function run() {
  const root = createRoot(document.getElementById('root'))
  const servers = ['a', 'b', 'c'].map(id => ({
    id, name: `服务器 ${id}`, host: `${id}.test`, port: 22, user: `user-${id}`, status: 'connected', ownSession: true,
    authType: 'key', upstreamRouteId: id === 'c' ? 'office' : '',
  }))
  const routes = [{ id: 'office', name: '办公入口', hops: [] }]
  const proxies = servers.map(s => ({ ...s, name: `代理 ${s.id}`, type: 'socks5', username: s.user, port: 1080 }))
  const forwards = servers.map((s, i) => ({ id: s.id, name: `转发 ${s.id}`, localPort: 6000 + i,
    remoteHost: `${s.id}.office.test`, remotePort: 8000 + i, serverId: s.id, running: true }))
  const calls = []
  const callbacks = {
    onSave: async payload => payload.id || 'new',
    onStop: async id => calls.push(`stop-${id}`),
    onOpenTerminal: id => calls.push(`open-${id}`),
    onTest: async id => { calls.push(`test-${id}`); return { cancelled: true } },
  }
  const draw = component => flushSync(() => root.render(component))
  const tick = () => new Promise(resolve => setTimeout(resolve, 20))
  const rows = () => [...document.querySelectorAll('tbody tr')]
  const selected = () => document.querySelector('.desktop-detail-heading h2')?.textContent
  const button = text => [...document.querySelectorAll('button')].find(element => element.textContent.trim() === text)
  const click = text => flushSync(() => button(text).click())
  const input = () => document.querySelector('input[type="search"]')
  const key = (target, key, mods = {}) => flushSync(() => target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...mods })))
  const assert = (value, message) => { if (!value) throw new Error(message) }
  const search = value => flushSync(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input(), value)
    input().dispatchEvent(new Event('input', { bubbles: true }))
  })
  const check = async (label, term, action, expected) => {
    key(window, 'f', { ctrlKey: true })
    assert(document.activeElement === input(), `${label}: Ctrl+F missed the search field`)
    key(input(), 'ArrowDown')
    key(document.activeElement, 'End')
    assert(selected() === label + ' c', `${label}: End did not select the last row`)
    key(document.activeElement, 'ArrowUp')
    assert(selected() === label + ' b', `${label}: ArrowUp did not move`)
    key(document.activeElement, 'Home')
    assert(selected() === label + ' a', `${label}: Home did not move`)
    search(term)
    assert(selected() === label + ' b' && rows().length === 1 && rows()[0].dataset.selected === 'true', `${label}: stale selection`)
    click(action)
    await tick()
    assert(calls.at(-1) === expected, `${label}: action affected a hidden item`)
    if (label === '服务器') {
      click('打开终端')
      assert(calls.at(-1) === 'open-b', 'terminal target was hidden')
    }
    search('no such row')
    assert(!selected() && !rows().length && button('编辑').disabled && !button(`删除${label}`), `${label}: empty search still actionable`)
    assert([...document.querySelectorAll('.desktop-toolbar button')].filter(b => ['连接', '启动', '测试', '打开终端'].includes(b.textContent)).every(b => b.disabled), `${label}: action enabled without selection`)
    click('清空搜索')
    assert(selected() === label + ' a' && document.activeElement === input(), `${label}: selection not restored`)
    search('办公入口')
    assert(rows().length === 1 && selected() === label + ' c', `${label}: route filter missed a node`)
    key(input(), 'Enter')
    key(document.activeElement, 'Escape')
    assert(rows().length === 3 && selected() === label + ' c' && document.activeElement === input(), `${label}: Escape lost keyboard selection`)
  }
  const drawServers = list => draw(<ServersPage servers={list} routes={routes} {...callbacks} />)
  drawServers(servers)
  await check('服务器', ' B.TEST:22 User-B ', '停止', 'stop-b')
  search('user-c')
  drawServers(servers.slice(0, 2))
  assert(!rows().length && !selected() && button('打开终端').disabled, 'removed server remained actionable')
  drawServers(servers)
  assert(selected() === '服务器 c', 'server return did not restore selection')
  click('新建服务器')
  const dialogInput = document.querySelector('[role="dialog"] input')
  dialogInput.focus()
  key(window, 'f', { ctrlKey: true })
  assert(document.activeElement === dialogInput, 'Ctrl+F focused the list behind the dialog')
  click('保存服务器')
  await tick()
  assert(!selected() && button('打开终端').disabled, 'save selected an old row while waiting for the new one')
  drawServers([...servers, { ...servers[0], id: 'new', name: '新服务器' }])
  await tick()
  assert(selected() === '新服务器' && !input().value, 'new server hidden by an old filter')
  const drawProxies = list => draw(<ProxiesPage proxies={list} routes={routes} {...callbacks} />)
  drawProxies(proxies)
  await check('代理', 'user-b B.test:1080', '测试', 'test-b')
  search('1080')
  click('新建代理')
  drawProxies([{ ...proxies[0], name: '新代理', id: 'new' }, ...proxies])
  click('保存代理')
  await tick()
  assert(selected() === '新代理' && input().value === '1080', 'matching filter unnecessarily cleared')
  const drawForwards = list => draw(<ForwardsPage forwards={list} servers={servers} routes={routes} {...callbacks} />)
  drawForwards(forwards)
  await check('转发', '6001 B.office.test:8001', '停止', 'stop-b')
  search('服务器 b')
  assert(rows().length === 1 && selected() === '转发 b', 'resolved server name not searchable')
  click('新建转发')
  click('保存转发')
  await tick()
  drawForwards([...forwards, { ...forwards[0], id: 'new', name: '新转发' }])
  await tick()
  assert(selected() === '新转发' && !input().value, 'new forwarding rule not selected')
  draw(<LogsPage logs={[{ id: '1', time: '09:01', level: 'INFO', source: 'app', text: '启动完成' }]} />)
  key(window, 'f', { ctrlKey: true })
  assert(input() && document.activeElement === input(), 'Ctrl+F did not reach log search')
  search('no matches')
  assert(!rows().length, 'log search did not filter')
  key(input(), 'Escape')
  assert(!input().value && rows().length === 1, 'Escape did not reset the log search')
  root.unmount()
  return ['server filtering, stop and terminal targets, remove and restore', 'proxy username, host, test target', 'forward ports, remote address, server and entry chain', 'Ctrl+F, Escape, arrows and empty targets on all three pages', 'save selects the returned ID with either refresh order and retains matching filters', 'log search and Escape']
}
