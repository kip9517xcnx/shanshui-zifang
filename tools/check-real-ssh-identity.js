const { spawn } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');
const root = path.resolve(__dirname, '..');
const appExe = process.env.APP_EXE || path.join(root, 'release', 'shanshui-0.6.1-windows-amd64', 'shanshui.exe');
const host = process.env.SSH_HOST || '';
const user = process.env.SSH_USER || '';
const password = process.env.SSH_PASSWORD || '';
const fingerprint = process.env.SSH_FINGERPRINT || '';
const remotePort = Number(process.env.REMOTE_HTTP_PORT || '18080');
const localPort = Number(process.env.LOCAL_FORWARD_PORT || '19093');
const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'shanshui-identity-'));
const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));
async function waitPage(timeout) { const end = Date.now() + timeout; while (Date.now() < end) { try { const r = await fetch('http://127.0.0.1:9222/json'); const p = (await r.json()).find((t) => t.type === 'page'); if (p) return p; } catch (_) {} await sleep(250); } throw new Error('CDP timeout'); }
function connect(url) { return new Promise((resolve, reject) => { const s = new WebSocket(url); s.onopen = () => resolve(s); s.onerror = reject; setTimeout(() => reject(new Error('ws timeout')), 5000); }); }
function evaluate(s, expression) { return new Promise((resolve, reject) => { const id = Math.floor(Math.random() * 1e9); const l = (e) => { const m = JSON.parse(e.data); if (m.id !== id) return; s.removeEventListener('message', l); if (m.result?.exceptionDetails) return reject(new Error(m.result.exceptionDetails.text)); resolve(m.result?.result?.value); }; s.addEventListener('message', l); s.send(JSON.stringify({ id, method: 'Runtime.evaluate', params: { expression, awaitPromise: true, returnByValue: true } })); }); }
async function emit(s, name, data) { return evaluate(s, `(async()=>{const r=await fetch(window.location.origin+'/wails/runtime',{method:'POST',headers:{'Content-Type':'application/json','x-wails-client-id':window._wails.clientId},body:JSON.stringify({object:3,method:0,args:{name:${JSON.stringify(name)},data:${JSON.stringify(data)}}})});return r.status;})()`); }
async function probe() { try { const r = await fetch(`http://127.0.0.1:${localPort}/probe`); await r.text(); return r.status; } catch (_) { return 0; } }
(async () => {
  if (!host || !user || !password || !fingerprint) throw new Error('SSH_HOST/USER/PASSWORD/FINGERPRINT required');
  const app = spawn(appExe, [], { windowsHide: true, env: { ...process.env, SHANSHUI_TEST: '1', SHANSHUI_DEBUG: '1', SHANSHUI_DATA_DIR: dataDir } });
  let socket;
  let ok = false;
  try {
    const page = await waitPage(20000);
    socket = await connect(page.webSocketDebuggerUrl);
    for (let i = 0; i < 60; i++) { try { if (await evaluate(socket, '!!(window._wails && window._wails.clientId)')) break; } catch (_) {} await sleep(200); }
    await emit(socket, 'tunnel:save', { id: 'identity-ssh', name: '身份测试服务器', host, port: 22, user, authType: 'password', password, forwards: [{ localPort, remoteHost: '127.0.0.1', remotePort }] });
    await sleep(300);
    await emit(socket, 'tunnel:start', { id: 'identity-ssh' });
    let status = 0;
    for (let i = 0; i < 30; i++) { await emit(socket, 'hostkey:confirm', { id: 'identity-ssh', fingerprint }); await sleep(400); status = await probe(); if (status === 200) break; }
    if (status !== 200) throw new Error('forwarded probe failed, status=' + status);
    await emit(socket, 'site:save', { id: 'site-set', name: '身份设置页', tunnelId: 'identity-ssh', url: `http://127.0.0.1:${localPort}/set?name=A`, keepLogin: true, allowAutofill: false });
    await emit(socket, 'site:save', { id: 'site-probe', name: '身份探测页', tunnelId: 'identity-ssh', url: `http://127.0.0.1:${localPort}/probe`, keepLogin: true, allowAutofill: false });
    await sleep(400);
    await emit(socket, 'ui:open-browser', { siteId: 'site-set', siteName: '身份设置页', url: `http://127.0.0.1:${localPort}/set?name=A` });
    await sleep(2500);
    await emit(socket, 'ui:open-browser', { siteId: 'site-probe', siteName: '身份探测页', url: `http://127.0.0.1:${localPort}/probe` });
    await sleep(3000);
    const log = fs.readFileSync(path.join(dataDir, 'logs', 'app.log'), 'utf8');
    const profileRoot = path.join(dataDir, 'webview2-browser', 'EBWebView');
    const profiles = fs.existsSync(profileRoot) ? fs.readdirSync(profileRoot).filter((n) => n.startsWith('WV2Profile_tunnel-')) : [];
    const result = { ok: true, forwardedStatus: status, tunnelConnected: log.includes('tunnel identity-ssh status=connected'), browserhostStarted: log.includes('browserhost started pid='), tunnelProfiles: profiles, dataDir };
    console.log(JSON.stringify(result));
    ok = true;
  } finally {
    try { socket?.close(); } catch (_) {}
    try { app.kill(); } catch (_) {}
    await sleep(500);
    if (!ok || process.env.KEEP_DATA) console.error('kept data dir: ' + dataDir); else { try { fs.rmSync(dataDir, { recursive: true, force: true }); } catch (_) {} }
  }
})().catch((e) => { console.error(e); process.exit(1); });
