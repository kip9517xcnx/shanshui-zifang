const fs = require('fs')
const path = require('path')

const CDP = 'http://127.0.0.1:9222'
const ROOT = path.resolve(__dirname, '..')
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

async function connect(url) {
  const ws = new WebSocket(url)
  let nextId = 1
  const pending = new Map()
  const opened = new Promise((resolve, reject) => {
    ws.onopen = resolve
    ws.onerror = reject
  })
  ws.onmessage = (event) => {
    let message
    try { message = JSON.parse(event.data) } catch { return }
    if (message.id && pending.has(message.id)) {
      const { resolve, reject } = pending.get(message.id)
      pending.delete(message.id)
      if (message.error) reject(new Error(JSON.stringify(message.error)))
      else resolve(message.result)
    }
  }
  await opened
  return {
    send(method, params = {}) {
      return new Promise((resolve, reject) => {
        const id = nextId++
        pending.set(id, { resolve, reject })
        ws.send(JSON.stringify({ id, method, params }))
      })
    },
    close() { try { ws.close() } catch {} },
  }
}

async function evaluate(client, expression) {
  const result = await client.send('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true })
  return result?.result?.value
}

async function screenshot(client, path) {
  const result = await client.send('Page.captureScreenshot', { format: 'png', fromSurface: true })
  fs.writeFileSync(path, Buffer.from(result.data, 'base64'))
  console.log('saved', path)
}

async function targets() {
  return (await fetch(`${CDP}/json`)).json()
}

const clickByText = (text) => `[...document.querySelectorAll('button')].find((b) => b.textContent.trim() === ${JSON.stringify(text)})?.click()`
const clickContains = (text) => `[...document.querySelectorAll('button')].find((b) => b.textContent.includes(${JSON.stringify(text)}))?.click()`

async function main() {
  const list = await targets()
  const mainTarget = list.find((t) => t.type === 'page' && !t.url.includes('mode=browser'))
  if (!mainTarget) throw new Error('main target not found')
  const client = await connect(mainTarget.webSocketDebuggerUrl)
  console.log('viewport', await evaluate(client, 'JSON.stringify({w:innerWidth,h:innerHeight,dpr:devicePixelRatio})'))

  await screenshot(client, `${ROOT}/docs/mockups/live-main.png`)

  // Wizard
  await evaluate(client, clickContains('新建隧道'))
  await sleep(500)
  await screenshot(client, `${ROOT}/docs/mockups/live-wizard-1.png`)

  await evaluate(client, `(() => {
    const input = document.querySelector('.wizard input')
    if (!input) return 'no input'
    const setter = Object.getOwnPropertyDescriptor(HTMLInputElement.prototype, 'value').set
    setter.call(input, '生产服务器 A')
    input.dispatchEvent(new Event('input', { bubbles: true }))
    return input.value
  })()`)
  await sleep(300)
  await evaluate(client, clickByText('下一步'))
  await sleep(300)
  await evaluate(client, clickByText('下一步'))
  await sleep(500)
  await evaluate(client, clickByText('选择已保存 SOCKS5'))
  await sleep(200)
  await evaluate(client, clickByText('选择已有隧道'))
  await sleep(500)
  await screenshot(client, `${ROOT}/docs/mockups/live-wizard-chain.png`)
  await evaluate(client, clickByText('取消'))
  await sleep(400)

  // Sites + browser window
  await evaluate(client, `[...document.querySelectorAll('.nav-item')].find((b) => b.textContent.includes('站点'))?.click()`)
  await sleep(500)
  await screenshot(client, `${ROOT}/docs/mockups/live-sites.png`)
  await evaluate(client, `[...document.querySelectorAll('.site-table button')].find((b) => b.textContent.trim() === '打开')?.click()`)
  await sleep(1600)

  const after = await targets()
  const browserTarget = after.find((t) => t.type === 'page' && t.url.includes('mode=browser'))
  if (browserTarget) {
    const browser = await connect(browserTarget.webSocketDebuggerUrl)
    await screenshot(browser, `${ROOT}/docs/mockups/live-browser.png`)
    await browser.send('Page.close').catch(() => {})
    browser.close()
    await sleep(500)
  } else {
    console.log('browser target missing', after.map((t) => t.url))
  }

  // Dark theme
  await evaluate(client, `[...document.querySelectorAll('.nav-item')].find((b) => b.textContent.includes('设置'))?.click()`)
  await sleep(400)
  await evaluate(client, `[...document.querySelectorAll('.segmented button')].find((b) => b.textContent.trim() === '深色')?.click()`)
  await sleep(500)
  await screenshot(client, `${ROOT}/docs/mockups/live-settings-dark.png`)
  await evaluate(client, `[...document.querySelectorAll('.nav-item')].find((b) => b.textContent.includes('隧道'))?.click()`)
  await sleep(500)
  await screenshot(client, `${ROOT}/docs/mockups/live-main-dark.png`)

  // Close to tray (window hides; process should stay alive).
  await evaluate(client, `document.querySelector('.titlebar-close')?.click()`)
  await sleep(800)
  console.log('close-to-tray clicked')
  client.close()
}

main().catch((error) => {
  console.error(error)
  process.exit(1)
})
