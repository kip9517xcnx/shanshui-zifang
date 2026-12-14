import React from 'react'
import { createRoot } from 'react-dom/client'
import { flushSync } from 'react-dom'
import { useBrowserLaunchTimes } from '../src/hooks/useBrowserLaunchTimes'
import { BrowsersPage } from '../src/pages/BrowsersPage'
import '../src/crystal.css'

export async function run() {
  const sites = Array.from({ length: 2001 }, (_, i) => ({
    id: String(i + 1), name: '站点 ' + (i + 1), url: 'https://example.test/path/' + (i + 1), keepLogin: false,
  }))
  const hostKey = 'brw_' + 'abc12345'.repeat(6)
  const large = { id: 'large', name: '大型收藏', status: 'idle', localOnly: true, sites, hostKey }
  const small = { ...large, id: 'small', name: '另一浏览器', sites: sites.slice(0, 2) }
  const opened = []
  const deleted = []
  const root = createRoot(document.getElementById('root'))
  function Fixture({ browsers, windows, pending, visible }) {
    const [selected, setSelected] = React.useState(null)
    const launchTimes = useBrowserLaunchTimes(windows, pending)
    if (!visible) return null
    return <BrowsersPage browsers={browsers} routes={[]} selectedId={selected} onSelect={setSelected}
      windows={windows} pending={pending} launchTimes={launchTimes} onOpen={async (...args) => { opened.push(args) }}
      onDeleteSite={async id => { deleted.push(id) }} />
  }
  const draw = (browsers, windows = {}, pending = [], visible = true) => flushSync(() => root.render(
    <Fixture visible={visible} browsers={browsers} windows={windows} pending={new Set(pending)} />))
  const rows = () => [...document.querySelectorAll('.desktop-site-row')]
  const assert = (value, message) => { if (!value) throw new Error(message) }
  const click = async el => {
    assert(el, 'missing button')
    flushSync(() => el.click())
    await new Promise(resolve => setTimeout(resolve, 0))
  }
  const search = () => document.querySelector('input[aria-label="搜索站点名称或网址"]')
  const enter = value => flushSync(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(search(), value)
    search().dispatchEvent(new Event('input', { bubbles: true }))
  })
  const start = performance.now()
  draw([large, small])
  const initial = rows().length
  const elapsed = Math.round(performance.now() - start)
  assert(initial === 20, 'initially rendered ' + initial + ' of 2001 rows in ' + elapsed + 'ms')
  const keyField = document.querySelector('.browser-host-key')
  const style = getComputedStyle(keyField)
  assert(keyField.title === hostKey && keyField.scrollWidth > keyField.clientWidth &&
    keyField.offsetHeight === parseFloat(style.lineHeight) && style.textOverflow === 'ellipsis', 'long browser identity should fit a single line and have a full tooltip')
  const selection = document.getSelection()
  selection.selectAllChildren(keyField)
  assert(style.userSelect === 'all' && selection.toString() === hostKey, 'selecting a clipped identity lost characters')
  selection.removeAllRanges()
  const next = () => document.querySelector('button[aria-label="下一页站点"]')
  await click(next())
  assert(rows()[0].textContent.includes('站点 21'), 'second page did not advance')
  await click(rows()[0].querySelector('.desktop-site-open'))
  assert(opened[0]?.join('|') === ['large', sites[20].url, sites[20].name, sites[20].id].join('|'), 'opened the wrong site')
  enter('  PATH/2001  ')
  assert(rows().length === 1 && rows()[0].textContent.includes('站点 2001'), 'search missed an off-page URL')
  await click(rows()[0].querySelector('button[title="编辑站点"]'))
  let dialog = document.querySelector('[role="dialog"]')
  assert([...dialog.querySelectorAll('input')].some(input => input.value === sites[2000].url), 'edited the wrong site')
  await click(dialog.querySelector('.modal-close') || [...dialog.querySelectorAll('button')].find(b => b.textContent === '取消'))
  await click(rows()[0].querySelector('button[title="删除站点"]'))
  dialog = document.querySelector('[role="dialog"]')
  await click([...dialog.querySelectorAll('button')].find(b => b.textContent === '删除'))
  assert(deleted[0] === '2001', 'deleted the wrong site')
  enter('没有匹配')
  assert(rows().length === 0, 'unmatched search still rendered rows')
  enter('')
  draw([{ ...large, sites: sites.slice(0, 21) }, small])
  await click(next())
  assert(rows().length === 1, 'incorrect size of final page')
  draw([{ ...large, sites: sites.slice(0, 20) }, small])
  assert(rows().length === 20 && !next(), 'page left empty after last site removed')
  draw([large, small])
  enter('站点 1500')
  assert(rows().length === 1 && rows()[0].textContent.includes('站点 1500'), 'name search failed')
  await click(document.querySelectorAll('.desktop-row-button')[1])
  assert(rows().length === 2 && !search(), 'filter leaked into another browser')
  draw([large, small], { small: 'starting', large: 'open' })
  const primary = () => document.querySelector('.desktop-toolbar .btn-primary')
  assert(primary().disabled && rows()[0].querySelector('.desktop-site-open').disabled, 'duplicate launch enabled')
  await click(document.querySelectorAll('.desktop-row-button')[0])
  assert(!primary().disabled && primary().textContent.includes('切换到窗口'), 'open window not distinguished from a launch')
  draw([large, small])
  assert(!primary().disabled && primary().textContent.includes('打开浏览器'), 'closed window still shown as open')
  let lookup = document.querySelector('.browser-lookup input')
  const filter = value => flushSync(() => {
    Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(lookup, value)
    lookup.dispatchEvent(new Event('input', { bubbles: true }))
  })
  const key = (target, key, extra = {}) => flushSync(() => {
    target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true, ...extra }))
  })
  key(window, 'f', { ctrlKey: true })
  assert(document.activeElement === lookup, 'Ctrl+F did not reach the instance lookup')
  filter('pAtH/2001')
  assert(rows().length === 1 && !next() && rows()[0].textContent.includes('站点 2001'), 'global lookup missed a late page')
  key(lookup, 'Enter')
  assert(document.activeElement === rows()[0].querySelector('.desktop-site-open') && opened.length === 1, 'search launched a site without confirming its instance')
  filter('no match')
  assert(primary().disabled && !rows().length, 'empty result retained a launch target')
  key(lookup, 'Escape')
  assert(lookup.value === '' && rows().length === 20, 'Escape did not restore the selected browser')
  key(lookup, 'ArrowDown')
  key(document.activeElement, 'End')
  assert(rows().length === 2 && document.activeElement.textContent === small.name, 'keyboard selection and details diverged')
  key(document.activeElement, 'Enter')
  assert(opened.at(-1)[0] === 'small', 'keyboard launched the wrong instance')
  draw([large, { ...small, name: large.name, routeName: '演示链路', localOnly: false }])
  const names = () => [...document.querySelectorAll('.browser-table .desktop-row-button')].map(el => el.textContent)
  assert(new Set(names()).size === 2, 'identically named instances cannot be distinguished')
  filter('演示链路')
  assert(names().length === 1 && names()[0].includes('small'), 'search by route did not preserve identity')
  filter('')
  const instances = [large, small]
  draw(instances)
  filter(large.name)
  await click(primary())
  filter('')
  assert(document.querySelector('.desktop-detail-heading h2').textContent === large.name,
    'Clearing search after a toolbar launch switched back to the previous browser')
  const activity = () => document.querySelector('.browser-opening')
  draw(instances, {}, ['large'])
  const openedBefore = opened.length
  const first = document.querySelector('.browser-table tbody tr')
  key(first.querySelector('.desktop-row-button'), 'Enter')
  first.dispatchEvent(new MouseEvent('dblclick', { bubbles: true }))
  await click(primary())
  await click(rows()[0].querySelector('.desktop-site-open'))
  assert(opened.length === openedBefore && activity()?.textContent.includes('正在打开'), 'Pending request repeated or missing feedback')
  draw(instances, { large: 'starting' }, ['large'])
  assert(activity()?.textContent.includes('正在启动窗口'), 'Window startup did not update the pending action')
  filter('no match')
  assert(!activity(), 'An empty filter retained a launch status')
  filter(small.name)
  assert(!activity() && !primary().disabled, 'A different browser inherited the previous opening state')
  await new Promise(resolve => setTimeout(resolve, 1100))
  filter('')
  assert(/已等待 [1-9]\d* 秒/.test(activity()?.textContent), 'Filtering reset elapsed time for the active browser')
  draw(instances, { large: 'starting' }, ['large'], false)
  assert(!document.querySelector('.browser-workspace'), 'Browser management page did not unmount')
  await new Promise(resolve => setTimeout(resolve, 1050))
  draw(instances, { large: 'starting' })
  await new Promise(resolve => setTimeout(resolve, 0))
  assert(Number(activity()?.querySelector('[role=timer]')?.textContent.match(/\d+/)?.[0]) >= 2,
    'Leaving the page reset the timer during the handoff to the window host')
  lookup = document.querySelector('.browser-lookup input')
  filter('PATH/2001')
  key(lookup, 'Enter')
  assert(document.activeElement === document.querySelector('.browser-table .desktop-row-button'), 'A disabled site trapped focus in search during startup')
  filter('')
  draw([{ ...large, error: '连接超时' }, small])
  assert(!activity() && !primary().disabled && document.querySelector('[role=alert]')?.textContent.includes('连接超时'),
    'A failed opening kept the timer or prevented retry')
  await click(primary())
  assert(opened.length === openedBefore + 1 && opened.at(-1)[0] === large.id, 'Retry did not open the original browser')
  draw(instances, { large: 'starting' })
  assert(activity() && !activity().querySelector('[role=timer]'), 'Retry reused the prior launch time')
  draw(instances, { large: 'open' })
  assert(!activity() && primary().textContent.includes('切换到窗口'), 'Completion left stale opening feedback')
  const editBrowser = () => [...document.querySelectorAll('.desktop-toolbar button')].find(b => b.textContent === '编辑')
  const routeControl = () => [...document.querySelectorAll('[role=dialog] .field')].find(field => field.textContent.includes('绑定链路')).querySelector('select')
  draw([{ ...small, fixedLocal: true, routeId: 'invalid' }])
  await click(editBrowser())
  assert(routeControl().disabled && routeControl().value === '', 'reserved local identity offered an external route')
  await click(document.querySelector('[role=dialog] button[aria-label=关闭]'))
  draw([small])
  await click(editBrowser())
  assert(!routeControl().disabled, 'normal unbound browser could not change route')
  root.unmount()
  return ['Single-line identity with full tooltip and selection', '2,001 sites rendered as 20 rows (' + elapsed + ' ms on first mount)', 'URL and name filtering, empty result and page boundaries', 'Opening, editing and deleting the filtered site', 'Browser switch resets search', 'Open, starting and closed windows', 'Cross-page site and route lookup, keyboard and duplicate names', 'Filtered launch identity, duplicate protection, failure and retry', 'Elapsed time survives management page remount and resets on retry', 'Reserved and ordinary local browser editing']
}
