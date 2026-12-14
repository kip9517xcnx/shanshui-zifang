# M20：浏览器列表、白名单与每隧道出站代理（v0.9.3）

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.9.3 |
| 结论 | **每隧道独立浏览器环境 + 独立 HTTP 代理 + 白名单导航 + 未知域名确认已通过单元/集成/应用级验证** |
| 证据 | [all-tests-green.txt](all-tests-green.txt) · [proxy-e2e.txt](proxy-e2e.txt) · [domain-prompt.txt](domain-prompt.txt) |

---

## 1. 本阶段完成

### M20-A：浏览器列表与白名单匹配器（v0.9.1）

- “站点”页改为“浏览器”页；
- 按隧道分组展示浏览器；
- 手动站点显示为标签 chip；自动权限（本地转发）只展示为说明；
- `internal/browserpolicy` 匹配器：
  - `www.baidu.com` 允许自身与子域名；
  - 拒绝父域、兄弟域、`www.baidu.com.evil.com`；
  - IP 精确匹配；URL 自动提取 host；
  - `NormalizeValues` 负责去重/小写/URL→host；`IsLoopback` 识别本地地址。

### M20-B：每隧道 HTTP CONNECT 代理核心

- `internal/httpproxy`：
  - CONNECT 隧道与 absolute-form HTTP 请求；
  - 所有出站连接必须经过注入的 `Dialer`，无任何直连回退；
  - nil `Allow` 默认拒绝全部；支持基本代理认证；
  - 关闭时清理活动连接与复制循环。

### M20-C：连接后启动每隧道代理

- 隧道 connected 时为该隧道创建 `127.0.0.1:<随机端口>` 监听；
- 代理 dialer 指向该隧道的 SSH dialer；
- 应用退出时关闭全部代理；
- 真实服务器验证：`curl -x <proxy> https://api.ipify.org` 返回服务器出口 IP。

### M20-D：浏览器接入每隧道代理与白名单

| 变更 | 说明 |
|---|---|
| 每隧道一个 browserhost | WebView2 代理是环境级设置，独立路由必须使用独立 Environment；browserhost 同时是进程边界 |
| 每隧道独立 UDF | `data/webview2-browser/hosts/tunnel-<hash>`，同一域名在不同隧道互不共享 Cookie/缓存 |
| 代理地址固定 | 代理监听在隧道生命周期内保持不变；SSH 重连只替换 dialer，浏览器无需重启 |
| 离线 fail-closed | 隧道离线时 dialer 为 nil，代理返回 502；浏览器绝不直连外部 |
| 白名单持久化 | `profile.Site.allowHosts`，随 DPAPI/可移植加密存档；站点大小写/重复自动归一 |
| 外部站点 | 站点地址可以是白名单内的外部 http/https；外部地址必须绑定隧道 |
| 导航策略 | 页面允许初始 origin + 白名单 host（含子域名）；其他顶层导航显示阻断页，其他子资源返回 403；白名单中的回环地址不跨端口放行 |
| 运行中更新 | 保存/删除白名单时同步更新代理 allow list 与已打开标签的导航策略 |
| 浏览器参数 | 生产不再使用测试参数；显式 `--proxy-server` + `--proxy-bypass-list=127.0.0.1;localhost`；测试模式才追加后台节流参数 |
| 管理 UI | 标签编辑器增加“外部白名单（每行一个域名，含子域名）” |

### M20-E：未知域名提示

- 顶层导航到非白名单外部域名时，browserhost 取消导航并发 `domain-prompt`；
- 管理端模态提供“拒绝 / 允许一次 / 永久允许”；
- 永久允许写入站点 `allowHosts`，立即刷新代理 allowlist 与当前页面策略；重启后仍有效；
- 允许一次仅放行本次顶层导航，再次访问仍会提示；
- 拒绝显示阻断页；
- 子资源仍然静默阻断，不触发弹窗；
- 浏览器宿主退出时清理待确认项，管理端模态同步关闭。

---

## 2. 验证

### 单元/集成

```text
go test ./... 全绿
```

关键新增测试：

- `TestNavigationPolicyWhitelist`：白名单顶层导航/子资源放行、父域/相似域拒绝、运行中更新；
- `TestNavigationPolicyLoopbackWhitelistDoesNotWidenPorts`：回环白名单不能访问其他本地端口；
- `TestPerTunnelProxyRoutesSameHostIndependently`：**真实 WebView2**，两个 Host 打开同一 `http://same.example/`，分别经两个代理拿到 `proxy-A` / `proxy-B`；
- `TestUnknownDomainPromptAllowOnceDenyPermanent`：**真实 WebView2**，允许一次/再次提示/拒绝阻断/永久允许不再提示；
- `TestPersistDomainAllow`：永久允许写入站点白名单且不重复；
- `TestBrowserHostArgsProxyFailClosed`：离线隧道使用死代理，且 loopback 绕过；
- `TestTunnelAllowList` / `TestTunnelDialerFailsClosedWhenOffline`；
- `TestNormalizeValues` / `TestIsLoopback`。

### 应用级（隐藏测试模式 + CDP）

1. 创建“代理隧道 A/B”和两个外部标签 `https://example.com/`，白名单 `example.com`；
2. 打开两个隧道浏览器，日志出现两条独立记录：

```text
tunnel proxy started: tunnel-88357cw addr=127.0.0.1:60649
browserhost started tunnel="tunnel-88357cw" pid=18872 proxy="127.0.0.1:60649" ... hosts\tunnel-8721369259dc0a2d
tunnel proxy started: tunnel-kny4ea9 addr=127.0.0.1:60661
browserhost started tunnel="tunnel-kny4ea9" pid=15460 proxy="127.0.0.1:60661" ... hosts\tunnel-1d4db304ec2429bb
```

3. 代理行为（两个隧道均离线）：

```text
curl -x http://127.0.0.1:60649 http://example.com/     -> 502  （无隧道 dialer，不直连）
curl -x http://127.0.0.1:60649 http://blocked.example/  -> 403  （不在白名单）
```

4. 重启应用后 `profiles 2 tunnels, 2 sites`，编辑“示例 A”仍显示起始地址与白名单 `example.com`。
5. 通过 CDP 注入 `browser:domain-prompt`，管理端出现“站点请求访问外部域名”模态，包含拒绝/允许一次/永久允许；注入 `browser:domain-prompt-cancelled` 后模态消失。

---

## 3. 边界与后续

- 子资源仍按“同 origin + 白名单”阻断；尚未提供按站点的 CDN 例外 UI（白名单本身可当例外用）。
- 浏览器宿主数等于“使用过浏览器的隧道数”；每个宿主是一个 Go 进程 + 一个 WebView2 环境，内存高于单环境方案，但这是同域名跨隧道独立路由的必要代价。
- **存量登录态**：M20-D 之前所有隧道共享 `data/webview2-browser`；升级后每个隧道使用独立 UDF，旧 Cookie/登录态不会自动迁移，首次打开需重新登录一次。旧目录可保留作回滚，确认无误后手动删除。
- 管理页的“浏览器宿主”状态已聚合多个宿主（`hosts` 字段），UI 仍显示首个 PID。
- 自动权限（本地转发）不显示为标签；白名单只影响外部域名。
