import React, { useState } from 'react'
import { createRoot } from 'react-dom/client'
import { WalletPage } from '../src/wallet/WalletPage'
import { activityKey, direction } from '../src/wallet/AssetActivity'
import { NoticeContext } from '../src/components/Toast'
import '../src/crystal.css'

const owner = '0x' + '11'.repeat(20), sender = '0x' + '22'.repeat(20)
const token = '0x' + '33'.repeat(20), emptyToken = '0x' + '44'.repeat(20)
const assets = [
  { Symbol: 'BNB', Contract: '', Name: 'BNB', Source: '', Decimals: 18 },
  { Symbol: 'USDT', Contract: token, Name: 'USDT', Source: '测试', Decimals: 18 },
  { Symbol: 'TEST', Contract: emptyToken, Name: '空资产', Source: '测试', Decimals: 18 },
]
const bsc = { ID: 'bsc', Name: 'BNB Smart Chain', Native: 'BNB', Assets: assets }
const polygon = { ID: 'polygon', Name: 'Polygon PoS', Native: 'POL', Assets: [{ ...assets[0], Symbol: 'POL' }] }
const record = (n, asset, amount) => ({
  Hash: '0x' + n.toString(16).padStart(64, '0'), From: sender, To: owner, Asset: asset,
  Amount: String(amount), At: 1_700_000_000_000 - n * 1000, Height: 5000 - n, Event: '1', State: 'confirmed',
})
const rows = Array.from({ length: 47 }, (_, i) => record(i + 1, i % 2 ? token : 'native', 100 + i))
// Older token transfers acquire an event index during archive backfill.
Object.assign(rows[23], { Event: '', State: 'included' })
const recipient = '0x' + 'AB'.repeat(20)
Object.assign(rows[42], { From: owner, To: recipient, Local: true, State: 'pending' })
Object.assign(rows[43], { From: owner, To: owner })
Object.assign(rows[44], { From: owner, To: recipient, Kind: 'approval' })
const otherAccount = record(80, 'native', 820), otherNetwork = record(90, 'native', 930)
const passed = [], requests = [], notices = []
const copied = []
window.walletTestCopy = value => copied.push(value)
const browserRoutes = [{ id: 'route-a', name: '甲链路' }, { id: 'route-b', name: '乙链路' }]
const localBrowser = { id: 'local', name: '仅本机', localOnly: true }
const browserA = { id: 'a', name: '甲浏览器', routeId: 'route-a' }
const browserB = { id: 'b', name: '乙浏览器', routeId: 'route-b' }
const browserOpens = []
let setBrowsers, holdLink, releaseLink, rejectLink, browserResult
async function openBrowser(id, url) {
  browserOpens.push({ id, url })
  if (browserResult === 'error') throw Error('浏览器启动失败')
  if (browserResult === 'cancel') return
}
let account = 1, network = 'bsc', at = 1000, paymentsRevision = '1', online = true, triggerTarget, tickView, holdNextPage, held, rejectNextPage
let historyComplete = true
let scanIssues = {}
let incomingThrough = 5000
let historyRevision = 1
const scopedRows = (a, n) => n === 'polygon' ? [otherNetwork] : a === 2 ? [otherAccount] : rows
const view = () => ({
  ...scanIssues,
  Open: { ID: 'qa-wallet', Name: '测试钱包' }, Accounts: [{ ID: 'qa-wallet', Name: '测试钱包' }], Number: account, Count: 2,
  Catalog: [bsc, polygon], Network: network, Addresses: { EVM: owner, TRON: '' }, Payments: [], PaymentsRevision: paymentsRevision,
  RouteID: 'qa', RouteState: online ? 'ready' : 'offline', Syncing: false, ExplorerAvailable: true, HistoryAvailable: true,
  ArchiveComplete: historyComplete, ArchiveEarliestAt: historyComplete ? rows.at(-1).At : 0,
  Snapshot: { Balances: {}, HistoryAt: at, HistoryRevision: historyRevision, History: scopedRows(account, network).slice(0, 5), HistoryTotal: scopedRows(account, network).length,
    MonitorCheckedAt: 1_700_000_000_000, ArchiveCheckedAt: 1_700_000_010_000,
    Through: 5000, HistoryStart: 4000, IncomingStart: 3000,
    IncomingThrough: account === 1 && network === 'bsc' ? incomingThrough : 5000, IncomingArchiveThrough: 1000 },
})
const sleep = ms => new Promise(resolve => setTimeout(resolve, ms))
const assert = (value, why) => { if (!value) throw Error(why) }
async function until(check, why) {
  for (let i = 0; i < 140; i++) { if (check()) return; await sleep(15) }
  throw Error(why + '\n' + document.body.innerText.slice(-1500) + '\nLast commands: ' + JSON.stringify(requests.slice(-3)))
}
function page(q) {
  const search = q.Search?.trim().toLowerCase()
  const types = { in: '转入', out: '转出', self: '自转', approval: '授权变更' }
  const filtered = scopedRows(q.Number, q.Network).filter(r =>
    (!q.Asset || r.Asset === q.Asset) && (!q.Direction || types[q.Direction] === direction(r, owner, false)) &&
    (!search || [r.From, r.To, r.Hash].some(id => id.toLowerCase().includes(search))))
  const focus = filtered.findIndex(r => activityKey(r) === q.FocusKey ||
    (q.FocusKey?.startsWith('legacy/') && activityKey({ ...r, Local: false, Event: '' }) === q.FocusKey))
  const lastOffset = Math.max(0, Math.floor((filtered.length - 1) / q.Limit)) * q.Limit
  const offset = focus >= 0 ? Math.floor(focus / q.Limit) * q.Limit : Math.min(q.Offset || 0, lastOffset)
  return { Open: view().Open, Number: q.Number, Network: q.Network, Asset: q.Asset || '', Offset: offset,
    History: filtered.slice(offset, offset + q.Limit), Total: filtered.length, FocusKey: focus < 0 ? '' : activityKey(filtered[focus]) }
}
window.walletTestStream = () => {
  const socket = { OPEN: 1, readyState: 1, close() {}, send(raw) {
    const q = JSON.parse(raw)
    requests.push(q)
    const reply = (value, error) => queueMicrotask(() => socket.onmessage?.({ data: new TextEncoder().encode(JSON.stringify({ Seq: q.Seq, Value: value, Error: error })).buffer }))
    switch (q.Action) {
      case 'view': return reply(view())
      case 'summary-view': {
        const summary = view()
        delete summary.Payments
        delete summary.Snapshot.History
        return reply(summary)
      }
      case 'network': network = q.Network; return reply(view())
      case 'select-account': account = q.Number; return reply(view())
      case 'retry': {
        assert(q.Hash === rows[1].Hash && q.PIN === '123456', 'Replayed a different transaction')
        return reply({ ...view(), Transfer: { Hash: q.Hash, Asset: token, State: 'pending' } })
      }
      case 'transaction-page': {
        assert(q.ID === 'qa-wallet' && q.Network === network && q.Number === account && q.Limit === 20, 'Invalid wallet page scope: ' + raw)
        const result = page(q)
        if (rejectNextPage) { rejectNextPage = false; return reply(null, '暂时无法读取交易记录') }
        if (holdNextPage) { holdNextPage = false; held = () => reply(result); return }
        return reply(result)
      }
      case 'reset-history': historyComplete = false; return reply(view())
      case 'explore-transaction': return reply(true)
      case 'transaction-explorer-url': {
        assert(q.ID === 'qa-wallet' && q.Number === account && q.Network === network, 'Wrong transaction scope')
        assert(!q.BrowserID && !q.RouteID && !q.URL, 'Browser selection leaked to wallet service')
        if (rejectLink) return reply(null, '钱包、账户或网络已切换')
        const resolve = () => reply('https://bscscan.com/tx/' + q.Hash)
        if (holdLink) { releaseLink = resolve; return }
        return resolve()
      }
      default: throw Error('Unexpected command ' + q.Action)
    }
  }}
  queueMicrotask(() => socket.onopen?.())
  return socket
}
const root = createRoot(document.querySelector('#root'))
function Fixture() {
  const [target, setTarget] = useState(null)
  const [browsers, updateBrowsers] = useState([localBrowser])
  triggerTarget = setTarget
  setBrowsers = updateBrowsers
  return <main className="main" style={{ height: '100vh' }}><NoticeContext.Provider value={message => notices.push(message)}>
    <WalletPage target={target} clearTarget={() => setTarget(null)} routes={browserRoutes} ensureRoute={async () => true}
      browsers={browsers} openBrowser={openBrowser} />
  </NoticeContext.Provider></main>
}
const list = () => document.querySelector('[aria-label="钱包列表"]')
const tableRows = () => [...document.querySelectorAll('table[aria-label="钱包交易记录"] tbody tr')]
const pager = () => document.querySelector('[aria-label="交易记录分页"]')
const button = (label, within = document) => [...within.querySelectorAll('button')].find(b => b.textContent.trim() === label || b.getAttribute('aria-label') === label || b.title === label)
function press(label, within) {
  const b = button(label, within)
  assert(b && !b.disabled, 'Unavailable action ' + label)
  b.click()
}
const searchBox = () => document.querySelector('input[aria-label="搜索交易编号或地址"]')
function search(value) {
  const field = searchBox()
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(field, value)
  field.dispatchEvent(new Event('input', { bubbles: true }))
}
function filterType(value) {
  const field = document.querySelector('select[aria-label="筛选交易类型"]')
  field.value = value
  field.dispatchEvent(new Event('change', { bubbles: true }))
}
function filter(value) {
  const field = document.querySelector('select[aria-label="筛选交易资产"]')
  assert(field, 'Missing transaction asset filter')
  field.value = value
  field.dispatchEvent(new Event('change', { bubbles: true }))
}
async function checkPage(current, total, expected, expectedCount) {
  const pageLabel = new RegExp(current + '\\s*/\\s*' + total)
  await until(() => pager() && (total === 1 || pageLabel.test(pager().textContent)) && tableRows().length === expected.length &&
    tableRows().every((tr, i) => tr.textContent.includes(expected[i].Amount + ' ')), 'Incorrect page ' + current + '/' + total)
  assert(pager().textContent.replace(/\s/g, '').includes('共' + expectedCount + '条'), 'Wrong filtered total')
  if (total > 1) {
    assert(button('上一页', pager()).disabled === (current === 1), 'Previous-page boundary')
    assert(button('下一页', pager()).disabled === (current === total), 'Next-page boundary')
  }
  assert(!/已查区块|已查 区块|已同步至区块|早期入账 ·|已查至该网络历史起点|显示更多已同步记录|上次同步/.test(list().innerText), 'List still displays scan diagnostics')
}
async function releasePage() {
  await until(() => held, 'Expected a delayed transaction page')
  await new Promise(requestAnimationFrame)
  held()
  held = undefined
}
async function checkPageFocus() {
  await until(() => pager()?.contains(document.activeElement) ||
    tableRows().some(row => row.dataset.selected === 'true' && row.contains(document.activeElement)),
    'Pagination lost focus after the new page arrived')
}
function checkReceipt(index, expected) {
  assert(tableRows()[index].dataset.selected === 'true', 'The selected transaction moved to a different row')
  assert(button('复制交易编号')?.parentElement.textContent === expected.Hash, 'Details show a different transaction')
  const before = copied.length
  press('复制交易编号')
  assert(copied.length === before + 1 && copied.at(-1) === expected.Hash, 'Copied the wrong transaction ID after a refresh')
}
async function chooseMenu(label, item) {
  const menu = document.querySelector('button[aria-label^="' + label + '，"]')
  assert(menu && !menu.disabled, 'Missing ' + label)
  menu.click()
  await until(() => document.querySelector('[role="menu"]'), 'Menu did not open')
  const choice = [...document.querySelectorAll('[role="menuitemradio"], [role="menuitem"]')].find(b => b.querySelector('.wallet-menu-name')?.textContent === item)
  assert(choice, 'Missing menu option ' + item)
  choice.click()
}

async function checkExplorer(row) {
  const systemOpens = () => requests.filter(q => q.Action === 'explore-transaction').length
  const menuReady = () => document.querySelector('button[aria-label="选择浏览器，查看链上详情"]:enabled')
  const allBrowsers = [localBrowser, browserA, browserB, { id: 'orphan', name: '失效链路', routeId: 'gone' },
    { id: 'c', name: '同名浏览器', routeId: 'route-a' }, { id: 'd', name: '同名浏览器', routeId: 'route-a' }]
  setBrowsers(undefined)
  await until(() => button('使用系统浏览器查看')?.disabled, 'System action exposed before the browser list loaded')
  setBrowsers(allBrowsers)
  await until(menuReady, 'Missing explorer menu')
  press('查看链上详情')
  await until(() => button('乙浏览器'), 'Missing a bound browser')
  assert(!button('仅本机') && !button('失效链路') && button('乙浏览器').title.includes('乙链路'), 'Incorrect browser destinations')
  assert(button('同名浏览器 · c') && button('同名浏览器 · d'), 'Same-name browsers sharing a route are indistinguishable')
  button('乙浏览器').dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
  await until(() => !button('乙浏览器'), 'Escape did not close the browser menu')
  assert(systemOpens() === 1 && !browserOpens.length && !requests.some(q => q.Action === 'transaction-explorer-url'), 'Menu dismissal opened a link')
  await chooseMenu('选择浏览器', '乙浏览器')
  await until(() => browserOpens.length === 1 && menuReady(), 'Selected browser did not receive a link')
  assert(browserOpens[0].id === 'b' && browserOpens[0].url === 'https://bscscan.com/tx/' + row.Hash && systemOpens() === 1, 'Wrong browser or transaction')
  passed.push('local-only browser keeps the system action, bound browser opens the selected receipt on its own route')

  browserResult = 'cancel'
  await chooseMenu('选择浏览器', '甲浏览器')
  await until(() => browserOpens.length === 2 && menuReady(), 'Canceled launch left the action busy')
  browserResult = 'error'
  await chooseMenu('选择浏览器', '乙浏览器')
  await until(() => notices.at(-1) === '浏览器启动失败' && menuReady(), 'Launch failure missing')
  browserResult = undefined
  rejectLink = true
  await chooseMenu('选择浏览器', '乙浏览器')
  await until(() => notices.at(-1) === '钱包、账户或网络已切换' && menuReady(), 'Rejected link lost its error')
  rejectLink = false
  holdLink = true
  await chooseMenu('选择浏览器', '乙浏览器')
  await until(() => releaseLink, 'Expected pending transaction link')
  setBrowsers([localBrowser])
  await until(() => button('查看链上详情（系统浏览器）')?.disabled, 'Deleted browser still available')
  holdLink = false
  releaseLink()
  await until(() => notices.at(-1)?.includes('浏览器或绑定链路已变更'), 'Removed destination did not invalidate a pending link')
  assert(browserOpens.map(b => b.id).join() === 'b,a,b' && systemOpens() === 1, 'Failure or cancellation redirected a transaction')
  setBrowsers(allBrowsers)
  await until(menuReady, 'Browser list did not recover')
  await chooseMenu('选择浏览器', '系统浏览器（使用其网络与资料）')
  await until(() => systemOpens() === 2 && menuReady(), 'Explicit system choice did not open')
  assert(requests.at(-1).Hash === row.Hash && browserOpens.length === 3, 'Explicit system choice leaked to another instance')
  passed.push('canceled, failed, rejected and stale launches never switch browser, explicit system choice supported')
}

export async function run() {
  const original = window.setInterval.bind(window)
  window.setInterval = (callback, delay, ...args) => delay === 2200 ? (tickView = callback, 0) : original(callback, delay, ...args)
  root.render(<Fixture />)
  await until(() => button('交易记录'), 'Wallet did not open')
  press('交易记录')
  await checkPage(1, 3, rows.slice(0, 20), 47)
  window.dispatchEvent(new KeyboardEvent('keydown', { key: 'f', ctrlKey: true, cancelable: true }))
  assert(document.activeElement === searchBox(), 'Ctrl+F did not reach transaction search')
  passed.push('Ctrl+F focuses the local ledger search')
  const startPoll = requests.length
  at++ // A verified empty range advances scan time but leaves the same rows.
  tickView(); await until(() => requests.slice(startPoll).some(q => q.Action === 'summary-view'), 'Full wallet view requested while reading history')
  await sleep(30)
  assert(!requests.slice(startPoll).some(q => q.Action === 'transaction-page'), 'Unchanged poll reread the page')
  paymentsRevision = '2'; tickView()
  await until(() => requests.slice(startPoll).some(q => q.Action === 'transaction-page'), 'Changed payment status did not refresh the page')
  passed.push('history polling requests a compact summary and refreshes only on ledger changes')
  const main = document.querySelector('main')
  for (const [theme, width] of [['light', 1040], ['dark', 780]]) {
    document.documentElement.dataset.theme = theme
    main.style.width = width + 'px'
    main.style.height = '480px'
    const scroll = document.querySelector('.wallet-history-scroll')
    const before = pager().getBoundingClientRect()
    scroll.scrollTop = scroll.scrollHeight
    assert(scroll.scrollTop > 0, 'Rows should scroll independently on a short window')
    const after = pager().getBoundingClientRect()
    assert(Math.abs(after.top - before.top) < 2 && after.bottom <= main.getBoundingClientRect().bottom + 2, theme + ' pagination must remain visible')
    assert(pager().scrollWidth <= pager().clientWidth + 2, 'Pagination overflows at ' + width)
    const bar = document.querySelector('.wallet-list-bar')
    assert(bar.scrollWidth <= bar.clientWidth + 1 && scroll.scrollWidth <= scroll.clientWidth + 1, 'History controls overflow at ' + width)
    scroll.scrollTop = 0
    const layout = () => ['.wallet-selectors', '.wallet-list-bar', '.wallet-tabs', '.desktop-list-content table', '.desktop-detail-pane'].map(selector => {
      const { x, y, width } = main.querySelector(selector).getBoundingClientRect()
      return [x, y, width]
    })
    const historyLayout = layout()
    press('资产')
    await until(() => main.querySelector('.wallet-assets'), 'Asset view missing')
    assert(JSON.stringify(layout()) === JSON.stringify(historyLayout), 'Switching wallet tabs shifted the workspace at ' + width)
    press('交易记录')
    await checkPage(1, 3, rows.slice(0, 20), 47)
  }
  passed.push('asset and transaction lists keep the same toolbar, table and details positions at both widths')
  passed.push('pager stays visible while the transaction table scrolls in light and dark layouts')
  press('下一页', pager()); await checkPage(2, 3, rows.slice(20, 40), 47)
  const firstOnSecondPage = rows[20]
  const newRows = Array.from({ length: 20 }, (_, i) => ({ ...record(100 + i, 'native', 900 + i), At: rows[0].At + (20 - i) * 1000 }))
  rows.unshift(...newRows); at++; historyRevision++; tickView()
  await checkPage(3, 4, rows.slice(40, 60), 67)
  assert(document.querySelector('[aria-label="钱包详情"]').innerText.includes(firstOnSecondPage.Hash), 'Background insert displaced the default row on a deeper page')
  rows.splice(0, newRows.length); at++; historyRevision++; tickView()
  await checkPage(2, 3, rows.slice(20, 40), 47)
  passed.push('a deeper page keeps its original first transaction when background inserts cross a full page')
  tableRows()[3].click()
  await until(() => document.querySelector('[aria-label="钱包详情"]').innerText.includes(rows[23].Hash), 'Selected transaction not shown')
  const requestCount = requests.length
  for (const label of ['代币合约', '付款地址', '收款地址', '交易编号']) press('复制' + label)
  await until(() => copied.length === 4, 'Receipt copy did not reach the clipboard')
  assert(copied.join() === [token, sender, owner, rows[23].Hash].join(), 'Receipt copied a shortened or unrelated value')
  assert(requests.length === requestCount, 'Copying transaction details made a request')
  const hashField = button('复制交易编号').parentElement
  assert(hashField.scrollWidth <= hashField.clientWidth + 1 && hashField.getBoundingClientRect().height < 30,
    'Transaction ID overflowed the compact detail pane')
  passed.push('compact transaction details copy the complete contract, sender, recipient and hash locally')
  press('使用系统浏览器查看')
  const details = requests.at(-1)
  assert(details.Action === 'explore-transaction' && details.Hash === rows[23].Hash && details.Number === 1 && details.Network === 'bsc', 'Wrong explorer request')
  await checkExplorer(rows[23])
  const legacyKey = activityKey(rows[23])
  rows[23] = { ...rows[23], Event: '7', State: 'confirmed' }
  historyRevision++; tickView()
  await until(() => tableRows()[3]?.textContent.includes('已确认'), 'Legacy transfer did not refresh')
  assert(requests.some(q => q.FocusKey === legacyKey), 'Background refresh missed the selected legacy transfer')
  checkReceipt(3, rows[23])
  for (let refresh = 0; refresh < 2; refresh++) {
    const start = requests.length
    holdNextPage = true
    historyRevision++; tickView()
    await until(() => held, 'Expected another refresh of the indexed transfer')
    assert(requests.at(-1).FocusKey === activityKey(rows[23]), 'A later refresh reused the legacy focus key')
    await releasePage()
    await sleep(40)
    checkReceipt(3, rows[23])
    assert(requests.slice(start).filter(q => q.Action === 'transaction-page').length === 1,
      'An indexed transfer required an unnecessary extra page request')
  }
  passed.push('backfilling a token event index preserves the selected transaction and its new key across later refreshes')

  const samePageStart = requests.length
  holdNextPage = true
  historyRevision++; tickView()
  await until(() => held, 'Expected an in-flight refresh on the same page')
  tableRows()[7].click()
  await until(() => button('复制交易编号')?.parentElement.textContent === rows[27].Hash, 'New same-page selection was ignored')
  await releasePage()
  await sleep(40)
  checkReceipt(7, rows[27])
  assert(requests.slice(samePageStart).filter(q => q.Action === 'transaction-page').length === 1,
    'A selection already on the returned page triggered another request')
  passed.push('a selection changed during a refresh stays selected without requesting its current page again')

  holdNextPage = true
  button('下一页', pager()).focus()
  press('下一页', pager()); await releasePage()
  await checkPage(3, 3, rows.slice(40), 47)
  await checkPageFocus()
  holdNextPage = true
  button('上一页', pager()).focus()
  press('上一页', pager())
  await until(() => held, 'Expected a pending previous page')
  searchBox().focus()
  await releasePage()
  await checkPage(2, 3, rows.slice(20, 40), 47)
  await new Promise(requestAnimationFrame)
  assert(document.activeElement === searchBox(), 'A delayed page stole focus from the search field')
  passed.push('20-row pages, last page, previous/next boundaries and selected transaction details')
  const key = (target, key) => target.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }))
  const rowAt = index => tableRows()[index].querySelector('button')
  rowAt(0).focus()
  for (const [name, index] of [['End', 19], ['ArrowUp', 18], ['Home', 0], ['ArrowDown', 1]]) {
    key(document.activeElement, name)
    await until(() => document.activeElement === rowAt(index) && rowAt(index).getAttribute('aria-pressed') === 'true',
      'Wallet keyboard navigation did not select the correct row for ' + name)
    const row = tableRows()[index]
    assert(row.getBoundingClientRect().top >= row.closest('table').tHead.getBoundingClientRect().bottom - 1,
      'Selected transaction scrolled behind the table header')
    assert(button('复制交易编号').parentElement.textContent === rows[20 + index].Hash, 'Keyboard selection left stale details')
  }
  passed.push('transaction keyboard navigation keeps the selected receipt and details aligned')
  rejectNextPage = true
  historyRevision++; tickView()
  await until(() => list().querySelector('[role="alert"]'), 'Background page failure not reported')
  assert(button('复制交易编号')?.parentElement.textContent === rows[21].Hash, 'Background reread discarded the selected receipt')
  historyRevision++; tickView()
  await until(() => !list().querySelector('[role="alert"]'), 'Background page retry did not recover')
  assert(button('复制交易编号')?.parentElement.textContent === rows[21].Hash, 'Retry changed the selected receipt')
  passed.push('background read failure and recovery keep the active receipt selected')

  press('2 / 3', pager())
  const input = () => pager().querySelector('input[aria-label="跳至页码"]')
  await until(input, 'Page jump input did not open')
  input().dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
  await until(() => !input(), 'Escape did not cancel the jump')
  press('2 / 3', pager()); await until(input, 'Page jump unavailable after cancel')
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(input(), '1')
  input().dispatchEvent(new Event('input', { bubbles: true }))
  holdNextPage = true
  input().form.requestSubmit()
  await releasePage()
  await checkPage(1, 3, rows.slice(0, 20), 47)
  await checkPageFocus()
  passed.push('asynchronous paging and direct jumps restore focus unless the user moved it')
  rejectNextPage = true
  button('下一页', pager()).focus()
  press('下一页', pager()); await until(() => list().querySelector('[role="alert"]')?.innerText.includes('暂时无法读取'), 'Page error did not surface')
  await until(() => document.activeElement === button('重试', list()), 'A failed explicit page did not focus its retry action')
  assert(!button('复制交易编号') && !button('查看链上详情') && !button('使用系统浏览器查看') && !tableRows().length,
    'A failed next page left actions for the wrong transaction available')
  const retryStart = requests.length
  holdNextPage = true
  press('重试', list())
  await until(() => held, 'Expected a delayed retry for the failed explicit page')
  assert(requests.at(-1).Offset === 20 && !requests.at(-1).FocusKey, 'Retry targeted a different page or the preceding receipt')
  await releasePage()
  await checkPage(2, 3, rows.slice(20, 40), 47)
  await checkPageFocus()
  checkReceipt(0, rows[20])
  await sleep(40)
  assert(requests.slice(retryStart).filter(q => q.Action === 'transaction-page').length === 1, 'Explicit page retry repeated the request')
  passed.push('direct page jump, Escape cancel, read error and retry preserve the intended page and keyboard focus')

  const tokens = rows.filter(r => r.Asset === token)
  filter(token); await checkPage(1, 2, tokens.slice(0, 20), 23)
  press('下一页', pager()); await checkPage(2, 2, tokens.slice(20), 23)
  filter(emptyToken)
  await until(() => tableRows().length === 0 && /暂无|没有/.test(list().querySelector('.desktop-empty')?.textContent || ''), 'Missing empty filtered state')
  filter(''); await checkPage(1, 3, rows.slice(0, 20), 47)
  passed.push('asset filter resets the page, totals follow filter, empty asset clears old rows')

  search(rows[46].Hash.toUpperCase())
  await checkPage(1, 1, [rows[46]], 1)
  assert(document.querySelector('[aria-label="钱包详情"]').innerText.includes(rows[46].Hash), 'Search did not locate an archived row')
  search(recipient.toLowerCase())
  await checkPage(1, 1, [rows[42], rows[44]], 2)
  filterType('out'); await checkPage(1, 1, [rows[42]], 1)
  assert(tableRows()[0].innerText.includes('−142') && tableRows()[0].innerText.includes('0xABAB'), 'Wrong outgoing direction or peer')
  filterType('approval'); await checkPage(1, 1, [rows[44]], 1)
  filterType('in')
  await until(() => button('清除筛选') && !pager() && !tableRows().length, 'Empty search exposed old rows')
  press('清除筛选'); await checkPage(1, 3, rows.slice(0, 20), 47)
  await until(() => !searchBox().value, 'Clearing all filters did not reset the input')
  filterType('self'); await checkPage(1, 1, [rows[43]], 1)
  filterType('in')
  const incoming = rows.filter(r => r.From !== owner)
  await checkPage(1, 3, incoming.slice(0, 20), incoming.length)
  search(sender.slice(-7)); await until(() => requests.at(-1).Search === sender.slice(-7), 'Incomplete address was not searched')
  press('下一页', pager()); await checkPage(2, 3, incoming.slice(20, 40), incoming.length)
  filter(token)
  const incomingTokens = incoming.filter(r => r.Asset === token)
  await checkPage(1, 2, incomingTokens.slice(0, 20), incomingTokens.length)
  assert(requests.at(-1).Search && requests.at(-1).Direction === 'in', 'Asset filter lost search criteria')
  searchBox().dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }))
  await until(() => !searchBox().value && !requests.at(-1).Search, 'Escape did not clear search')
  filterType(''); filter(''); await checkPage(1, 3, rows.slice(0, 20), 47)
  passed.push('hash and address search span all pages and combine with asset and transfer types')

  assert(!button('同步更早记录') && button('刷新').title.includes('历史已补齐'), 'Archive progress belongs in the refresh tooltip')
  const priorNotices = notices.length
  const beforeProgress = requests.length
  incomingThrough = 4980; tickView()
  await until(() => button('刷新').title.includes('区块 4980'), 'Stablecoin cursor lag was hidden')
  assert(button('刷新').title.includes('区块 5000') && button('刷新').title.includes('稳定币入账'), 'Independent monitoring positions were conflated')
  incomingThrough = 5000; tickView()
  await until(() => !button('刷新').title.includes('区块 4980'), 'Stale stablecoin position after catch-up')
  assert(button('刷新').title.split('区块 5000').length === 2, 'Matching cursors should share one position')
  incomingThrough = 5075; tickView()
  await until(() => button('刷新').title.includes('区块 5075'), 'Independent deposits were hidden during an index outage')
  assert(!requests.slice(beforeProgress).some(q => q.Action === 'transaction-page'), 'Changing only cursor progress unnecessarily read the ledger')
  passed.push('stablecoin and general monitors show separate positions only while they differ')
  historyComplete = false
  scanIssues = { ArchiveIssue: { Message: '服务繁忙或请求受限', RetryAt: Date.now() + 300000 } }
  tickView()
  await until(() => button('刷新').title.includes('服务繁忙或请求受限'), 'Archive failure not shown')
  search('unavailable')
  await until(() => list().innerText.includes('自动重试'), 'Empty search hid the archive failure')
  press('清空搜索'); await checkPage(1, 3, rows.slice(0, 20), 47)
  const hint = button('刷新').title
  assert(hint.includes('上次成功') && hint.includes('区块 5000') && hint.includes('上次推进') && hint.includes('起重试'), 'Missing scope status: ' + hint)
  scanIssues = { MonitorIssue: { Message: '查询超时', RetryAt: Date.now() - 1000 } }
  tickView()
  await until(() => button('刷新').title.includes('查询超时，等待重试') && !button('刷新').title.includes('服务繁忙'), 'Stale status on recovery')
  assert(notices.length === priorNotices, 'Silent failures must stay in the refresh hint')
  scanIssues = {}
  passed.push('refresh tooltip reports independent history and monitor status without toasts')
  online = false; tickView()
  await until(() => button('刷新')?.disabled, 'Offline refresh must wait for the route')
  await chooseMenu('钱包网络', '重新扫描历史记录')
  await until(() => notices.length > 0 && button('刷新').title.includes('连接钱包链路后'), 'Missing offline history reset progress')
  assert(button('刷新').title.includes('区块 5075') && button('刷新').title.includes('区块 5000'), 'Offline history reset lost saved live positions')
  assert(requests.some(q => q.Action === 'reset-history' && q.ID === 'qa-wallet' && q.Number === 1 && q.Network === 'bsc'), 'Reset not scoped')
  press('下一页', pager()); await checkPage(2, 3, rows.slice(20, 40), 47)
  const selectedBefore = rows[39]
  tableRows()[19].click()
  const originalRows = rows.slice()
  const syncNotices = notices.length
  rows.unshift(record(-1, 'native', 888))
  at++; historyRevision++; tickView()
  await checkPage(3, 3, rows.slice(40), 48)
  assert(document.querySelector('[aria-label="钱包详情"]').innerText.includes(selectedBefore.Hash) && notices.length === syncNotices, 'Background archive displaced the selection or raised a toast')
  rows.splice(0, rows.length, ...originalRows); at++; historyRevision++; tickView()
  await checkPage(2, 3, rows.slice(20, 40), 47)
  passed.push('scoped offline rescan, silent background merge, stable selection across boundaries')

  tableRows()[0].click()
  await until(() => button('复制交易编号')?.parentElement.textContent === rows[20].Hash, 'First row was not selected')
  holdNextPage = true
  rows.unshift(record(0, 'native', 999))
  historyRevision++; tickView()
  await until(() => held, 'Expected a pending background refresh')
  tableRows()[19].click()
  await until(() => button('复制交易编号')?.parentElement.textContent === selectedBefore.Hash, 'Selection during refresh was ignored')
  await releasePage()
  await checkPage(3, 3, rows.slice(40), 48)
  checkReceipt(0, selectedBefore)
  rows.shift(); historyRevision++; tickView()
  await checkPage(2, 3, rows.slice(20, 40), 47)
  checkReceipt(19, selectedBefore)
  passed.push('a selection made during a pending refresh follows its transaction across pages')

  tableRows()[0].click()
  await until(() => button('复制交易编号')?.parentElement.textContent === rows[20].Hash, 'First row was not selected before another refresh')
  const relocationStart = requests.length
  holdNextPage = true
  rows.unshift(record(0, 'native', 999))
  historyRevision++; tickView()
  await until(() => held, 'Expected the first delayed refresh')
  tableRows()[19].click()
  await until(() => button('复制交易编号')?.parentElement.textContent === selectedBefore.Hash, 'Cross-page selection was ignored')
  holdNextPage = true
  await releasePage()
  await until(() => held, 'Expected a second read locating the cross-page selection')
  assert(requests.at(-1).FocusKey === activityKey(selectedBefore), 'Relocation did not target the current selection')
  const latestSelection = rows[39]
  tableRows()[18].click()
  await until(() => button('复制交易编号')?.parentElement.textContent === latestSelection.Hash, 'Selection changed during relocation was ignored')
  holdNextPage = true
  await releasePage()
  await until(() => held, 'Expected a final read for the latest selection')
  assert(requests.at(-1).FocusKey === activityKey(latestSelection), 'Another relocation reused an outdated selection')
  await releasePage()
  await checkPage(2, 3, rows.slice(20, 40), 48)
  checkReceipt(19, latestSelection)
  await sleep(80)
  assert(requests.slice(relocationStart).filter(q => q.Action === 'transaction-page').length === 3,
    'Cross-page relocation failed to stop after locating the latest selection')
  rows.shift(); historyRevision++; tickView()
  await checkPage(2, 3, rows.slice(20, 40), 47)
  checkReceipt(18, latestSelection)
  passed.push('changing selection during cross-page relocation follows the latest receipt with a bounded number of requests')

  search('unavailable')
  await until(() => list().innerText.includes('当前离线'), 'Empty search hid offline state')
  search(rows[39].Hash); await checkPage(1, 1, [rows[39]], 1)
  holdNextPage = true
  search(rows[20].Hash); await until(() => held, 'Expected stale search')
  const staleSearch = held; held = undefined
  search(rows[44].Hash); await checkPage(1, 1, [rows[44]], 1)
  staleSearch(); await sleep(40); await checkPage(1, 1, [rows[44]], 1)
  press('清空搜索'); await checkPage(1, 3, rows.slice(0, 20), 47)
  assert(document.activeElement === searchBox(), 'Clear action lost keyboard focus')
  passed.push('offline search works and stale responses cannot replace a newer selection')

  holdNextPage = true
  press('下一页', pager()); await until(() => held, 'Expected in-flight page')
  assert(!button('复制交易编号') && !button('查看链上详情') && !button('使用系统浏览器查看') && !tableRows().length,
    'A pending next page kept the previous receipt actionable')
  await chooseMenu('钱包网络', 'Polygon PoS')
  await checkPage(1, 1, [otherNetwork], 1)
  held(); await sleep(40)
  await checkPage(1, 1, [otherNetwork], 1)
  await chooseMenu('钱包网络', 'BNB Smart Chain'); await checkPage(1, 3, rows.slice(0, 20), 47)
  await chooseMenu('钱包与账户', '账户 2')
  await until(() => requests.some(q => q.Action === 'select-account') && button('交易记录'), 'Account switch did not complete')
  if (button('交易记录').getAttribute('aria-pressed') !== 'true') press('交易记录')
  await checkPage(1, 1, [otherAccount], 1)
  assert(!button('刷新').title.includes('区块 5075'), 'Account switch retained the other account’s stablecoin cursor')
  passed.push('changing network and account resets the page; stale response discarded')

  search('unavailable')
  await until(() => button('清除筛选'), 'Expected an active account filter')
  const selected = tokens.at(-1)
  triggerTarget({ ID: 'qa-wallet', Number: 1, Network: 'bsc', Hash: selected.Hash, Asset: token, Event: '1' })
  await checkPage(2, 2, tokens.slice(20), 23)
  await until(() => document.querySelector('[aria-label="钱包详情"]').innerText.includes(selected.Hash), 'Target on archived page not selected')
  assert(requests.some(q => q.Action === 'transaction-page' && q.FocusKey === activityKey(selected)), 'Notification missed focus lookup')
  assert(searchBox().value === '' && !requests.at(-1).Search, 'Notification did not clear the old query')
  searchBox().focus()
  search(selected.Hash)
  await checkPage(1, 1, [selected], 1)
  assert(document.activeElement === searchBox(), 'First keystroke after notification displaced search focus')
  passed.push('notification selects the matching archived record on its filtered page and keeps subsequent search focused')
  press('资产')
  await until(() => document.querySelector('.wallet-activity-list button'), 'Asset tab did not reload recent activity')
  const recent = document.querySelector('.wallet-activity-list button')
  const chosen = rows.find(r => recent.textContent.includes(r.Amount + ' ') && r.Asset === token)
  assert(chosen, 'Wrong recent activity for selected wallet asset')
  recent.click()
  await until(() => document.querySelector('[aria-label="钱包详情"]').innerText.includes(chosen.Hash), 'Recent activity did not focus the transaction')
  passed.push('asset view restores recent rows and opens their matching transaction details')

  const first = { ...record(81, token, 1), From: owner, To: sender, Local: true, PaymentEvent: 'row-1',
    TaskID: 'distribution', State: 'unknown', CanRetry: true }
  const second = { ...first, To: recipient, Amount: '2', PaymentEvent: 'row-2' }
  rows.splice(0, rows.length, first, second)
  online = true
  scanIssues = { PINSet: true }
  historyRevision++
  tickView()
  await checkPage(1, 1, rows, 2)
  tableRows()[1].click()
  await until(() => tableRows()[1].dataset.selected === 'true', 'Second distribution payment was not selected')
  press('重播原交易')
  await until(() => button('查询并重播'), 'Missing replay action')
  const pin = document.querySelector('.wallet-pin')
  Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set.call(pin, '123456')
  pin.dispatchEvent(new Event('input', { bubbles: true }))
  const beforeReplay = requests.length
  press('查询并重播')
  await until(() => requests.slice(beforeReplay).some(q => q.Action === 'transaction-page'), 'Replay did not reopen history')
  assert(requests.at(-1).FocusKey === `payment/${second.Hash}/${token}/row-2`, 'Replay dropped the original distribution row')
  await checkPage(1, 1, rows, 2)
  checkReceipt(1, second)
  passed.push('replaying a shared transaction restores the selected distribution recipient')
  root.unmount()
  await fetch('/result', { method: 'POST', body: JSON.stringify({ passed }) })
}
