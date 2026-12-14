const fs = require('fs')

const wsUrl = process.argv[2]
const outPath = process.argv[3]

if (!wsUrl || !outPath) {
  console.error('usage: node screenshot.js <ws-url> <out.png>')
  process.exit(2)
}

const ws = new WebSocket(wsUrl)
let done = false

const finish = (code) => {
  if (done) return
  done = true
  try { ws.close() } catch {}
  process.exit(code)
}

ws.onopen = () => {
  ws.send(JSON.stringify({ id: 1, method: 'Runtime.evaluate', params: { expression: 'JSON.stringify({w:innerWidth,h:innerHeight,dpr:devicePixelRatio})', returnByValue: true } }))
}

ws.onmessage = (event) => {
  let message
  try { message = JSON.parse(event.data) } catch { return }
  if (message.id === 1) {
    console.log('viewport:', message.result?.result?.value ?? JSON.stringify(message))
    ws.send(JSON.stringify({ id: 2, method: 'Page.captureScreenshot', params: { format: 'png', fromSurface: true } }))
    return
  }
  if (message.id === 2) {
    if (message.result?.data) {
      fs.writeFileSync(outPath, Buffer.from(message.result.data, 'base64'))
      console.log('saved:', outPath)
      finish(0)
    } else {
      console.error('screenshot error:', JSON.stringify(message))
      finish(1)
    }
  }
}

ws.onerror = (err) => {
  console.error('ws error:', err?.message ?? err)
  finish(1)
}

setTimeout(() => {
  console.error('timeout')
  finish(1)
}, 15000)
