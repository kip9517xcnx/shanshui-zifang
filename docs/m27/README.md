# M27 · 浏览器白名单与交互补齐

依据：与用户逐条核查后的沟通记录（原始会话 99 轮、94 条真实用户发言），只实现有对话依据的缺口。托盘、需求文档里的 P1/P2、未确认项不进入本里程碑。

## 进度

| 切片 | 状态 | 版本 |
|---|---|---|
| M27.1 隧道级白名单 | 完成 | v0.9.11 |
| M27.2 “允许一次”经代理可达 | 完成 | v0.9.12 |
| M27.3 新窗口/新标签语义 | 完成 | v0.9.13 |
| M27.4 未知 POST 顶层导航阻断 | 完成 | v0.9.14 |
| M27.5 起始页、新标签按钮、全部本地转发 | 完成 | v0.9.15 |
| M27.6 会话恢复移到浏览器内 | 完成 | v0.9.16 |
| M27.7 已保存 SOCKS5 选择器 | 完成 | v0.9.17 |

## M27.1 隧道级白名单

### 问题
用户确认的是“隧道浏览器 = 独立白名单”，但旧实现把白名单存在每个标签（站点）上：
- 页面策略只拿本标签的 `AllowHosts`；
- 代理拿整条隧道的并集；
- 永久允许写回触发提示的那个标签；
- 没有标签时无法配置白名单。

### 改动
- `profile.State` 新增 `TunnelWhitelists map[tunnelID][]host`；`SetTunnelWhitelist` 写入并清理同隧道的旧 `Site.AllowHosts`，`TunnelWhitelist` 合并旧字段保证升级兼容。
- 主程序新增 `tunnel:whitelist-save` 事件；`tunnelAllowedHosts` 改为“隧道白名单 ∪ 该隧道所有书签的外部 host”。
- 打开标签时页面策略使用整条隧道的白名单，所有标签一致。
- 永久允许提示改为写入隧道白名单，并立即刷新代理、所有已打开标签和起始页策略。
- 浏览器宿主新增 `tunnel-policy` 控制命令，一次更新该隧道全部标签。
- 管理端“浏览器”卡片新增隧道级“白名单”编辑；标签编辑器不再编辑白名单。
- 白名单变化导致共享宿主 ↔ 专用代理宿主切换时，自动关闭并重开该隧道的标签，避免旧的共享宿主无法出站。

### 验证
- `go test ./internal/profile` 通过（新增合并/迁移/重启持久化用例）。
- `go test ./internal/browserhost ./internal/browserpolicy` 通过。
- 根包新增 `TestTunnelAllowedHostsUsesTunnelWhitelist`、`TestTunnelWhitelistDrivesHostKey` 通过。
- `go build . ./internal/...`、`npm run build` 通过。

### 证据
- `internal/profile/store.go`
- `internal/profile/store_test.go`
- `tunnel_proxy.go`
- `browser_hosts.go`
- `frontend/src/pages/SitesPage.tsx`

## M27.2 “允许一次”经代理可达

### 问题
点“允许一次”后，页面导航策略放行了，但隧道 HTTP CONNECT 代理仍按永久白名单拒绝，目标域名实际打不开。

### 改动
- `tunnelAllowList` 增加 60 秒单次令牌：`AllowOnce(host)`，首次代理连接即消费；离线/停止时清空。
- 主程序在 `allow-once`（含永久写入失败回退）时先给代理发令牌，再让 browserhost 继续导航。
- 单次令牌只影响代理放行，不写入隧道白名单。
- 说明：HTTPS 经一个 CONNECT 承载同域请求，令牌消费后该连接内同域子资源仍可加载；跨域子资源仍按白名单拦截。HTTP 明文请求按首个请求消费。这是代理层能看到的数据边界。

### 验证
- 新增 `TestTunnelAllowListAllowOnce`：首次允许、消费后拒绝、清空、过期。
- 新增 `TestTunnelProxyAllowOnceConnects`：真实 `httpproxy` listener，未授权 CONNECT 403 → `AllowOnce` 后 200 → 再次 403。
- `go build . ./internal/...` 通过。

## M27.3 新窗口/新标签语义

### 目标
按用户确认的规则：
- 有用户手势、目标已在隧道白名单/本地转发内 → 在同一隧道浏览器开新标签；
- 有用户手势、目标未知 → 新标签进入正常“单次/永久/拒绝”提示；
- 无用户手势的自动弹窗 → 直接阻断并计入拦截数；
- 绝不打开系统浏览器。

### 改动
- `NewWindowRequested` 使用 `GetIsUserInitiated()` 区分手势；不再一律阻断。
- 新标签创建延迟到 `WM_APP+1` 消息处理，避免在 WebView2 回调里嵌套消息泵导致页面卡住。
- 未知目标的新标签用打开者 origin 作为策略种子（`PageOptions.PolicyURL`），导航时自然触发原有域名提示。
- 新标签继承打开者的白名单、权限、登录态、WebRTC/外部代理设置。
- 非隧道窗口（旧 `OpenIdentity` 路径）仍直接阻断。

### 验证
- 真实 WebView2 集成测试 `TestNewWindowWithoutGestureDoesNotOpenTab`：
  - 等待 6 秒越过 Chromium 瞬态用户激活后执行 `window.open`：不建标签，拦截计数增加；
  - 有瞬态激活打开已允许目标：同隧道新增“新标签 · site.test”；
  - 有瞬态激活打开未知目标：新增“外部 · unknown.test”标签并发出 `DomainPrompt`，拒绝后回到阻断页。
- `go build . ./internal/...` 通过。

### 备注
- 未在页面里覆盖 `window.open`，避免增加指纹面；直接依赖 WebView2 的 `IsUserInitiated`。

## M27.4 未知 POST 顶层导航阻断

### 目标
按助手定案、用户授权决定：未知域名的 POST/307/308 顶层导航不提供“允许一次”，直接阻断并提示先加白名单；GET 仍走单次/永久/拒绝。

### 改动
- `NavigationStarting` 通过请求头 `Content-Type` / `Content-Length` 识别带请求体的导航；未知域名直接显示“POST 请求已阻断”，不进入域名提示。
- 修复两个本地 COM 绑定的 out 指针错误：
  - `ICoreWebView2HttpRequestHeaders.GetHeader`
  - `ICoreWebView2HttpHeadersCollectionIterator.GetCurrentHeader`
- 该判断发生在“允许一次”之前，避免把 POST 重放成 GET 丢请求体。

### 验证
- 新增真实 WebView2 集成测试 `TestUnknownPostNavigationBlockedWithoutPrompt`：表单 POST 到未知域名 → 拦截计数增加、页面显示 POST 阻断文案、不产生 `DomainPrompt`。
- 既有 GET 未知域名提示测试继续通过。

## M27.5 起始页、新标签按钮、全部本地转发

### 问题
用户明确要求“可以单独启动这个隧道的浏览器，来浏览我们想浏览的网页”。旧起始页只有说明文字，工具条没有新标签按钮，且同隧道的其他本地转发端口会被导航策略拦掉。

### 改动
- 起始页改为隧道数据驱动：列出该隧道的预设标签、全部本地转发、隧道白名单；条目用 `target="_blank"` 在同一个隧道浏览器开新标签。
- 工具条新增“+ 新标签”：回到并刷新起始页，从条目中选择目标。
- 新增 `LocalOrigins`：每条本地转发的 `http/https://127.0.0.1:<port>` 在整条隧道的所有标签中放行；未配置的 loopback 端口仍拒绝。
- `tunnel-open` / `tunnel-open-tab` / `tunnel-policy` 协议携带 `home` 和 `localOrigins`，白名单或转发变化时刷新已打开的标签与起始页。
- 起始页仍用内部 HTML，不加载外部资源、不执行脚本。

### 验证
- `TestNavigationPolicyLocalOrigins`：配置端口放行、未配置端口/其他 loopback/外部域名拒绝、清空后失效。
- `TestHomePageHTMLRendersTunnelEntries`：起始页包含标签、转发、白名单和 `target="_blank"`，无脚本。
- 真实 WebView2 `TestTunnelHomePageAndLocalForwardOrigins`：
  - 起始页显示预设标签和转发；
  - 导航到第二个已配置本地端口成功；
  - 导航到未配置的第三个 loopback 端口显示阻断页；
  - 点击“+ 新标签”回到起始页。

## M27.6 会话恢复移到浏览器内

### 目标
用户确认：标签恢复提示放在“隧道浏览器启动后的一个弹窗”；正常关闭记录 clean，未正常关闭按崩溃处理；恢复所有未正常关闭的标签，而不是只恢复保留登录的书签。

### 改动
- 会话文件升级为每隧道 `sessions[tunnelID] = {dirty, tabs[]}`；旧 v1 全局会话自动迁移。
- browserhost 在标签打开/关闭时发送 `tabs-snapshot`（名称、URL、是否保留登录），包含隐私标签和手动/白名单标签；不再只从保留登录的书签推导。
- 主程序只在**打开该隧道浏览器**时检查该隧道 dirty；在浏览器窗口内用原生 `MessageBoxW` 询问“是否恢复 N 个标签”。
- 恢复时按当前隧道重新校验：本地端口必须在当前转发里，外部域名必须在隧道白名单/书签权限里；无效项跳过。
- 关闭隧道浏览器窗口标记该隧道 clean；应用正常退出标记全部 clean；浏览器宿主崩溃保留 dirty。
- 移除主程序启动时的全局恢复弹窗和相关前端 UI。
- 增加 `SHANSHUI_SESSION_PROMPT=yes/no` 自动化钩子，测试不弹真实模态框。

### 验证
- `internal/browsersession`：每隧道 dirty/clean 往返、旧 v1 迁移、损坏文件拒绝。
- 根包：`TestUpdateTunnelSessionPersistsEveryTab`（隐私标签也持久化）、`TestSessionTabAllowedUsesTunnelWhitelist`（白名单/子域放行，非法 URL/未配置 loopback 拒绝）。
- browserhost：`TestTunnelTabsSnapshotAndSessionPrompt` 验证快照内容与原生提示的 yes/no 返回。

## M27.7 已保存 SOCKS5 选择器

### 问题
用户明确要求“可以选择已有隧道，或者已保存的 socks5，也可以同时在这里新增隧道或者 socks5”。旧界面的“选择已保存 SOCKS5”只是添加一个默认 127.0.0.1:1080 的新跳，没有保存实体，也没有选择列表。

### 改动
- 加密 profile store 新增 `SavedProxy`（名称、host、port、用户名、密码），密码只在加密文件中，`proxy:list` 不返回密码。
- 新增 `proxy:list-request` / `proxy:list` 事件，启动和解锁后加载。
- 向导“选择已保存 SOCKS5”改为真实下拉列表；选择后加入 `proxyId`，保存隧道时后端从保存项填充 host/port/用户名/密码。
- “+ 新增 SOCKS5”仍可现场填写；保存隧道时自动写入已保存代理，下次可直接选择。按 host/port/用户名/密码去重。
- 手动修改已选跳的 host/port/用户名会清除 `proxyId`，避免被保存项覆盖。
- 隧道 profile 保存完整副本，删除保存项不影响已有隧道（本轮未加删除 UI）。

### 验证
- `internal/profile`：保存代理加密往返、读取、删除。
- 根包 `TestResolveChainProxiesSavesInlineAndFillsSelected`：现场新增自动保存、按 proxyId 填充、重复凭据不重复保存。
- `npm run build` 通过。

## 后续修复：新增外部站点时迁移当前隧道浏览器（v0.9.34）

现象：给隧道新增一个外部站点（例如 Telegram）后，从该站点跳转到它的子域（`telegram.org` → `web.telegram.org`）仍提示“该隧道未启用外部代理”，要求重新打开标签。

原因：`tunnelAllowedHosts` 会把外部站点的主机计入隧道白名单，但 `onSiteSave` 没有像白名单保存那样调用 `migrateTunnelBrowserIfNeeded`。如果浏览器窗口是在本地-only 共享宿主里打开的，现有 Page 的 `allowExternal` 仍为 false，直到手动重开浏览器。

修复：`onSiteSave` 在保存站点、刷新代理允许列表后，调用 `migrateTunnelBrowserIfNeeded(tunnelID)`，把当前隧道的已打开浏览器迁移到带代理的隧道宿主，再更新标签策略。

说明：
- 外部站点访问必须同时满足“隧道白名单/站点主机 + 每隧道代理”；只在 SSH 入口链里加代理不会自动给浏览器启用外部代理。
- `telegram.org` 规则允许 `web.telegram.org`；如果页面后续空白，通常还需要补齐 Telegram 使用的 CDN/API 主机，且当前资源策略只允许 http/https，WebSocket 资源仍会被阻断。

> 注：M30.2 起每个隧道固定使用自己的 browserhost/代理宿主，不再在共享本地宿主和隧道宿主之间切换；上面这次迁移调用已删除。
