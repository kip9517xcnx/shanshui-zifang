const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms))

async function main() {
  const targets = await (await fetch('http://127.0.0.1:9222/json')).json()
  const target = targets.find((t) => t.type === 'page' && !t.url.includes('mode=browser'))
  if (!target) throw new Error('main target not found')

  const ws = new WebSocket(target.webSocketDebuggerUrl)
  let id = 0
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
      const next = ++id
      pending.set(next, { resolve, reject })
      ws.send(JSON.stringify({ id: next, method, params }))
    })
  const evaluate = async (expression) => {
    const result = await send('Runtime.evaluate', { expression, returnByValue: true, awaitPromise: true })
    return result?.result?.value
  }

  const before = await evaluate('JSON.stringify({w:innerWidth,h:innerHeight})')
  await evaluate(`document.querySelector('button[aria-label="最大化"]')?.click()`)
  await sleep(800)
  const maximised = await evaluate('JSON.stringify({w:innerWidth,h:innerHeight})')
  await evaluate(`document.querySelector('button[aria-label="还原"]')?.click()`)
  await sleep(800)
  const restored = await evaluate('JSON.stringify({w:innerWidth,h:innerHeight})')
  console.log('before', before)
  console.log('maximised', maximised)
  console.log('restored', restored)

  await evaluate(`document.querySelector('.titlebar-close')?.click()`)
  ws.close()
}

main().catch((error) => {
  console.error(error)
  process.exit(1)
})
