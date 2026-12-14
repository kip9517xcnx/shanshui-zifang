// Local browserhost window/download/permission/dialog policy check.
const http = require('http');
const { spawn } = require('child_process');
const fs = require('fs');
const os = require('os');
const path = require('path');

const root = path.resolve(__dirname, '..');
const binary = process.env.BROWSERHOST_BIN || path.join(root, 'bin', 'browserhost-spike.exe');
const pages = {
  '/newwindow': '<!doctype html><script>window.open("https://example.com/popup")</script>',
  '/download': '<!doctype html><a id="d" download="x.txt" href="/file.txt">x</a><script>document.getElementById("d").click()</script>',
  '/permission': '<!doctype html><script>navigator.geolocation.getCurrentPosition(()=>{},()=>{})</script>',
  '/dialog': '<!doctype html><script>alert("hello")</script>',
};
const server = http.createServer((req, res) => {
  if (req.url === '/file.txt') {
    res.writeHead(200, { 'Content-Type': 'text/plain', 'Content-Disposition': 'attachment; filename="x.txt"' });
    res.end('download');
    return;
  }
  res.writeHead(200, { 'Content-Type': 'text/html' });
  res.end(pages[req.url] || '<!doctype html>ok');
});
server.listen(0, '127.0.0.1', () => {
  const port = server.address().port;
  const dataDir = fs.mkdtempSync(path.join(os.tmpdir(), 'shanshui-security-'));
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
    let previous = 0;
    const results = {};
    for (const [route, label] of [['/newwindow', 'newWindow'], ['/download', 'download'], ['/permission', 'permission'], ['/dialog', 'dialog']]) {
      await send({ cmd: 'open', site: 'security-' + label, url: `http://127.0.0.1:${port}${route}` });
      await new Promise((resolve) => setTimeout(resolve, 1200));
      const stats = await send({ cmd: 'stats' });
      results[label] = { delta: stats.blocked - previous, lastReason: stats.lastReason };
      previous = stats.blocked;
    }
    console.log(JSON.stringify(results));
    child.kill();
    server.close();
    await new Promise((resolve) => {
      if (child.exitCode !== null) return resolve();
      child.once('exit', resolve);
      setTimeout(resolve, 2000);
    });
    try { fs.rmSync(dataDir, { recursive: true, force: true }); } catch {}
    const ok = results.newWindow.delta >= 1 && results.download.delta >= 1 && results.permission.delta >= 1 && results.dialog.delta >= 1;
    process.exit(ok ? 0 : 2);
  })().catch((error) => {
    console.error(error);
    try { child.kill(); } catch {}
    server.close();
    try { fs.rmSync(dataDir, { recursive: true, force: true }); } catch {}
    process.exit(1);
  });
});


