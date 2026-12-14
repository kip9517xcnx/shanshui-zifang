const { spawn } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');

const root = path.resolve(__dirname, '..');
const appExe = process.env.APP_EXE || path.join(root, 'release', 'shanshui-0.7.0-windows-amd64', 'shanshui.exe');
const host = process.env.SSH_HOST || '';
const user = process.env.SSH_USER || '';
const keyPath = process.env.SSH_KEY || '';
const fingerprint = process.env.SSH_FINGERPRINT || '';
const remotePort = Number(process.env.REMOTE_HTTP_PORT || '8787');
const localPort = Number(process.env.LOCAL_FORWARD_PORT || '19091');
const chain = JSON.parse(process.env.SOCKS5_CHAIN || '[]');
const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'shanshui-real-ssh-'));

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
async function waitForPage(timeoutMs) {
  const deadline = Date.now() + timeoutMs;
  while (Date.now() < deadline) {
    try {
      const response = await fetch('http://127.0.0.1:9222/json');
      const targets = await response.json();
      const page = targets.find((target) => target.type === 'page');
      if (page) return page;
    } catch (_) {}
    await sleep(250);
  }
  throw new Error('timeout waiting for CDP page');
}
function connect(wsUrl) {
  return new Promise((resolve, reject) => {
    const socket = new WebSocket(wsUrl);
    socket.onopen = () => resolve(socket);
    socket.onerror = (error) => reject(error);
    setTimeout(() => reject(new Error('websocket timeout')), 5000);
  });
}
function evaluate(socket, expression) {
  return new Promise((resolve, reject) => {
    const id = Math.floor(Math.random() * 1e9);
    const listener = (event) => {
      const message = JSON.parse(event.data);
      if (message.id !== id) return;
      socket.removeEventListener('message', listener);
      if (message.result?.exceptionDetails) {
        reject(new Error(message.result.exceptionDetails.text || 'evaluate failed'));
        return;
      }
      resolve(message.result?.result?.value);
    };
    socket.addEventListener('message', listener);
    socket.send(JSON.stringify({ id, method: 'Runtime.evaluate', params: { expression, awaitPromise: true, returnByValue: true } }));
  });
}
async function emit(socket, name, data) {
  return evaluate(socket, `(async()=>{const r=await fetch(window.location.origin+'/wails/runtime',{method:'POST',headers:{'Content-Type':'application/json','x-wails-client-id':window._wails.clientId},body:JSON.stringify({object:3,method:0,args:{name:${JSON.stringify(name)},data:${JSON.stringify(data)}}})});return r.status;})()`);
}
async function httpProbe() {
  try {
    const response = await fetch(`http://127.0.0.1:${localPort}/`, { redirect: 'manual' });
    const text = await response.text();
    return { ok: response.status >= 200 && response.status < 500, status: response.status, body: text.slice(0, 200) };
  } catch (error) {
    return { ok: false, error: String(error) };
  }
}

(async () => {
  if (!host || !user || !keyPath || !fingerprint) throw new Error('SSH_HOST, SSH_USER, SSH_KEY and SSH_FINGERPRINT are required');
  if (!fs.existsSync(appExe)) throw new Error('missing app exe: ' + appExe);
  if (!fs.existsSync(keyPath)) throw new Error('missing SSH key: ' + keyPath);
  const app = spawn(appExe, [], {
    windowsHide: true,
    env: { ...process.env, SHANSHUI_TEST: '1', SHANSHUI_DEBUG: '1', SHANSHUI_DATA_DIR: dataDir },
  });
  let socket;
  try {
    const page = await waitForPage(20000);
    socket = await connect(page.webSocketDebuggerUrl);
    for (let i = 0; i < 60; i++) {
      try { if (await evaluate(socket, '!!(window._wails && window._wails.clientId)')) break; } catch (_) {}
      await sleep(200);
    }
    await emit(socket, 'tunnel:save', {
      id: 'real-ssh-e2e', name: '真实 SSH 服务器', host, port: 22, user,
      authType: 'key', keyPath, chain,
      forwards: [{ localPort, remoteHost: '127.0.0.1', remotePort }],
    });
    await sleep(400);
    await emit(socket, 'tunnel:start', { id: 'real-ssh-e2e' });
    let probe = { ok: false };
    for (let i = 0; i < 30; i++) {
      await emit(socket, 'hostkey:confirm', { id: 'real-ssh-e2e', fingerprint });
      await sleep(400);
      probe = await httpProbe();
      if (probe.ok) break;
    }
    if (!probe.ok) throw new Error('forwarded HTTP probe failed: ' + JSON.stringify(probe));

    await emit(socket, 'site:save', {
      id: 'real-site-e2e', name: '远程静态站', tunnelId: 'real-ssh-e2e',
      url: `http://127.0.0.1:${localPort}/`, keepLogin: true, allowAutofill: false,
    });
    await sleep(400);
    await emit(socket, 'ui:open-browser', { siteId: 'real-site-e2e', siteName: '远程静态站', url: `http://127.0.0.1:${localPort}/` });
    for (let i = 0; i < 30; i++) {
      const log = fs.readFileSync(path.join(dataDir, 'logs', 'app.log'), 'utf8');
      if (log.includes('browserhost started pid=')) break;
      await sleep(300);
    }
    await sleep(1000);
    const log = fs.readFileSync(path.join(dataDir, 'logs', 'app.log'), 'utf8');
    const profileRoot = path.join(dataDir, 'webview2-browser', 'EBWebView');
    const profileDirs = fs.existsSync(profileRoot)
      ? fs.readdirSync(profileRoot).filter((name) => name.startsWith('WV2Profile_tunnel-'))
      : [];
    const result = {
      ok: true,
      host,
      user,
      remotePort,
      localPort,
      forwardedStatus: probe.status,
      forwardedBodyPrefix: probe.body,
      tunnelConnectedLogged: log.includes('tunnel real-ssh-e2e status=connected'),
      chainHops: chain.length,
      browserhostStarted: log.includes('browserhost started pid='),
      tunnelProfiles: profileDirs,
      dataDir,
    };
    console.log(JSON.stringify(result));
  } finally {
    try { socket?.close(); } catch (_) {}
    try { app.kill(); } catch (_) {}
    await sleep(500);
    if (!process.env.KEEP_DATA) { try { fs.rmSync(dataDir, { recursive: true, force: true }); } catch (_) {} } else { console.error('kept data dir: ' + dataDir); }
  }
})().catch((error) => {
  console.error(error);
  process.exit(1);
});



