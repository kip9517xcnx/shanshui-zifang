# M3G-C：跨版本迁移与回滚验收

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.7.0 |
| 结论 | **通过（v0.6.1 ↔ v0.7.0 真实应用）** |
| 证据 | [cross-version-e2e.txt](cross-version-e2e.txt) · [cross-version-app.log](cross-version-app.log) |

---

## 1. 场景

用真实 release 二进制：

```text
old = release/shanshui-0.6.1-windows-amd64/shanshui.exe
new = release/shanshui-0.7.0-windows-amd64/shanshui.exe
```

同一个 data 目录，不手工改文件：

1. v0.6.1 启动，保存一个隧道；
2. 退出；
3. v0.7.0 启动，读取旧 DPAPI 数据，开启可移植加密；
4. 退出；
5. v0.7.0 再次启动，必须显示启动锁；
6. 输入主密码解锁，旧隧道仍在；
7. 退出；
8. 把 `profiles.dpapi.pre-portable.bak` 覆盖回 `profiles.dpapi`；
9. v0.6.1 启动，不应出现启动锁，旧隧道仍在。

## 2. 结果

```json
{
  "ok": true,
  "oldToNew": true,
  "newLock": true,
  "newDataPreserved": true,
  "rollbackToOld": true
}
```

证明：

- v0.6.1 DPAPI 数据可被 v0.7.0 读取并迁移；
- 迁移后文件确实是可移植加密格式；
- `.pre-portable.bak` 是可直接回滚的 DPAPI 文件；
- v0.7.0 重启强制解锁；
- 解锁后数据和隧道保留；
- 回滚到 v0.6.1 后应用正常启动，数据保留。

## 3. 证据

- [cross-version-e2e.txt](cross-version-e2e.txt)
- [cross-version-app.log](cross-version-app.log)
- [data-files.txt](data-files.txt)

## 4. 限制

- 回滚测试是手工复制 `.pre-portable.bak`，没有提供应用内“一键回滚”按钮。
- v0.6.1 直接打开 v0.7.0 portable 文件会失败并提示无法读取；正式回滚需要先恢复备份。
- 没有测试 v0.7.0 可移植模式 → v0.7.0 DPAPI 关闭后再升级的重复循环。
- 本次测试隧道没有实际连接；真实 SSH 连接已在 M8/M9/M10 验证。
