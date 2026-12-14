// Local browserhost privacy check: WebRTC/media blocked + QUIC/background args present.
const http = require('http');
const { spawn, execSync } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');

const root = path.resolve(__dirname, '..');
const binary = process.env.BROWSERHOST_BIN || path.join(root, 'bin', 'browserhost-spike.exe');
const page = `<!doctype html><script>
(async () => {
  let blocked = 0, opened = 0, gum = 0;
  try { new RTCPeerConnection(); opened = 1; } catch (_) { blocked = 1; }
  try { await navigator.mediaDevices.getUserMedia({ audio: true }); gum = 1; } catch (_) {}
  fetch('/webrtc?blocked=' + blocked + '&opened=' + opened + '&gum=' + gum);
})();
</script>`;
let webrtcResult = null;
const server = http.createServer((req, res) => {
  if (req.url.startsWith('/webrtc')) webrtcResult = req.url;
  res.writeHead(200, { 'Content-Type': 'text/html' });
  res.end(page);
});
server.listen(0, '127.0.0.1', () => {
  const port = server.address().port;
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'shanshui-privacy-'));
  const child = spawn(binary, ['-control', '-user-data', dataDir], { windowsHide: true });
  let buffer = '', nextId = 0;
  const pending = new Map();
  child.stdout.on('data', (chunk) => {
    buffer += chunk;
    let index;
    while ((index = buffer.indexOf('\n')) >= 0) {
      const line = buffer.slice(0, index);
      buffer = buffer.slice(index + 1);
      if (!line.trim()) continue;
      let event;
      try { event = JSON.parse(line); } catch { continue; }
      if (event.id && pending.has(event.id)) {
        pending.get(event.id)(event);
        pending.delete(event.id);
      }
    }
  });
  const send = (command) => {
    const id = ++nextId;
    return new Promise((resolve, reject) => {
      pending.set(id, resolve);
      child.stdin.write(JSON.stringify({ id, ...command }) + '\n');
      setTimeout(() => {
        if (pending.has(id)) {
          pending.delete(id);
          reject(new Error('timeout: ' + command.cmd));
        }
      }, 20000);
    });
  };
  (async () => {
    await new Promise((resolve) => setTimeout(resolve, 1200));
    await send({ cmd: 'open', site: 'privacy', url: `http://127.0.0.1:${port}/` });
    await new Promise((resolve) => setTimeout(resolve, 1800));
    let lines = [];
    try {
      lines = execSync('powershell -NoProfile -Command "Get-CimInstance Win32_Process -Filter \\"Name=\'msedgewebview2.exe\'\\" | Select-Object -ExpandProperty CommandLine"', { encoding: 'utf8' })
        .split(/\r?\n/).filter(Boolean);
    } catch (error) {
      console.error('inspect-error', error.message);
    }
    const args = lines.filter((line) => line.includes('--disable-quic') || line.includes('--disable-background-networking'));
    const output = { webrtcResult, browserArgsMatching: args.length };
    console.log(JSON.stringify(output));
    child.kill();
    server.close();
    await new Promise((resolve) => {
      if (child.exitCode !== null) return resolve();
      child.once('exit', resolve);
      setTimeout(resolve, 2000);
    });
    try { fs.rmSync(dataDir, { recursive: true, force: true }); } catch {}
    const ok = webrtcResult && webrtcResult.includes('blocked=1') && webrtcResult.includes('gum=0') && args.length > 0;
    process.exit(ok ? 0 : 2);
  })().catch((error) => {
    console.error(error);
    try { child.kill(); } catch {}
    server.close();
    try { fs.rmSync(dataDir, { recursive: true, force: true }); } catch {}
    process.exit(1);
  });
});
