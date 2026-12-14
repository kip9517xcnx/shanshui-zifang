# M1-D：连接测试与端口冲突反馈

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 不建立本地监听的 SSH 认证/主机密钥测试；端口冲突可见反馈 |
| 结论 | **通过** |
| 证据 | [go-test.txt](go-test.txt) |

---

## 1. 连接测试

新增 `tunnelmanager.TestConnection(id)`：

- 走完整入口链、SSH 握手、认证、主机密钥校验；
- 不创建本地 listener，不改变隧道状态；
- 首次未知主机密钥仍触发确认弹窗；
- Wails 事件：
  - `tunnel:test`
  - `tunnel:test-result { id, ok, error }`；
- 隧道详情页新增“测试连接”按钮，结果通过 Toast 显示。

## 2. 端口冲突

本地转发端口被占用时：

- `forward.Start` 返回 `ErrPortInUse`；
- tunnel 进入 `StateFailed`；
- manager 视图保留错误文本；
- 前端通过 `tunnel:status` 错误事件展示最近事件/Toast。

`TestManagerPortConflictIsReported` 使用一个已占用端口验证：

- 启动失败但不崩溃；
- 视图记录非空错误；
- 不会无限重试端口冲突（fatal）。

## 3. 验证

```text
TestManagerRealTunnelLifecycle    PASS
TestManagerPortConflictIsReported PASS
TestManagerExistingTunnelEntryChain PASS
TestManagerSocks5EntryChain       PASS
TestManagerRejectsEntryChainCycle PASS
```

`TestConnection` 在已确认主机密钥的本地 SSH 测试服务器上成功；首次未知主机仍走确认流程。

## 4. 已知限制

- 逐跳超时目前仍是 chain.SOCKS5 的 10 秒固定值，未暴露到 UI。
- 动态 SOCKS5 监听（P0 可选）尚未实现。
- 连接测试按钮对 mock 数据只给演示提示。
- 端口冲突提示通过错误文本/Toast，还没有“自动换端口”操作。

## 5. 下一步

M1 功能收尾完成，进入 M2：

- 站点 → 可见 browserhost 窗口；
- 导航白名单/外部请求拦截；
- 权限、下载、弹窗、证书错误；
- browserhost 崩溃恢复。
