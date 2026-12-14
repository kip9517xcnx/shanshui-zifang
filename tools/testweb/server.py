#!/usr/bin/env python3
"""Local-only browser test page for Shanshui tunnel/identity checks."""
import html
import json
import os
import shutil
import subprocess
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, quote, urlparse

BIND = "127.0.0.1"
PORT = int(os.environ.get("TESTWEB_PORT", "18080"))
NAME = "山水 · 内网测试页"


def esc(value):
    return html.escape(str(value), quote=True)


def page(title, body):
    return f"""<!doctype html>
<html lang="zh-CN"><head><meta charset="utf-8">
<meta name="viewport" content="width=device-width,initial-scale=1">
<title>{esc(title)} · {esc(NAME)}</title>
<style>
:root{{--bg:#f5f7fa;--card:#fff;--text:#1b1b1b;--muted:#5d5d5d;--line:#e5e7eb;--accent:#0067c0;--green:#0f7b0f;--warn:#9d5d00}}
*{{box-sizing:border-box}} body{{margin:0;background:var(--bg);color:var(--text);font:14px/1.6 "Segoe UI","Microsoft YaHei UI",sans-serif}}
main{{max-width:1040px;margin:0 auto;padding:28px 20px 60px}} h1{{font-size:24px;margin:0 0 6px}} h2{{font-size:16px;margin:24px 0 8px}}
p{{color:var(--muted);margin:6px 0}} a{{color:var(--accent)}} nav a{{margin-right:14px;white-space:nowrap}}
.card{{background:var(--card);border:1px solid var(--line);border-radius:12px;padding:16px 18px;margin:12px 0;box-shadow:0 1px 2px #0000000a}}
pre{{background:#f3f4f6;border:1px solid var(--line);border-radius:8px;padding:12px;overflow:auto;white-space:pre-wrap;word-break:break-word;font:12px/1.55 Consolas,monospace}}
code{{font-family:Consolas,monospace}} table{{border-collapse:collapse;width:100%}} th,td{{text-align:left;border-bottom:1px solid var(--line);padding:7px 8px;vertical-align:top}} th{{color:var(--muted);font-weight:600;width:220px}}
.pill{{display:inline-block;border-radius:999px;padding:1px 8px;background:#eef6ff;color:var(--accent);font-size:12px}} .ok{{color:var(--green)}} .warn{{color:var(--warn)}}
button{{border:1px solid var(--line);border-radius:8px;background:#fff;padding:5px 10px;cursor:pointer}} input{{border:1px solid var(--line);border-radius:8px;padding:6px 8px;min-width:260px}}
</style></head><body><main>
<header><h1>{esc(NAME)}</h1><p>只绑定 127.0.0.1 的浏览器指纹 / 来源 / Cookie 测试页</p>
<nav><a href="/">首页</a><a href="/fingerprint">指纹</a><a href="/ip">IP / 来源</a><a href="/cookie">Cookie</a><a href="/headers">请求头</a><a href="/slow">慢页面</a><a href="/redirect">跳转</a><a href="/download">下载</a><a href="/health">健康</a></nav></header>
{body}
</main></body></html>"""


def host_info():
    rows = []
    try:
        ss = shutil.which("ss")
        if ss:
            out = subprocess.check_output([ss, "-Htn", "state", "established", "( sport = :22 )"], text=True, timeout=2, stderr=subprocess.DEVNULL)
            peers = []
            for line in out.splitlines():
                parts = line.split()
                if len(parts) >= 3:
                    peers.append(parts[-1])
            rows = sorted(set(peers))
    except Exception as exc:
        rows = ["ss unavailable: " + str(exc)]
    return rows


class Handler(BaseHTTPRequestHandler):
    server_version = "ShanshuiTestWeb/1.0"

    def log_message(self, fmt, *args):
        print("%s %s" % (self.address_string(), fmt % args), flush=True)

    def send_page(self, title, body, status=200, headers=None):
        data = page(title, body).encode("utf-8")
        self.send_response(status)
        self.send_header("Content-Type", "text/html; charset=utf-8")
        self.send_header("Cache-Control", "no-store")
        self.send_header("Content-Length", str(len(data)))
        for key, value in (headers or []):
            self.send_header(key, value)
        self.end_headers()
        self.wfile.write(data)

    def do_GET(self):
        parsed = urlparse(self.path)
        path = parsed.path
        query = parse_qs(parsed.query)
        if path == "/health":
            self.send_json({"ok": True, "bind": BIND, "port": PORT})
            return
        if path == "/favicon.ico":
            self.send_response(204)
            self.end_headers()
            return
        if path == "/":
            self.home()
            return
        if path == "/fingerprint":
            self.fingerprint()
            return
        if path == "/ip":
            self.ip_info()
            return
        if path == "/cookie":
            self.cookie(query)
            return
        if path == "/headers":
            self.headers_page(query)
            return
        if path == "/slow":
            self.slow(query)
            return
        if path == "/redirect":
            target = query.get("to", ["/"])[0]
            self.send_response(302)
            self.send_header("Location", target)
            self.send_header("Cache-Control", "no-store")
            self.end_headers()
            return
        if path == "/download":
            body = b"shanshui-test-download\n"
            self.send_response(200)
            self.send_header("Content-Type", "application/octet-stream")
            self.send_header("Content-Disposition", 'attachment; filename="shanshui-test.txt"')
            self.send_header("Content-Length", str(len(body)))
            self.end_headers()
            self.wfile.write(body)
            return
        self.send_page("404", "<div class='card'><h2>404</h2><p>路径不存在。</p></div>", 404)

    def do_POST(self):
        length = int(self.headers.get("Content-Length", "0") or "0")
        raw = self.rfile.read(min(length, 65536))
        body = "<div class='card'><h2>POST 回显</h2><pre>" + esc(raw.decode("utf-8", "replace")) + "</pre></div>"
        self.send_page("POST", body)

    def send_json(self, value):
        data = json.dumps(value, ensure_ascii=False).encode("utf-8")
        self.send_response(200)
        self.send_header("Content-Type", "application/json; charset=utf-8")
        self.send_header("Cache-Control", "no-store")
        self.send_header("Content-Length", str(len(data)))
        self.end_headers()
        self.wfile.write(data)

    def home(self):
        peers = host_info()
        body = f"""<div class="card"><h2>快速开始</h2>
<p>本页只监听 <code>{esc(BIND)}:{PORT}</code>。通过山水本地转发访问时，HTTP 看到的 peer 会是 <code>127.0.0.1</code>，真实 SSH 来源见下方。</p>
<ul><li><a href="/fingerprint">查看浏览器指纹</a></li><li><a href="/ip">查看 HTTP 与 SSH 来源</a></li><li><a href="/cookie">测试 Cookie 身份</a></li></ul></div>
<div class="card"><h2>当前 SSH peer</h2><pre>{esc(chr(10).join(peers) or "(无)")}</pre></div>"""
        self.send_page("首页", body)

    def fingerprint(self):
        script = r'''
(async () => {
  const out = {};
  const safe = (fn, fallback = null) => { try { return fn(); } catch (e) { return "ERROR: " + e; } };
  out.url = location.href;
  out.time = new Date().toISOString();
  out.userAgent = navigator.userAgent;
  out.appVersion = navigator.appVersion;
  out.platform = navigator.platform;
  out.language = navigator.language;
  out.languages = navigator.languages;
  out.cookieEnabled = navigator.cookieEnabled;
  out.doNotTrack = navigator.doNotTrack;
  out.globalPrivacyControl = navigator.globalPrivacyControl;
  out.hardwareConcurrency = navigator.hardwareConcurrency;
  out.deviceMemory = navigator.deviceMemory;
  out.maxTouchPoints = navigator.maxTouchPoints;
  out.webdriver = navigator.webdriver;
  out.screen = { width: screen.width, height: screen.height, availWidth: screen.availWidth, availHeight: screen.availHeight, colorDepth: screen.colorDepth, pixelDepth: screen.pixelDepth };
  out.viewport = { innerWidth, innerHeight, outerWidth, outerHeight, devicePixelRatio };
  out.timezone = Intl.DateTimeFormat().resolvedOptions().timeZone;
  out.locale = Intl.DateTimeFormat().resolvedOptions().locale;
  out.colorScheme = matchMedia("(prefers-color-scheme: dark)").matches ? "dark" : "light";
  out.reducedMotion = matchMedia("(prefers-reduced-motion: reduce)").matches;
  out.connection = navigator.connection ? { effectiveType: navigator.connection.effectiveType, downlink: navigator.connection.downlink, rtt: navigator.connection.rtt } : null;
  out.cookie = document.cookie;
  out.storage = await safe(async () => { const e = await navigator.storage.estimate(); return { usage: e.usage, quota: e.quota }; });
  out.webview = { chromeWebview: typeof window.chrome?.webview, wails: typeof window.wails, wailsObject: typeof window._wails };
  out.webrtc = { RTCPeerConnection: typeof RTCPeerConnection, RTCDataChannel: typeof RTCDataChannel };
  out.webgl = safe(() => { const c = document.createElement("canvas"); const gl = c.getContext("webgl") || c.getContext("experimental-webgl"); if (!gl) return null; const ext = gl.getExtension("WEBGL_debug_renderer_info"); return { vendor: gl.getParameter(gl.VENDOR), renderer: gl.getParameter(gl.RENDERER), unmaskedVendor: ext ? gl.getParameter(ext.UNMASKED_VENDOR_WEBGL) : null, unmaskedRenderer: ext ? gl.getParameter(ext.UNMASKED_RENDERER_WEBGL) : null }; });
  out.canvas = safe(() => { const c = document.createElement("canvas"); c.width = 240; c.height = 60; const x = c.getContext("2d"); x.textBaseline = "top"; x.font = "16px sans-serif"; x.fillStyle = "#f60"; x.fillRect(0, 0, 240, 60); x.fillStyle = "#069"; x.fillText("山水 test 123 你好", 4, 8); return c.toDataURL(); });
  out.userAgentData = await safe(async () => navigator.userAgentData ? { brands: navigator.userAgentData.brands, mobile: navigator.userAgentData.mobile, platform: navigator.userAgentData.platform, highEntropy: await navigator.userAgentData.getHighEntropyValues(["architecture","bitness","model","platformVersion","uaFullVersion","fullVersionList"]) } : null);
  document.getElementById("out").textContent = JSON.stringify(out, null, 2);
})();
'''
        body = f"""<div class="card"><h2>浏览器指纹</h2><p>全部在前端采集；不会请求外部资源。</p><button onclick="navigator.clipboard && navigator.clipboard.writeText(document.getElementById('out').textContent)">复制 JSON</button><pre id="out">正在采集…</pre></div><script>{script}</script>"""
        self.send_page("指纹", body)

    def ip_info(self):
        headers = "\n".join(f"{k}: {v}" for k, v in self.headers.items())
        peers = "\n".join(host_info()) or "(无)"
        body = f"""<div class="card"><h2>HTTP 看到的客户端</h2><table>
<tr><th>REMOTE_ADDR</th><td><code>{esc(self.client_address[0])}</code></td></tr>
<tr><th>HTTP Host</th><td><code>{esc(self.headers.get('Host', ''))}</code></td></tr>
<tr><th>X-Forwarded-For</th><td><code>{esc(self.headers.get('X-Forwarded-For', '(无)'))}</code></td></tr>
<tr><th>X-Real-IP</th><td><code>{esc(self.headers.get('X-Real-IP', '(无)'))}</code></td></tr>
</table><p class="warn">经 SSH 本地转发访问时，HTTP peer 固定为 127.0.0.1；真实来源看 SSH peer。</p></div>
<div class="card"><h2>当前 SSH peer（ss 127.0.0.1:22 已建立连接）</h2><pre>{esc(peers)}</pre></div>
<div class="card"><h2>请求头</h2><pre>{esc(headers)}</pre></div>"""
        self.send_page("IP / 来源", body)

    def cookie(self, query):
        name = query.get("set", [""])[0]
        clear = "clear" in query
        headers = []
        if clear:
            headers.append(("Set-Cookie", "shanshui_test=; Path=/; Max-Age=0; SameSite=Lax"))
        elif name:
            headers.append(("Set-Cookie", "shanshui_test=" + quote(name, safe="") + "; Path=/; SameSite=Lax"))
        cookie_header = self.headers.get("Cookie", "")
        body = f"""<div class="card"><h2>Cookie 测试</h2>
<p>当前请求 <code>Cookie</code>：</p><pre>{esc(cookie_header or "(空)")}</pre>
<p>同隧道多个站点应共享；不同隧道应隔离。</p>
<form method="get" action="/cookie"><input name="set" placeholder="设置值，例如 user-a" value=""><button type="submit">设置 Cookie</button></form>
<p><a href="/cookie?clear=1">清除 Cookie</a> · <a href="/cookie">刷新</a></p>
<div id="jscookie" class="warn">document.cookie 读取中…</div></div>
<script>document.getElementById('jscookie').textContent = 'document.cookie: ' + (document.cookie || '(空)');</script>"""
        self.send_page("Cookie", body, headers=headers)

    def headers_page(self, query):
        headers = "\n".join(f"{k}: {v}" for k, v in self.headers.items())
        q = json.dumps({k: v for k, v in query.items()}, ensure_ascii=False, indent=2)
        body = f"<div class='card'><h2>请求头</h2><pre>{esc(headers)}</pre></div><div class='card'><h2>Query</h2><pre>{esc(q)}</pre></div>"
        self.send_page("请求头", body)

    def slow(self, query):
        import time
        ms = max(0, min(int(query.get("ms", ["1000"])[0] or "1000"), 10000))
        time.sleep(ms / 1000.0)
        self.send_page("慢页面", f"<div class='card'><h2>等待完成</h2><p>已等待 <b>{ms} ms</b>。</p><p><a href='/'>返回</a></p></div>")


if __name__ == "__main__":
    server = ThreadingHTTPServer((BIND, PORT), Handler)
    print(f"test web listening on http://{BIND}:{PORT}", flush=True)
    server.serve_forever()
