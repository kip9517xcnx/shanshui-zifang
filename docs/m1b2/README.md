# M1-B2 第一小步：首次主机指纹确认

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 首次连接主机密钥必须由用户确认后写入 known_hosts；拒绝不落盘；确认后自动重连 |
| 结论 | **通过** |
| 证据 | [go-test.txt](go-test.txt) |

---

## 1. 后端

`tunnelmanager` 新增 pending host key 流程：

- 首次遇到未知主机密钥：
  - 只保存在内存 `pendingKeys`；
  - 视图记录指纹和“需要确认”错误；
  - 通过 `SetHostKeyPrompt` 通知 Wails；
  - **不写入 known_hosts**；
- `ConfirmHostKey(id, fingerprint)`：
  - 校验指纹与 pending key 一致；
  - 写入 DPAPI 加密 known_hosts；
  - 更新视图指纹；
- `RejectHostKey(id)`：
  - 清除 pending；
  - 不写 known_hosts；
- 已知主机：比较公钥，不一致直接拒绝（中间人防护）。

Wails 事件：

| 事件 | 方向 |
|---|---|
| `tunnel:hostkey` | 后端 → 前端（含 host/port/fingerprint） |
| `hostkey:confirm` | 前端 → 后端（确认并自动重连） |
| `hostkey:reject` | 前端 → 后端（取消） |

## 2. 前端

新增“首次连接主机”确认弹窗：

- 显示 `host:port`、SHA256 指纹；
- “信任并保存” → `hostkey:confirm`，后端保存 known_hosts 并自动重连；
- “取消连接” → `hostkey:reject`，不保存；
- 弹窗样式与现有 UI 一致，无浏览器原生 confirm。

## 3. 验证

```text
TestManagerPersistsProfileAndKnownHost      PASS
TestManagerRejectsFirstHostKeyUntilConfirmed PASS
TestManagerRealTunnelLifecycle              PASS
TestStoreRoundTripEncrypted                 PASS
TestStoreRejectsCorruptFile                 PASS
TestProtectUnprotectRoundTrip               PASS
```

关键断言：

- 首次连接后、用户确认前，`known_hosts` 中不存在该主机；
- 指纹不一致时拒绝保存；
- 拒绝后 pending 清除，再次确认报错；
- 确认后 known_hosts 写入；重启 manager 后不再提示，直接连接成功。

UI 验证（Wails test mode + CDP）：

- 注入 `tunnel:hostkey` 事件后，页面出现“首次连接主机”弹窗，包含 `ssh.internal:22` 和 `SHA256:test-fingerprint`；
- 侧栏版本 `v0.2.2`，状态栏“M1 指纹确认”。

## 4. 已知限制

- 首次确认弹窗目前只能显示指纹，还没有“复制指纹”“查看服务器公钥详情”等辅助操作。
- confirmed host key 仍按 host:port 存储；多端口/多跳场景需要后续细化。
- 入口链和 browserhost 站点接入仍未完成，留到下一步。
- 确认后自动重连依赖旧连接已完成失败清理；极快点击时可能需要再点一次连接，后续可加 manager 重试屏障。

## 5. 下一步

- 入口链接入 manager（SOCKS5 / 已有隧道）；
- 站点 → browserhost 子进程（复用 M0-C 阻断/恢复）；
- 删除 mock 回退。
