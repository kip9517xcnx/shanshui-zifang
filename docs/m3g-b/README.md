# M3G-B：可移植主密码加密模式 + 启动解锁

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.7.0 |
| 结论 | **通过（真实 UI / 恢复密钥 / 自动连接门禁）** |
| 证据 | [portable-ui-e2e.txt](portable-ui-e2e.txt) · [recovery-ui.log](recovery-ui.log) · [auto-connect-gate.log](auto-connect-gate.log) |

---

## 1. 产品行为

默认模式不变：

```text
profiles.dpapi = DPAPI，本机 Windows 用户绑定
```

用户在“设置 → 加密与凭据”主动开启后：

```text
profiles.dpapi = SSPORT1 + Argon2id + AES-256-GCM
```

- 下次启动先显示“解锁可移植密码库”；
- 解锁前不加载隧道/站点，也不启动自动连接；
- 解锁后才 attach profile store 并恢复自动连接；
- 忘记密码可用恢复密钥 + 新主密码恢复；
- 可随时关闭可移植模式，恢复 DPAPI。

## 2. Store 支持

`internal/profile` 新增：

```text
IsPortableFile
OpenPortable
Store.PortableMode
Store.EnablePortable
Store.DisablePortable
RecoverPortable
```

迁移细节：

- 开启前复制：

```text
profiles.dpapi.pre-portable.bak
```

- 关闭前复制：

```text
profiles.dpapi.pre-dpapi.bak
```

- 恢复密钥重置前复制：

```text
profiles.dpapi.pre-recovery.bak
```

- 所有写入都使用同目录临时文件 + fsync + rename；
- 迁移失败不会覆盖原文件；
- DPAPI 备份可以被旧版本直接打开。

## 3. 启动锁

启动顺序：

```text
检测文件 magic
  -> portable：不打开 store，创建应用窗口
  -> ui:ready 发送 app:locked
  -> 前端显示全屏解锁页
  -> vault:unlock / portable:recover
  -> OpenPortable / RecoverPortable
  -> attachStore
  -> app:unlocked
  -> startAutoConnect
```

锁定时：

- `d.store == nil`；
- store 相关 UI 请求有 nil guard；
- 不执行 `startAutoConnect`；
- `startAutoConnect` 自身也会拒绝 portableLocked 状态。

## 4. 恢复密钥流程

- 开启时生成一次恢复密钥并展示；
- 用户必须勾选“已保存”才能关闭；
- 忘记密码：启动页“使用恢复密钥”，输入恢复密钥 + 新主密码；
- 恢复后用新密码重新加密，生成新的恢复密钥，旧恢复密钥失效；
- 恢复前备份旧文件为 `.pre-recovery.bak`。

## 5. 测试结果

### 包测试

```text
portablevault PASS
profile PASS（含 portable 迁移/恢复/备份回滚）
browserprotocol PASS
tunnelmanager PASS
```

### Real UI E2E

```json
{
  "ok": true,
  "recoveryShown": true,
  "startupLocked": true,
  "startupUnlocked": true,
  "disabled": true
}
```

- 设置页开启可移植模式；
- 恢复密钥显示；
- 文件 magic 变为 `SSPORT1`；
- 重启后显示启动锁；
- 密码解锁成功；
- 关闭可移植模式后文件恢复 DPAPI。

### 自动连接门禁

- store 中 `AutoConnectOnNextStart=true`，真实 SSH 隧道可用；
- 锁定状态下等待，本地转发端口无 SSH banner；
- 日志无 `auto-connect started` / `tunnel ... connecting`；
- 解锁后自动连接启动，端口返回真实 SSH banner。

### 恢复密钥

- 错误密码显示错误；
- 恢复密钥 + 新密码成功；
- 新恢复密钥显示；
- 旧密码/旧恢复密钥失效。

## 6. 证据

- [portable-ui-e2e.txt](portable-ui-e2e.txt)
- [portable-ui-app.log](portable-ui-app.log)
- [recovery-ui.txt](recovery-ui.txt)
- [recovery-ui.log](recovery-ui.log)
- [auto-connect-gate.txt](auto-connect-gate.txt)
- [auto-connect-gate.log](auto-connect-gate.log)
- [package-tests.txt](package-tests.txt)
- [backups.txt](backups.txt)

## 7. 限制

- 可移植模式启动时 Argon2id 在 UI 事件线程执行，64 MiB 参数在低配机器可能造成短暂卡顿；后续可移到后台 goroutine。
- 还没有“修改主密码（保留恢复密钥）”功能；目前只有恢复密钥重置。
- 没有自动清理旧备份；备份文件会保留旧密钥材料，需用户自行管理。
- 没有跨版本升级/回滚的应用级测试；下一步 M3G-C。
- 没有对恢复密钥做屏幕截图防护或剪贴板清理。
- 全量 `go test ./...` 中 `TestTunnelBrowserhostIntegration` 的 WebView2 阻断页 beacon 在本机环境超时（单独复现）；M3G 相关包测试、browserhost 自测和真实 UI 测试均通过，该项待单独排查。

## 8. 下一步

M3G-C：

- v0.6.1 DPAPI 数据 → v0.7.0 可移植模式迁移；
- v0.7.0 可移植 → 回滚 v0.6.1；
- 跨版本数据保留；
- 真实应用级迁移/回滚；
- 构建 v0.7.0 release。
