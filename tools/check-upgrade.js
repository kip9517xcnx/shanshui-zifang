// Cross-version upgrade check: write data with an older portable exe, read it with the newer one.
const { spawn } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');
const crypto = require('crypto');

const root = path.resolve(__dirname, '..');
const oldExe = process.env.OLD_EXE || path.join(root, 'release', 'shanshui-0.5.2-windows-amd64', 'shanshui.exe');
const newExe = process.env.NEW_EXE || path.join(root, 'release', 'shanshui-0.5.3-windows-amd64', 'shanshui.exe');
const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'shanshui-upgrade-'));

function sleep(ms) { return new Promise((resolve) => setTimeout(resolve, ms)); }
function hashFile(file) {
  const data = fs.readFileSync(file);
  return crypto.createHash('sha256').update(data).digest('hex');
}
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
async function startApp(exe) {
  const child = spawn(exe, [], {
    windowsHide: true,
    env: { ...process.env, SHANSHUI_TEST: '1', SHANSHUI_DEBUG: '1', SHANSHUI_DATA_DIR: dataDir },
  });
  const page = await waitForPage(15000);
  const socket = await connect(page.webSocketDebuggerUrl);
  for (let i = 0; i < 40; i++) {
    try {
      if (await evaluate(socket, '!!(window._wails && window._wails.clientId)')) break;
    } catch (_) {}
    await sleep(200);
  }
  return { child, socket };
}
async function emit(socket, name, data) {
  return evaluate(socket, `(async()=>{const r=await fetch(window.location.origin+'/wails/runtime',{method:'POST',headers:{'Content-Type':'application/json','x-wails-client-id':window._wails.clientId},body:JSON.stringify({object:3,method:0,args:{name:${JSON.stringify(name)},data:${JSON.stringify(data)}}})});return r.status;})()`);
}
async function stop(child) {
  try { child.kill(); } catch (_) {}
  await new Promise((resolve) => {
    if (child.exitCode !== null) return resolve();
    child.once('exit', resolve);
    setTimeout(resolve, 2000);
  });
  await sleep(1200);
}

(async () => {
  if (!fs.existsSync(oldExe)) throw new Error('missing old exe: ' + oldExe);
  if (!fs.existsSync(newExe)) throw new Error('missing new exe: ' + newExe);
  let oldApp, newApp;
  try {
    oldApp = await startApp(oldExe);
    await emit(oldApp.socket, 'vault:unlock', { password: '' });
    await emit(oldApp.socket, 'vault:save', { id: '', site: '升级保留站点', username: 'upgrade-user', password: 'upgrade-password' });
    await sleep(1000);
    oldApp.socket.close();
    await stop(oldApp.child);
    oldApp = null;
    const storePath = path.join(dataDir, 'profiles.dpapi');
    if (!fs.existsSync(storePath)) throw new Error('old app did not create profiles.dpapi');
    const beforeHash = hashFile(storePath);

    newApp = await startApp(newExe);
    const text = await evaluate(newApp.socket, `(async()=>{const sleep=ms=>new Promise(r=>setTimeout(r,ms));const click=t=>{const b=Array.from(document.querySelectorAll('button')).find(x=>x.textContent.includes(t));if(b)b.click();};click('密码库');await sleep(400);const unlock=Array.from(document.querySelectorAll('button')).find(x=>x.textContent.trim()==='解锁密码库');if(unlock)unlock.click();await sleep(700);return document.body.innerText;})()`);
    const afterHash = hashFile(storePath);
    const output = {
      oldExe,
      newExe,
      dataDir,
      storedSiteVisible: text.includes('升级保留站点'),
      storedUserVisible: text.includes('upgrade-user'),
      passwordVisible: text.includes('upgrade-password'),
      storeHashEqual: beforeHash === afterHash,
      beforeHash,
      afterHash,
    };
    console.log(JSON.stringify(output));
    const ok = output.storedSiteVisible && output.storedUserVisible && !output.passwordVisible && output.storeHashEqual;
    process.exitCode = ok ? 0 : 2;
  } finally {
    try { oldApp?.socket?.close(); } catch (_) {}
    try { newApp?.socket?.close(); } catch (_) {}
    if (oldApp) await stop(oldApp.child);
    if (newApp) await stop(newApp.child);
    await sleep(300);
    try { fs.rmSync(dataDir, { recursive: true, force: true }); } catch (_) {}
  }
})().catch((error) => {
  console.error(error);
  process.exit(1);
});

