# M3-D：密码库后端会话锁/空闲锁定

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 锁定状态由后端强制；列表/保存/删除/自动填充受门禁；10 分钟空闲自动锁定 |
| 结论 | **通过（会话锁；主密码未实现）** |
| 证据 | [session-lock-check.txt](session-lock-check.txt) |

---

## 1. 实现

后端状态：

- `vaultUnlocked`（默认 false）；
- `vaultIdleTimer`；
- 空闲超时 `10m`；
- `vault:status-request` / `vault:status`；
- `vault:unlock` / `vault:lock`；
- `vault:locked` 原因事件。

门禁：

- `vault:list-request` 锁定时只返回 `vault:locked`，不返回用户名；
- `vault:save` / `vault:delete` 锁定时拒绝；
- `ui:autofill` 锁定时拒绝；
- 解锁后列表/填充/保存成功会刷新空闲计时；
- 锁定时前端清空凭据列表。

前端：

- 删除本地假解锁状态，改用后端 `vault:status`；
- 锁定页只显示“解锁密码库”按钮；
- 明确提示“当前没有设置独立主密码”。

## 2. 验证

Wails test mode + CDP：

```text
初始：密码库已锁定
点击“解锁密码库” -> 显示“站点凭据”
点击“锁定” -> 密码库已锁定
```

详见 [session-lock-check.txt](session-lock-check.txt)。

## 3. 已知限制

- **不是主密码加密**：解锁不验证密码，文件仍由 DPAPI 保护；主密码/密钥派生尚未实现。
- 10 分钟空闲锁定没有在测试中实际等待验证。
- 没有应用失焦/系统锁屏立即锁定。
- 锁定时浏览器页面中已填充的密码仍在页面 DOM 中（无法回收）。
- 无解锁失败次数/审计。

## 4. 下一步

- 主密码方案需要重新设计存储加密（scrypt/Argon2 + AES-GCM + DPAPI 包裹密钥），不能在当前 DPAPI 文件上做“假主密码”。
- 应用失焦/系统锁屏自动锁定。
- M4：WebRTC/QUIC/后台网络隐私边界。
