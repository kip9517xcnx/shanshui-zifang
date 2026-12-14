# M6：启动自动连接与开机自启

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 版本 | v0.5.4 |
| 结论 | **通过（后端状态/设置/UI；应用级自动连接未做真实 SSH 全链路自动化）** |
| 证据 | [tests.txt](tests.txt) · [ui-check.txt](ui-check.txt) |

> **2026-11-26 注记**：M45 起自动连接改为“应用启动时连接所有 `autoConnect` 开启的服务器（未信任主机密钥的跳过），并启动设为自动启动的转发”；手动停止不持久化。M6 的“只恢复上次连接、手动 Stop 写 false”语义属于旧隧道模型，已被 Route 模型取代。

---

## 1. 状态模型

每个隧道持久化：

```text
AutoConnectOnNextStart bool
```

规则：

- 进入 `connected`：写 true；
- 用户手动 Stop：写 false；
- 退出软件：
  - `connected` / `retrying` → 快照 true；
  - `stopped` / 未启动 → false；
  - 先快照，再 `StopAllForShutdown`，不把快照覆盖成 false；
- 崩溃/强杀：依赖最后一次 connected 时写入的 true；
- 下次启动只恢复 true 的隧道；
- 入口链依赖：依赖隧道未 connected 时，下游隧道不启动，等待依赖 connected 后再尝试；
- 自动连接失败只尝试一次，不无限重试；
- 全局“启动后自动连接隧道”可关闭。

## 2. 设置

新增持久化 `Settings`：

```json
{
  "autoConnectOnLaunch": true,
  "launchAtLogin": false,
  "configured": true
}
```

- 未配置过时，`autoConnectOnLaunch` 视为 true；
- 设置页可切换：
  - 启动后自动连接隧道；
  - 开机自启；
- 开机自启仅在用户主动开启时写：

```text
HKCU\Software\Microsoft\Windows\CurrentVersion\Run\ShanShui
```

- 目录移动后，下次启动会刷新自启路径；
- 测试模式不写注册表。

## 3. 验证

`go test`：

```text
TestManagerPersistAutoConnectSnapshot PASS
TestManagerPersistsProfileAndKnownHost PASS
TestStoreRoundTripEncrypted PASS
TestManagerKeyAuthTunnelLifecycle PASS
TestManagerRealTunnelLifecycle PASS
...
```

- connected 写入 true；
- 手动 Stop 清除 false；
- 退出快照 connected/retrying → true，stopped → false；
- settings 持久化。

设置页真实显示：

```text
启动后自动连接隧道
只恢复上次退出时仍处于连接/重连状态的隧道；失败只尝试一次
[开启] [关闭]

开机自启
登录 Windows 后自动启动山水；仅在用户主动开启时写入 HKCU Run 注册表
[开启] [关闭]
```

## 4. 已知限制

- **没有应用级真实 SSH 自动连接自动化测试**：目前验证的是 manager 状态持久化和设置 UI；完整“退出时连接→重启自动连”需要本地 SSH fixture + 应用事件评测。
- 测试模式不写注册表，开机自启未做真实 Windows 登录验证。
- 自动连接只在 `ui:ready` 后触发一次；运行中再打开设置不会重新扫描。
- 自动连接失败只提示一次，不反复重试。
- 入口链依赖如果依赖隧道启动失败，下游保持 pending，不会直连。
- 可移植主密码加密模式尚未实现；未来必须在解锁后才允许自动连接（当前代码尚未加这个门禁）。
- 自启写入 HKCU Run 是绿色版唯一注册表写入，已文档化。

## 5. 后续门禁

可为未来主密码模式加：

```text
if passwordMode && !vaultUnlocked { defer auto-connect }
```

解锁成功后重新调用 `startAutoConnect`；当前 `sync.Once` 需要改成可重置的门控。
