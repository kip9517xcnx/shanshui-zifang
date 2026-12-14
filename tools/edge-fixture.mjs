// Each fixture runs in a fresh Edge profile and its own loopback Vite server.
import { spawn } from 'node:child_process'
import { once } from 'node:events'
import { mkdir, mkdtemp, realpath, rm } from 'node:fs/promises'
import { createRequire } from 'node:module'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const root = fileURLToPath(new URL('../', import.meta.url))
const frontend = path.join(root, 'frontend')
const requireFrontend = createRequire(path.join(frontend, 'package.json'))
const { createServer } = await import(pathToFileURL(requireFrontend.resolve('vite')).href)
const cache = path.join(root, '.cache', 'edge-ui')
const edge = process.env.EDGE_EXE || path.join(process.env['ProgramFiles(x86)'], 'Microsoft', 'Edge', 'Application', 'msedge.exe')

const runtime = `
  export const Stream = () => window.walletTestStream()
  export const Clipboard = { SetText: async value => window.walletTestCopy(value) }
  export const Window = { IsMinimised: async () => false }
  export function JSONStream(name) { throw new Error('Unexpected desktop stream: ' + name) }
`

function fixturePlugin(name, finish) {
  return {
    name: 'shanshui-ui-fixture',
    enforce: 'pre',
    resolveId(id) { if (id === '@wailsio/runtime') return 'virtual:fixture-runtime' },
    load(id) { if (id === 'virtual:fixture-runtime') return runtime },
    configureServer(vite) {
      vite.middlewares.use('/result', async (req, res) => {
        try {
          let body = ''
          for await (const data of req) body += data
          finish(JSON.parse(body))
          res.end('ok')
        } catch (err) {
          finish({ error: err.message })
          res.writeHead(400).end()
        }
      })
      vite.middlewares.use('/fixture', (_req, res) => {
        res.setHeader('Content-Type', 'text/html; charset=utf-8')
        res.end(`<!doctype html><html lang="zh-CN"><meta charset="utf-8">
          <meta name="viewport" content="width=device-width,initial-scale=1">
          <div id="root"></div><script type="module">
            const report = data => fetch('/result', { method: 'POST', body: JSON.stringify(data) })
            const fail = error => report({ error: String(error?.stack || error) })
            window.addEventListener('error', event => fail(event.error || event.message))
            window.addEventListener('unhandledrejection', event => fail(event.reason))
            try {
              const fixture = await import('/tests/${name}.jsx')
              const passed = await fixture.run()
              // The wallet fixture reports its own results through /result.
              if (passed !== undefined) await report({ passed })
            } catch (error) { await fail(error) }
          </script></html>`)
      })
    },
  }
}

export async function checkEdgeFixture(name) {
  await mkdir(cache, { recursive: true })
  const work = await mkdtemp(path.join(cache, 'run-'))
  const profile = path.join(work, 'profile')
  let timer, browser, server, finish
  const done = new Promise(resolve => { finish = resolve })
  try {
    server = await createServer({
      root: frontend,
      configFile: false,
      cacheDir: path.join(work, 'vite'),
      optimizeDeps: { exclude: ['@wailsio/runtime'] },
      logLevel: 'warn',
      server: { host: '127.0.0.1', port: 0, hmr: false },
      plugins: [fixturePlugin(name, finish)],
    })
    await server.listen()
    const url = 'http://127.0.0.1:' + server.httpServer.address().port + '/fixture'
    // The Windows compatibility launcher can otherwise exit before the first page.
    browser = spawn(edge, [
      '--headless=new', '--edge-skip-compat-layer-relaunch', '--disable-gpu', '--disable-background-networking',
      '--no-first-run', '--disable-extensions', '--disable-component-update', '--disable-sync', '--window-size=1120,850',
      '--user-data-dir=' + profile, url,
    ], {
      windowsHide: true, stdio: 'ignore', cwd: work,
      env: { ...process.env, TEMP: work, TMP: work, LOCALAPPDATA: profile, APPDATA: profile },
    })
    browser.on('error', error => finish({ error: error.message }))
    browser.on('exit', code => finish({ error: 'Edge exited before reporting the result: ' + code }))
    timer = setTimeout(() => finish({ error: 'Timed out waiting for Edge' }), 60_000)
    const result = await done
    if (result.error) throw new Error(`${name}: ${result.error}`)
    if (!Array.isArray(result.passed) || !result.passed.length) throw new Error(`${name}: no test results`)
    for (const group of result.passed) console.log('PASS', name, group)
  } finally {
    clearTimeout(timer)
    if (browser?.pid && browser.exitCode === null && browser.signalCode === null) {
      const exited = once(browser, 'exit')
      browser.kill()
      await exited
    }
    await server?.close()
    const actualWork = await realpath(work)
    if (path.dirname(actualWork) === await realpath(cache) && path.basename(actualWork) === path.basename(work)) {
      await rm(actualWork, { recursive: true, force: true, maxRetries: 6, retryDelay: 150 })
    }
  }
}
