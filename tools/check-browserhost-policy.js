// Local browserhost resource-policy check. Build bin/browserhost-spike.exe first.
const http = require('http');
const { spawn } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');

const root = path.resolve(__dirname, '..');
const binary = process.env.BROWSERHOST_BIN || path.join(root, 'bin', 'browserhost-spike.exe');
const page = '<!doctype html><html><body><script src="/same.js"></script><script src="https://example.com/remote.js"></script></body></html>';
const server = http.createServer((req, res) => {
  if (req.url === '/same.js') {
    res.writeHead(200, { 'Content-Type': 'application/javascript' });
    res.end('window.SAME=1;');
    return;
  }
  res.writeHead(200, { 'Content-Type': 'text/html' });
  res.end(page);
});

server.listen(0, '127.0.0.1', () => {
  const port = server.address().port;
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'shanshui-policy-'));
  const child = spawn(binary, ['-control', '-user-data', dataDir], { windowsHide: true });
  let buffer = '';
  let nextId = 0;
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
    await send({ cmd: 'open', site: 'policy', url: `http://127.0.0.1:${port}/` });
    await new Promise((resolve) => setTimeout(resolve, 1800));
    const beforeNav = await send({ cmd: 'stats' });
    await send({ cmd: 'navigate', site: 'policy', url: 'https://example.com/' });
    await new Promise((resolve) => setTimeout(resolve, 800));
    const afterNav = await send({ cmd: 'stats' });
    console.log(JSON.stringify({ beforeNav, afterNav }));
    child.kill();
    server.close();
    await new Promise((resolve) => {
      if (child.exitCode !== null) return resolve();
      child.once('exit', resolve);
      setTimeout(resolve, 2000);
    });
    try { fs.rmSync(dataDir, { recursive: true, force: true }); } catch {}
    const ok = beforeNav.blocked >= 1 &&
      String(beforeNav.lastTarget).startsWith('https://example.com/remote.js') &&
      afterNav.blocked > beforeNav.blocked &&
      String(afterNav.lastTarget).startsWith('https://example.com/');
    process.exit(ok ? 0 : 2);
  })().catch((error) => {
    console.error(error);
    try { child.kill(); } catch {}
    server.close();
    fs.rmSync(dataDir, { recursive: true, force: true });
    process.exit(1);
  });
});

