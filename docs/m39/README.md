# M39 · Route 界面与运行时切换（v0.10.1）

| 项 | 内容 |
|---|---|
| 状态 | 实现完成，构建/单测通过；真机界面验收待你启动确认 |
| 日期 | 2026-11-25 |
| 关联 | [M38 后端内核](../m38/README.md)、[M38 设计稿](../m38/design.md)、[架构设计](../03-架构设计.md) |

---

## 1. 本批完成

### 主界面切换

- 左侧导航改为：**服务器 / 代理 / 链路 / 转发 / 浏览器 / 日志 / 设置**。
- 删除旧 `TunnelsPage` / `ChainsPage` / `SitesPage` / `NewTunnelWizard` / `ChainTestResult`；新页面不再引用旧 tunnel 类型。
- 主窗口标题与文案改为“安全链路”；托盘菜单改为按浏览器/转发展示。
- 状态栏显示浏览器连接数与运行中的转发数。

### 新页面

- **服务器**：SSH 连接 CRUD、密码/私钥、入口链路、测试、指纹查看/重置、引用列表、活动连接。
- **代理**：SOCKS5 CRUD、入口链路、测试、引用列表；密码只写不回显。
- **链路**：有序轨道编辑器（添加/上移/下移/删除）、后端 `route:preview` 展开预览、首跳入口链/出口/警告展示、测试、引用检查。
- **转发**：绑定服务器、本地端口 → 远端、AutoStart、启动/停止、端口冲突、实时流量、链路状态。
- **浏览器**：独立身份、绑定链路或仅本机、站点/书签、浏览器白名单、打开浏览器/站点、只读密码查看、删除确认。
- 设置/日志保留原有功能；设置页备份列表包含 `.pre-route.bak`。

### 运行时切换

- 启动 `attachStore` 后执行 `MigrateRoutes()` + `Flush()`；首次迁移写 `.pre-route.bak`。
- 新运行时：`route.Manager`（Acquire/Release、稳定 hopRuntime、sshauth）、`forwardgroup.Manager`、`browserruntime`、每浏览器 `browserproxy`。
- 浏览器宿主按 `Browser.ID` 建立独立进程/WebView2 Profile/代理/任务栏；`Browser.ID = 旧隧道 ID` 保留旧身份。
- 转发按服务器分组共享一个 `fwd:<serverID>` Session；AutoStart 从旧 `AutoConnectOnNextStart` 迁移；M45 起退出不再把运行状态写回 AutoStart，启动时由设置页总开关与每条转发的 AutoStart 共同决定。
- 主机密钥：`sshauth` 按地址 pending；主窗口队列确认/拒绝/重置；确认后等待中的 Session 自动重试；后台轮询覆盖自动启动的转发。
- 浏览器链路状态映射到浏览器状态栏（connected/connecting/retrying/waiting/failed），断线页自动重试仅在恢复 connected 时触发。
- 托盘：摘要、浏览器列表（打开）、转发列表（启动/停止）、停止全部、退出；退出确认统计浏览器/转发。
- 日志与导出统一脱敏；旧 `tunnel:list` 不再包含 SOCKS5 密码。

### 数据与兼容

- schema v3 增量字段；旧 `profiles / sites / savedProxies / credentials / vault / settings / knownHosts / tunnelWhitelists / tunnelWindows` 全部保留。
- 迁移映射：旧 tunnel → Server + 入口 Route + 浏览器 Route + Browser + ForwardRule；站点保留 `TunnelID` 并补 `BrowserID`；本地站点归入 `__local__`；悬空站点建占位浏览器。
- `Browser.ID` 保留旧隧道 ID，因此：
  - WebView2 Profile / Cookie / Login Data 路径不变；
  - 任务栏 AUMID/图标不变；
  - 窗口位置、白名单、会话恢复键不变；
  - 密码查看路径不变。
- 旧字段是迁移快照；降级旧版本仍可读取，不做新→旧双写。

---

## 2. 验证

```text
go test ./internal/... .        通过
npm --prefix frontend run build 通过
生产构建                        bin/shanshui.exe（v0.10.1，含图标/manifest）
```

真实数据迁移演练（只读副本，仅输出数量）：

```text
profiles=1 servers=1 proxies=0 routes=1 forwards=0 browsers=1 warnings=0
.pre-route.bak 生成
```

未完成：**真机启动与界面验收**。生产 exe 未自动启动，避免 Windows 拦截影响你正常使用。

---

## 3. 真机验收清单

1. 启动 `bin\shanshui.exe`，确认旧数据迁移后：
   - 服务器页出现原隧道对应的服务器；
   - 浏览器页出现原隧道对应的浏览器；
   - 浏览器卡片中的站点/书签仍在；
   - 打开该浏览器，确认 Cookie/登录态、窗口位置、任务栏图标与旧版一致。
2. 新建服务器（密码/私钥各一次），测试主机指纹确认、确认后自动重试。
3. 新建代理；新建链路 `[代理, 服务器]`、`[服务器, 代理]`；预览/保存/测试；确认最后一跳标记“出口”。
4. 新建转发（绑定服务器），启动后访问 `127.0.0.1:<port>`；确认入口链生效、端口冲突提示、停止后连接失败。
5. 新建浏览器并绑定链路，打开外部站点；确认白名单授权、代理 fail-closed、断线重试页。
6. A/B 两个浏览器同时打开，确认任务栏两个入口、Cookie/代理/窗口互不影响。
7. 删除引用中的服务器/代理/链路，确认被拒绝并提示引用；解除引用后可删除。
8. 设置：主题、Keepalive、备份列表/恢复、可移植密码库、关闭到托盘、退出确认。
9. 日志页按 server/proxy/route/forward/browser 来源查看；导出日志确认脱敏。
10. 升级/降级：备份文件存在；旧版本读取迁移后文件不报错（使用旧测试构建，不覆盖真实数据）。

---

## 4. 已知边界

- 旧 `tunnelmanager` / `tunnel` / 旧事件处理器仍作为休眠代码保留，未再被新界面调用；M40 清理，避免一次切换同时删除后端和前端。
- Route 编辑器当前是**有序轨道 + 拖拽排序 + 后端展开预览**；设计中的“漂浮节点拖成一条线”的画布/连线动画仍作为后续打磨，不阻塞当前编排。
- 站点删除使用旧 `site:delete` 事件，无 requestId ack；失败通过 `site:error` Toast 提示。
- 浏览器 loopback 代理默认本机进程可信，未做代理鉴权；WebRTC 仍是站点级 opt-in，非代理 UDP 是已知例外。
- allow-once 仍是 host 级一次令牌，未绑定发起页面。
- 旧 `SavedProxies` 库不再显示；新代理实体从迁移生成，旧库字段保留用于降级。
- 旧 tunnel 的 `AutoConnectOnNextStart=true` 但没有转发时，不会建立空闲 SSH 连接；连接由浏览器/转发按需建立。
- 浏览器不会自动打开；打开动作仍由用户点击。

---

## 5. 下一步

1. 你启动验收，反馈界面/迁移/浏览器身份问题。
2. M40：删除休眠的 `tunnelmanager`/`tunnel`/旧事件与 `tunnel_proxy`，清理旧向导/旧组件残留、更新架构文档。
3. 后续打磨：Route 编辑器画布拖拽/动画、favicon、更多标签菜单、全局焦点陷阱、旧 Profile/旧凭据迁移决策。
