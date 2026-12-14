# M40 · 旧模型退场（v0.10.2）

| 项 | 内容 |
|---|---|
| 状态 | 完成；构建/单测通过 |
| 日期 | 2026-11-25 |
| 关联 | [M38 后端](../m38/README.md)、[M39 界面切换](../m39/README.md) |

---

## 1. 本批完成

### 后端清理

删除：

- `internal/tunnelmanager/`（旧隧道管理器、入口链、转发、诊断）。
- `internal/tunnel/`（旧 SSH 隧道状态机/重试/forwarder 编排）。
- `internal/session/`（旧 tunnel→browser 控制器，已无调用）。
- `tunnel_proxy.go` / `tunnel_proxy_test.go`（旧每隧道代理与 allow-once；已由 `browserproxy` 取代）。
- `proxy_admin.go` / `saved_proxy_test.go`（旧 SavedProxies 管理；已由 `routeproxy` 事件取代）。
- 旧 `tunnel:*`、`hostkey:*`、`proxy:*`、`ui:open-browser`、`ui:open-tunnel-browser` 事件注册与 handler。
- 旧 `Tunnel*` 请求类型、`HostKeyPrompt/Action`、`BrowserHostInfo/BrowserStatus`、旧 `ProxyView`、`browserStatus/browserHostInfos` 等无调用代码。

保留：

- `profile.Profile / ChainHop / Forward / SavedProxy / Credential` 旧字段，用于 v2/v3 迁移、降级读取和备份恢复；不在新 UI 展示。
- `internal/profile` schema v3、`MigrateRoutes`、`.pre-route.bak`。
- `internal/browserhost` / `browserclient` / `browserprotocol` 子进程协议；内部 `tunnelId` 字段继续作为不透明 Browser.ID 传输。

### 迁移摘要

- `initRouteRuntime` 记录迁移报告；首次迁移后通过 `migration:report` 事件显示一次性摘要：
  - 旧隧道/服务器/代理/链路/转发/浏览器数量；
  - 警告列表（前 8 条，完整见日志）；
  - 提示旧字段保留、`.pre-route.bak` 位置。
- 摘要仅在本次迁移发生时显示；已迁移数据不再弹出。

### 站点删除 ack

- `SiteDeleteRequest` 增加 `requestId`；后端成功 `site:deleted`、失败 `site:delete-error`。
- 前端删除站点等待后端确认，不再只发事件后假定成功。

### 命名收尾

- `tunnel_events.go` → `browser_events.go`，发出 `browser:event`。
- `tunnelTabOptions` → `sessionTabOptions`；`tunnelExists` 移除，直接使用 `browserExists`。
- 删除 `sharedLocalHostKey` 等旧常量与无用字段。

---

## 2. 验证

```text
go test ./internal/... .        通过
npm --prefix frontend run build 通过
生产构建                        bin/shanshui.exe（v0.10.2）
```

真实数据迁移/视图演练（只读副本）：

```text
profiles=1 servers=1 proxies=0 routes=1 forwards=0 browsers=1 warnings=0
```

---

## 3. 已知边界

- 旧 `SavedProxies` 库与旧 `credentials` 仍保留在加密 profile 中，但新 UI 不展示、不导入；SavedProxies 会迁移为 Proxy 实体，credentials 没有自动迁移。
- 旧 M30.2 之前按站点创建的 WebView2 Profile 不会自动合并到按 Browser 的 Profile；旧 Cookie/会话可能不可见，但文件不删除。
- WebRTC 仍为站点级 opt-in，非代理 UDP 是已知例外。
- 浏览器 loopback 代理默认本机进程可信，未做鉴权。
- allow-once 仍是 host 级一次令牌。

---

## 4. 下一步

M41：Route 编辑器画布（节点池、拖入轨道、连线/动画、列表回退）+ 编辑器内联新建服务器/代理。
