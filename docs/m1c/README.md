# M1-C：入口链接入 manager 与链路编辑器

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | SOCKS5 / 已有隧道入口链接入 manager；持久化；链路编辑器；fail-closed/环检测 |
| 结论 | **通过** |
| 证据 | [go-test.txt](go-test.txt) |

---

## 1. 后端

`tunnelmanager.Config` / 加密 profile 新增入口链：

- `ChainHop{ type, tunnelId, host, port, username, password }`；
- SOCKS5 跳：任意数量（受最多 3 跳限制），逐跳组合为嵌套 `chain.SOCKS5`；
- 已有隧道跳：使用已连接 tunnel 的 `Dialer()`，必须放在第一跳；
- 环检测：启动前 DFS 配置图，检测 A→B→A 等循环；
- fail-closed：入口链构建失败直接报错，不存在直连回退；
- 链路和 SOCKS5 凭据写入同一 DPAPI 加密 profile 文件。

`tunnel.Tunnel` 新增 `Dialer()`：仅在连接状态暴露当前 SSH client 作为下一跳入口。

## 2. 前端链路编辑器

- 入口链每跳可编辑：
  - SOCKS5：主机、端口、用户名、密码；
  - 已有隧道：下拉选择已保存隧道；
- 保存时把结构化 chain 发给后端；
- 列表和详情展示真实入口链；
- 显示“已有隧道跳必须放在第一跳”的限制提示；
- 版本更新到 `v0.2.3 · M1 入口链`。

## 3. 验证

```text
TestManagerExistingTunnelEntryChain   PASS
TestManagerSocks5EntryChain           PASS
TestManagerRejectsEntryChainCycle     PASS
TestManagerPersistsProfileAndKnownHost PASS
TestManagerRejectsFirstHostKeyUntilConfirmed PASS
TestManagerRealTunnelLifecycle        PASS
```

已有隧道链路测试：跳板 SSH → 最终 SSH → 内网 HTTP 全链路通。

UI 实测（Wails test mode + CDP）：

1. 新建隧道“M1C 入口链”；
2. 链路编辑器添加 SOCKS5 `127.0.0.1:1080`，填写用户名/密码；
3. 保存后隧道列表显示入口链；
4. 后端日志 `tunnel saved`；profile 文件为 DPAPI 加密二进制，无明文凭据。

## 4. 已知限制

- 已有隧道跳必须第一跳；SOCKS5→已有隧道 的编辑顺序暂被拒绝（避免语义错误）。
- 还没有“已保存 SOCKS5 代理”选择器，链路里新增 SOCKS5 每次填写。
- 逐跳超时/健康检查/链路测试仍使用固定超时；前端“测试连接”按钮仍是演示提示。
- 自动连接复选框未实现。
- 保存后 profile 加密持久化，但删除入口链的确认/清理由后续 UI 完善。

## 5. 下一步

M1 剩余：连接测试/逐跳超时/端口冲突提示、动态 SOCKS5（P0 可选）。
之后 M2：站点 → 可见 browserhost 窗口、导航白名单、权限/下载/弹窗、崩溃恢复。
