const fs = require('fs')
const path = require('path')

const CDP = 'http://127.0.0.1:9222'
const ROOT = path.resolve(__dirname, '..')
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

async function main() {
  const targets = await (await fetch(`${CDP}/json`)).json()
  const target = targets.find((t) => t.type === 'page' && !t.url.includes('mode=browser'))
  if (!target) throw new Error('main target not found')

  const ws = new WebSocket(target.webSocketDebuggerUrl)
  let nextId = 0
  const pending = new Map()
  await new Promise((resolve, reject) => {
    ws.onopen = resolve
    ws.onerror = reject
  })
  ws.onmessage = (event) => {
    const message = JSON.parse(event.data)
    if (!message.id) return
    const p = pending.get(message.id)
    if (!p) return
    pending.delete(message.id)
    if (message.error) p.reject(new Error(JSON.stringify(message.error)))
    else p.resolve(message.result)
  }
  const send = (method, params = {}) =>
    new Promise((resolve, reject) => {
      const id = ++nextId
      pending.set(id, { resolve, reject })
      ws.send(JSON.stringify({ id, method, params }))
    })
  const evaluate = async (expression) => {
    const result = await send('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true })
    return result?.result?.value
  }
  const screenshot = async (path) => {
    const result = await send('Page.captureScreenshot', { format: 'png', fromSurface: true })
    fs.writeFileSync(path, Buffer.from(result.data, 'base64'))
    console.log('saved', path)
  }

  const metrics = await evaluate(`JSON.stringify((() => {
    const info = (el, name) => {
      if (!el) return { name, missing: true }
      const style = getComputedStyle(el)
      const rect = el.getBoundingClientRect()
      return {
        name,
        clientW: el.clientWidth,
        clientH: el.clientHeight,
        scrollW: el.scrollWidth,
        scrollH: el.scrollHeight,
        overflowX: style.overflowX,
        overflowY: style.overflowY,
        scrollbarW: el.offsetWidth - el.clientWidth,
        scrollbarH: el.offsetHeight - el.clientHeight,
        rect: { x: Math.round(rect.x), y: Math.round(rect.y), w: Math.round(rect.width), h: Math.round(rect.height) },
      }
    }
    const scrollables = [...document.querySelectorAll('*')]
      .filter((el) => el.scrollHeight > el.clientHeight + 1 || el.scrollWidth > el.clientWidth + 1)
      .slice(0, 40)
      .map((el) => info(el, el.tagName.toLowerCase() + (el.className && typeof el.className === 'string' ? '.' + el.className.split(' ').filter(Boolean).join('.') : '')))
    return {
      html: info(document.documentElement, 'html'),
      body: info(document.body, 'body'),
      app: info(document.querySelector('.app'), '.app'),
      main: info(document.querySelector('.main'), '.main'),
      page: info(document.querySelector('.page'), '.page'),
      list: info(document.querySelector('.tunnel-list'), '.tunnel-list'),
      detail: info(document.querySelector('.tunnel-detail'), '.tunnel-detail'),
      scrollables,
    }
  })())`)
  console.log('MAIN', metrics)

  await evaluate(`[...document.querySelectorAll('.nav-item')].find((b) => b.textContent.includes('设置'))?.click()`)
  await sleep(600)
  const settings = await evaluate(`JSON.stringify((() => {
    const info = (el, name) => {
      if (!el) return { name, missing: true }
      const style = getComputedStyle(el)
      const rect = el.getBoundingClientRect()
      return {
        name,
        clientW: el.clientWidth,
        clientH: el.clientHeight,
        scrollW: el.scrollWidth,
        scrollH: el.scrollHeight,
        overflowX: style.overflowX,
        overflowY: style.overflowY,
        scrollbarW: el.offsetWidth - el.clientWidth,
        scrollbarH: el.offsetHeight - el.clientHeight,
        rect: { x: Math.round(rect.x), y: Math.round(rect.y), right: Math.round(rect.right), bottom: Math.round(rect.bottom) },
      }
    }
    return {
      html: info(document.documentElement, 'html'),
      body: info(document.body, 'body'),
      settings: info(document.querySelector('.settings-list'), '.settings-list'),
      card: info(document.querySelector('.settings-card'), '.settings-card'),
      window: { innerW: innerWidth, innerH: innerHeight },
    }
  })())`)
  console.log('SETTINGS', settings)
  await screenshot(`${ROOT}/docs/mockups/live-settings-scroll.png`)

  const shift = await evaluate(`JSON.stringify((() => {
    const list = document.querySelector('.settings-list')
    const cards = [...document.querySelectorAll('.settings-card')]
    const snapshot = () => {
      const card = document.querySelector('.settings-card')
      const listRect = list.getBoundingClientRect()
      const cardRect = card.getBoundingClientRect()
      return {
        cardW: Math.round(cardRect.width * 100) / 100,
        cardRight: Math.round(cardRect.right * 100) / 100,
        listClientW: list.clientWidth,
        listScrollH: list.scrollHeight,
        listClientH: list.clientHeight,
        scrollbarW: list.offsetWidth - list.clientWidth,
        listRight: Math.round(listRect.right * 100) / 100,
        hasOverflow: list.scrollHeight > list.clientHeight + 1,
      }
    }
    const before = snapshot()
    cards.slice(-2).forEach((card) => { card.style.display = 'none' })
    const after = snapshot()
    cards.forEach((card) => { card.style.display = '' })
    return { before, after, cardWidthDelta: Math.round((after.cardW - before.cardW) * 100) / 100 }
  })())`)
  console.log('SCROLL_SHIFT', shift)

  await evaluate(`[...document.querySelectorAll('.nav-item')].find((b) => b.textContent.includes('站点'))?.click()`)
  await sleep(600)
  const sites = await evaluate(`JSON.stringify((() => {
    const info = (el, name) => {
      if (!el) return { name, missing: true }
      const style = getComputedStyle(el)
      const rect = el.getBoundingClientRect()
      return { name, clientH: el.clientHeight, scrollH: el.scrollHeight, overflowY: style.overflowY, scrollbarW: el.offsetWidth - el.clientWidth, rectRight: Math.round(rect.right) }
    }
    return { html: info(document.documentElement, 'html'), body: info(document.body, 'body'), page: info(document.querySelector('.list-page'), '.list-page'), window: { innerW: innerWidth } }
  })())`)
  console.log('SITES', sites)
  await screenshot(`${ROOT}/docs/mockups/live-sites-scroll.png`)

  ws.close()
}

main().catch((error) => {
  console.error(error)
  process.exit(1)
})
