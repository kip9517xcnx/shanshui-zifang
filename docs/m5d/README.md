# M5-D：SSH 密钥认证与链路页真实化

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 版本 | v0.5.3 |
| 结论 | **通过** |
| 证据 | [ssh-tests.txt](ssh-tests.txt) · [chain-page-check.txt](chain-page-check.txt) |

---

## 1. SSH 私钥认证

新增 `TestManagerKeyAuthTunnelLifecycle`：

- 生成 ed25519 客户端密钥；
- 使用 `ssh.MarshalPrivateKeyWithPassphrase` 写入带 passphrase 的 OpenSSH 私钥文件；
- SSH fixture 使用 `PublicKeyCallback`；
- 走 `AuthKey + KeyPath + Passphrase`；
- host key 确认；
- direct-tcpip 本地转发；
- 校验 HTTP body `m5-key-ok`。

测试通过。

## 2. 链路页真实化

`ChainsPage` 不再使用 mock `initialChains`：

- 从真实 `tunnels` 派生：

```text
chains = tunnels
  .filter(t => t.chain.length > 0)
  .map(t => ({ id, name, hops: t.chain, usedBy: [t.name], healthy: t.status === 'connected' }))
```

- 页面改为只读视图；
- 明确提示入口链在新建/编辑隧道时配置；
- 移除假的“新建链路”和“逐跳测试”按钮；
- 无链路时显示空状态。

入口链本身仍由 `NewTunnelWizard` 编辑，后端 `tunnelmanager` 已有真实链路测试。

## 3. 验证

完整 `tunnelmanager` 测试：

```text
TestManagerKeyAuthTunnelLifecycle
TestManagerPersistsProfileAndKnownHost
TestManagerRejectsFirstHostKeyUntilConfirmed
TestManagerExistingTunnelEntryChain
TestManagerRejectsEntryChainCycle
TestManagerSocks5EntryChain
TestManagerPortConflictIsReported
TestManagerRealTunnelLifecycle
PASS
```

详见 [ssh-tests.txt](ssh-tests.txt)。

## 4. 已知限制

- 密钥测试使用本地 fixture，不是外部生产 SSH。
- 加密私钥 passphrase 已覆盖；但未覆盖证书认证、FIDO/硬件密钥、键盘交互认证。
- ChainsPage 只读，不能在独立页面排序/编辑；必须进隧道编辑器。
- 链路页健康状态用隧道连接状态近似，不是逐跳探测。
- 没有跨版本升级测试。

## 5. 下一步

- 跨版本升级/迁移测试；
- 主密码真正加密方案评估；
- 逐跳链路测试。
