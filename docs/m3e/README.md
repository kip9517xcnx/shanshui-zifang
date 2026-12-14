# M3-E：密码库可选主密码校验

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 可选主密码解锁校验；错误密码拒绝；不改变 DPAPI 静态加密 |
| 结论 | **通过（校验器基础；非独立加密密钥）** |
| 证据 | [master-password-check.txt](master-password-check.txt) |

---

## 1. 实现

DPAPI store 新增 `VaultSecurity`：

- `MasterPassword`；
- `Salt`（16 字节随机）；
- `Verifier`（PBKDF2-SHA256，210000 次，32 字节）。

关键事实：

- 验证器保存在 DPAPI 加密文件内；
- 验证器只用于解锁门禁，**不是静态加密密钥**；
- 关闭主密码会清空 salt/verifier。

后端：

- `vault:set-master-password`：解锁状态下设置/修改/关闭；
- 新密码最少 8 个字符；
- `vault:unlock` 带 password，校验失败发 `vault:auth-failed`；
- `vault:status` 返回 `masterPasswordEnabled`。

前端：

- 锁定页在主密码开启时显示密码输入；
- 解锁页显示“设置主密码/修改主密码/关闭主密码”；
- 新密码两次确认；
- 错误主密码 Toast。

## 2. 验证

Wails test mode：

```text
会话解锁 -> 设置主密码 master-pass-123
锁定 -> 输入 wrong-pass -> 主密码错误，仍锁定
输入 master-pass-123 -> 进入站点凭据
profiles.dpapi 无明文主密码
```

详见 [master-password-check.txt](master-password-check.txt)。

## 3. 已知限制

- **不是独立加密密钥**：DPAPI 仍保护静态文件；拥有当前 Windows 用户权限的攻击者可重置验证器。
- 没有限速/锁定失败次数。
- 没有主密码恢复流程（忘记后只能重置验证器，凭据仍由 DPAPI 保护）。
- 空闲锁定 10 分钟仍未做实际等待测试。

## 4. 下一步

M4-B：追踪器/第三方请求策略与隐私设置 UI。
