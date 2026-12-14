# M3G-A：可移植加密信封核心

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | 内部切片（应用尚未启用） |
| 结论 | **通过（密码/恢复密钥/篡改测试）** |
| 证据 | [vault-tests.txt](vault-tests.txt) · [format.txt](format.txt) |

---

## 1. 目标

为主密码真正加密做底层，但**先不改现有 DPAPI 存储**，避免影响现有用户数据。

新增独立包：

```text
internal/portablevault
```

## 2. 格式

```text
SSPORT1\n
{
  "version": 1,
  "kdf": "argon2id",
  "time": 3,
  "memoryKiB": 65536,
  "threads": 2,
  "salt": "...",
  "wrapNonce": "...",
  "wrappedDek": "...",
  "payloadNonce": "...",
  "payload": "...",
  "recovery": true,
  "recoveryNonce": "...",
  "recoveryWrappedDek": "..."
}
```

- 随机 32 字节 DEK 加密 payload（AES-256-GCM）；
- 主密码经 Argon2id 派生 KEK，包裹 DEK；
- 独立 32 字节恢复密钥包裹 DEK；
- 恢复密钥以 Base32 分组展示，仅展示一次；
- KDF 参数写入文件，未来可兼容旧文件；
- 解锁前可用 `MetadataOf` 读取版本/KDF/恢复可用性。

## 3. 安全细节

- 密码 KEK 的 AES-GCM AAD 绑定 KDF 参数和 salt，参数篡改会导致解锁失败；
- payload 和 recovery 使用独立 AAD；
- 参数做上下限校验，避免恶意文件触发超大 Argon2 内存；
- 区分错误：`not portable`、`invalid password`、`invalid recovery`、`corrupt`、`unsupported`、`weak params`。

## 4. 测试

```text
TestSealOpenAndRecovery PASS
TestWrongPasswordAndTamper PASS
TestRecoveryKeyFormat PASS
```

覆盖：

- 密码正确解密；
- 恢复密钥解密；
- 错误密码拒绝；
- 错误恢复密钥拒绝；
- payload 篡改拒绝；
- 非 portable 文件识别；
- 弱 KDF 参数拒绝；
- 空密码拒绝；
- 恢复密钥大小写/分隔符解析。

## 5. 当前限制

- **还没有接入 `profile.Store`**；现有数据仍由 DPAPI 加密。
- 还没有启动解锁界面、迁移/回滚和自动连接门禁。
- 还没有用这个信封替换 `profiles.dpapi`。
- 没有做长期密码学审计；Argon2id 参数仍需在目标机器实测解锁耗时。

## 6. 下一步

M3G-B：

- `profile.Store` 支持 portable envelope 读写；
- 启用/关闭可移植模式的原子迁移和备份；
- 启动检测 portable 文件并先解锁；
- 自动连接在解锁前挂起。
