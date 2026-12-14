// Local browserhost autofill check: user-triggered fill only, no submit.
const http = require('http');
const { spawn } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');

const root = path.resolve(__dirname, '..');
const binary = process.env.BROWSERHOST_BIN || path.join(root, 'bin', 'browserhost-spike.exe');
const page = `<!doctype html><html><body>
<input id="u" type="text" autocomplete="username">
<input id="p" type="password">
<script>
const report = () => fetch('/filled?u=' + encodeURIComponent(document.getElementById('u').value) + '&p=' + encodeURIComponent(document.getElementById('p').value));
document.getElementById('u').addEventListener('input', report);
document.getElementById('p').addEventListener('input', report);
</script></body></html>`;
let filledRequests = [];
const server = http.createServer((req, res) => {
  if (req.url.startsWith('/filled')) filledRequests.push(req.url);
  res.writeHead(200, { 'Content-Type': 'text/html' });
  res.end(page);
});
server.listen(0, '127.0.0.1', () => {
  const port = server.address().port;
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'shanshui-autofill-'));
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
    await send({ cmd: 'open', site: 'autofill-test', url: `http://127.0.0.1:${port}/` });
    await new Promise((resolve) => setTimeout(resolve, 1200));
    const result = await send({ cmd: 'autofill', site: 'autofill-test', username: 'alice', password: 'secret-pass' });
    await new Promise((resolve) => setTimeout(resolve, 800));
    const output = { result, filledRequests };
    console.log(JSON.stringify(output));
    child.kill();
    server.close();
    await new Promise((resolve) => {
      if (child.exitCode !== null) return resolve();
      child.once('exit', resolve);
      setTimeout(resolve, 2000);
    });
    try { fs.rmSync(dataDir, { recursive: true, force: true }); } catch {}
    const ok = result.event === 'autofilled' && result.blocked === 2 &&
      filledRequests.some((url) => url.includes('u=alice')) &&
      filledRequests.some((url) => url.includes('p=secret-pass'));
    process.exit(ok ? 0 : 2);
  })().catch((error) => {
    console.error(error);
    try { child.kill(); } catch {}
    server.close();
    try { fs.rmSync(dataDir, { recursive: true, force: true }); } catch {}
    process.exit(1);
  });
});
