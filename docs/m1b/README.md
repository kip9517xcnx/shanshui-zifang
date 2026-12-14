# M1-B 第一切片：DPAPI 加密 profile 与 known_hosts

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | profile/凭据加密落盘；known_hosts 持久化；重启后 profile 与主机密钥仍可用 |
| 结论 | **通过** |
| 证据 | [go-test.txt](go-test.txt) |

---

## 1. 加密存储

新增：

- `internal/securestore`：Windows DPAPI `CryptProtectData/CryptUnprotectData` 封装；
- `internal/profile`：加密 profile/known_hosts 文件 `<data>/profiles.dpapi`。

行为：

- 使用当前 Windows 用户 DPAPI 密钥加密整个 JSON；
- 原子写入：临时文件 → Chmod 0600 → Sync → Rename；
- 文件被篡改/损坏时拒绝启动并提示，不会静默覆盖；
- 密码、私钥路径、口令、known_hosts 都只在加密文件内；
- profile 文件中不包含明文名称/密码/主机。

## 2. Manager 集成

- `tunnelmanager.Manager` 增加 `SetStore` / `Restore`；
- 保存隧道时同步写入加密 profile；
- 应用启动时读取 profile 并恢复列表；
- 首次连接记录主机公钥到 known_hosts；
- 重启后连接同一 host:port 时从加密 known_hosts 读取并校验；不匹配则拒绝（主机密钥错误）；
- 编辑 profile 时未填写密码/私钥则沿用已保存凭据。

## 3. 验证

```text
TestProtectUnprotectRoundTrip           PASS
TestStoreRoundTripEncrypted             PASS
TestStoreRejectsCorruptFile             PASS
TestManagerPersistsProfileAndKnownHost  PASS
TestManagerRealTunnelLifecycle          PASS
```

Wails test mode + CDP 实测：

1. 通过向导创建“M1B 持久化隧道”；
2. 生成 `data/profiles.dpapi`（406 字节），文件中不含明文隧道名/私钥路径；
3. 杀掉应用后，用同一数据目录重启；
4. 隧道页恢复“M1B 持久化隧道”，状态“已停止”；启动日志显示 `profiles 1`。

## 4. 已知限制

- DPAPI 绑定当前 Windows 用户；换用户/换机不可解密（符合绿色版本机使用预期，但需要文档说明）。
- known_hosts 首次连接仍是自动 TOFU，没有“请确认指纹”的交互；后续连接校验已生效。
- 入口链仍未接入 manager；当前 direct。
- 浏览器站点仍走旧 Wails demo，尚未接 browserhost 子进程。
- 尚未提供删除 profile / 清空 known_hosts 的 UI。

## 5. 下一步 M1-B2

- 首次连接指纹确认 UI；
- 入口链接入 manager（SOCKS5 / 已有隧道）；
- 站点 → browserhost 子进程（阻断/恢复复用 M0-C）；
- 删除 mock 回退。
