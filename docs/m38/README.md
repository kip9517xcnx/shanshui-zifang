# M38 · Route 后端内核（v0.10.0）

| 项 | 内容 |
|---|---|
| 状态 | 后端内核完成；M39 已切换主界面与运行时，见 [M39 报告](../m39/README.md) |
| 日期 | 2026-11-25 |
| 设计稿 | [design.md](design.md) |
| 关联 | [M34 数据兼容](../m34/README.md)、[M37 安全收尾](../m37/README.md) |

> M38 只交付 Route 解耦所需的后端能力和测试，不接入主运行时。这样旧页面在 M38 期间继续以 `profiles/sites/tunnels` 为事实来源，不会因为新实体尚未接管而出现双写或过期数据。

---

## 1. 本批完成

### M38-A 数据层

- profile schema 升到 3，新增 `servers / proxies / routes / forwardRules / browsers`，旧字段全部保留。
- `Site.BrowserID` + `SiteBrowserID`；白名单/窗口兼容旧 `BrowserID || TunnelID`。
- `RouteSchema` 迁移标记：旧版本保存会丢弃它，降级再升级仍能触发迁移；不再依赖 `Version`。
- `MigrateRoutes()` 显式迁移 + `Flush()`；迁移前写 `.pre-route.bak`（仅一次、原子写），已加入备份列表。
- `cloneState` 完整深拷贝：`Profiles[].Forwards/Chain`、`Sites[].AllowHosts/AllowedPermissions`、`Routes[].Hops`、所有 v3 切片与 `RouteSchema`。
- 迁移映射：旧 Tunnel → Server + 入口 Route + 浏览器 Route + Browser + ForwardRule；`Browser.ID = 旧隧道 ID`，保留 Profile/AUMID/窗口/白名单/会话身份；SavedProxy → Proxy；空 TunnelID 站点 → `__local__`；悬空站点 → 占位 Browser。
- 支持 v1→v3、v2→v3、便携 v2→v3、降级回写后再升级、direct-only 入口链、幂等与部分迁移。

### M38-B 链路内核

- `internal/route`：Route 展开（首跳入口链、最后一跳出口、最大 12 展开/8 显式）、警告、全量引用图循环/悬空校验。
- 稳定 `hopRuntime`：每个 Server 跳是稳定 dialer，重连只替换跳内 `*ssh.Client`；`[S1,S2]`、`[S1,P,S2]` 级联断开后可恢复拨号。
- Session 状态机：`idle/connecting/ready/retrying/waiting-hostkey/degraded/failed/stopped`；纯代理 Route 启动时做 SOCKS5 握手探测，出口标记 `exit-unverified`。
- `sshauth`：known_hosts 读写、按地址去重 pending、多 Session 等待、typed host-key 错误（pending/mismatch/rejected）、确认后自动重试、拒绝/超时失败、重置已知指纹。
- `route.Manager`：`Acquire/Release` 引用计数、Server/Proxy/Route 引用检查、`Validate()`、Route/Server/Proxy 测试。
- 取消拨号不再泄漏 SSH channel；SOCKS5 在 SSH channel 上不支持 `SetDeadline` 时改用 ctx/定时器关闭，修复 `[S,P]` 链路。

### M38-C 消费者内核

- `internal/forwardgroup`：同一 Server 的转发共享一个 `fwd:<serverID>` Session；监听跨重连保持；AutoStart；端口冲突；运行中禁止改规则；永久 Accept 错误停止监听并上报，不再忙循环。
- `internal/browserproxy`：每浏览器 loopback HTTP CONNECT 代理；稳定 dialer facade；白名单/allow-once；无 Session 时 fail-closed。
- `internal/browseridentity`：host 目录、WebView2 Profile 名、TaskbarID、AllowExternal 的单一派生；golden 值锁定 M37 行为；`__local__` 保留 `default` 目录、空 identity、无任务栏、禁止外部。
- `internal/browserruntime`：Browser + RouteSession + 代理的生命周期；本地-only 用死代理；A/B 浏览器代理/Session/身份独立；Stop 释放 Session。
- `browser_hosts.go`、`browserpasswords`、`browserhost` 的目录/Profile 公式统一到 `browseridentity`，旧 Profile/Cookie/密码路径不变。

### M38-D 安全修补

- 旧 `tunnel:list` 的 Chain 不再下发 SOCKS5 密码；改为 `ChainHopView` + `hasPassword`；编辑时空密码按连接字段匹配保留旧密码（支持重排）。
- 日志 sink 统一脱敏：URL userinfo/query/fragment、`password/token/secret/authorization`、私钥块；app.log、stderr、UI 日志、导出文件共用同一规则。
- `tunnelmanager.View` 的 Forwards/Chain 与内部配置不再共享切片，避免 UI 修改影响运行配置。

---

## 2. 验证

```text
go test ./internal/... .        通过
npm --prefix frontend run build 通过
生产构建                        bin/shanshui.exe（含 M38 代码与 v0.10.0）
```

新增测试覆盖：

- 迁移 fixture（v1/v2/便携/降级回写）、深拷贝、白名单归属、direct-only、幂等、备份一次性；
- Route 展开/循环/悬空/深度/重复节点/首跳入口链；
- Session `[S]/[P]/[P,S]/[S,P]/[S1,S2]`、级联重连、主机密钥确认/拒绝、认证失败、纯代理 degraded、取消拨号；
- ForwardGroup 共享会话/端口冲突/AutoStart/未就绪 fail-closed/运行中改规则拒绝；
- BrowserProxy allow-once/无 Session fail-closed/SetDialer 恢复；
- BrowserIdentity golden 值、A/B 隔离、本地-only 死代理；
- 日志 sink 脱敏、`tunnel:list` 不含密码、空格密码保留（含重排）。

---

## 3. 已知边界

- 主界面仍是旧 tunnel 页面；新 Server/Proxy/Route/Forward/Browser 页面与运行时切换在 M39。
- M38 不自动迁移真实数据：`MigrateRoutes()` 只在测试和 M39 bootstrap 中调用，避免旧 UI 在 M38 期间继续编辑造成新实体过期。
- 旧字段是迁移时快照，不做新→旧双写；降级后看到旧配置，再次升级按旧字段重新迁移。
- 迁移来源若展开超过 12 跳，标记 `legacy-over-limit`，运行时拒绝并提示修复；不静默截断。
- 浏览器 loopback 代理默认本机进程可信，未做代理鉴权；WebRTC 仍为站点级 opt-in，非代理 UDP 是 I2 的已知例外。
- allow-once 仍是 host 级一次连接，未绑定发起页面；后续可单独立项。
- 浏览器 Session 与转发 Session 不共享 SSH 连接（v1 语义）；同一 ForwardGroup 内共享。

---

## 4. M39 下一步

1. `bootstrapStore`：Open/OpenPortable 后统一 `MigrateRoutes` + `Flush`，再初始化 route/forward/browser 运行时。
2. 主窗口切换到 `route.Manager` / `forwardgroup.Manager` / `browserruntime`，移除旧 tunnelmanager/tunnel 运行路径。
3. 新页面：服务器 / 代理 / 链路 / 转发 / 浏览器；Route 编辑器先列表后画布；`route:preview` 后端契约。
4. 桌面壳：状态栏、托盘、日志来源、标题/文案中的“隧道”替换；保留可移植密码库、开机自启、关闭到托盘、Keepalive、备份恢复、站点权限/WebRTC/密码查看。
5. 真机验收：A/B 任务栏、DPI、多显示器、迁移副本、降级读取。
