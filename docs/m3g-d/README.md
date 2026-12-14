# M3G-D：修改可移植主密码

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.7.1 |
| 结论 | **通过（UI / 旧密码拒绝 / 恢复密钥保留）** |
| 证据 | [password-change-ui.txt](password-change-ui.txt) · [password-change-app.log](password-change-app.log) · [all-tests-green.txt](all-tests-green.txt) |

---

## 1. 实现

- `portablevault.Session.Rewrap(newPassword)`：
  - 生成新 salt；
  - 用新密码派生 KEK；
  - 只重新包裹原 DEK；
  - payload 不重新加密；
  - recovery wrap 不变，恢复密钥继续有效；
  - 原 Session 不变，磁盘写入失败时仍可用旧密码。
- `profile.Store.ChangePortablePassword(old, new)`：
  - 先读取文件并用旧密码验证；
  - 备份 `profiles.dpapi.pre-password-change.bak`；
  - 原子写入新 envelope；
  - 成功后替换内存 Session。

## 2. UI

设置 → 加密与凭据 → 修改主密码：

```text
当前主密码
新主密码（至少 12 字符）
确认新主密码
```

成功后提示：

```text
主密码已修改，恢复密钥仍然有效
```

## 3. 验证

- 当前密码错误：拒绝，不写入；
- 旧密码错误：拒绝；
- 新密码正确：成功；
- 重启后旧密码拒绝：

```text
portable unlock failed: portable vault: invalid password
```

- 新密码解锁成功；
- 恢复密钥仍可打开文件（单元测试）；
- 全量 `go test ./...` 通过。

## 4. 证据

- [password-change-ui.txt](password-change-ui.txt)
- [password-change-app.log](password-change-app.log)
- [all-tests-green.txt](all-tests-green.txt)

## 5. 限制

- 没有“重新生成恢复密钥”按钮；
- 修改密码后不会强制重新登录或重新锁定；
- 没有密码强度估计；
- 旧密码验证与改密在 UI 事件线程执行，存在短卡顿；
- 预改密备份不会自动清理。
