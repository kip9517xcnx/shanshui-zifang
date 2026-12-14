# M24：流量、keepalive、日志导出与逐跳诊断（v0.9.6）

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.9.6 |
| 结论 | **P0 运维能力已接入真实后端并通过单元/集成验证** |
| 证据 | [traffic-check.txt](traffic-check.txt) · [keepalive-check.txt](keepalive-check.txt) · [all-tests-green.txt](all-tests-green.txt) |

---

## 1. 每隧道流量

- `forward.Traffic` 使用原子计数器累计双向字节：
  - `In`：服务器→本机（下载）；
  - `Out`：本机→服务器（上传）；
- 同一 Tunnel 对象跨 SSH 重连累计；停止后重新连接会从 0 开始；
- `Manager.List()` 返回实时字节数；主进程每 2 秒发 `tunnel:traffic`；
- 隧道详情“连接信息”显示 `↓ x · ↑ y`。

验证：

- `TestForwarderTrafficCounters`：真实 TCP 回显，双向计数 ≥ payload；
- `TestManagerRealTunnelLifecycle`：真实 SSH + HTTP 后 `m.Traffic()` 双向 > 0。

## 2. SSH keepalive

- `sshclient.Config.KeepAlive`：0 = 默认 30s，负数关闭；
- 每个连接启动 goroutine 发送 `keepalive@openssh.com`（want-reply）；
- 请求错误或 10 秒无响应时关闭 SSH client，触发既有网络退避重连；
- `TestKeepAliveRequests`：本地 SSH fixture 统计请求，20ms 间隔下收到 ≥2 次。

## 3. 日志导出与脱敏

- 日志页“导出”改为真实操作：
  - 读取 `data/logs/app.log`；
  - 导出到 `data/logs/export-YYYYMMDD-HHMMSS.log`；
  - 返回路径并 Toast 显示。
- 脱敏规则：
  - `password/passwd/pwd/token/secret/authorization` 赋值；
  - URL 内 `user:pass@`；
  - PEM 私钥块。
- `TestLogsExportWritesRedactedFile`：实际写文件并确认秘密不出现、正常行保留。

## 4. 入口链逐跳诊断

- `Manager.TestChain(id)`：
  - 按入口链顺序逐跳建立 dialer，并探测到下一跳/最终 SSH 的 TCP 连接；
  - 每步返回 `step/type/address/ok/error/durationMs`；
  - 任意一跳失败立即返回“第 N 步失败”；
  - 最后执行完整 SSH 握手/认证作为最后一步。
- “测试连接”按钮改为逐跳结果：
  - 成功 Toast 显示步数与最后一步耗时；
  - 失败 Toast 显示第一个失败步。
- `TestManagerChainDiagnosticsIdentifiesFailedHop`：不可达 SOCKS5 第 1 步失败。

---

## 5. 边界

- 流量按代理转发复制的字节计数，不含 SSH/TLS 协议开销；
- keepalive 间隔当前固定默认 30s，未暴露 UI；
- 日志脱敏是模式匹配，不能保证覆盖所有自定义秘密格式；导出前仍应确认内容；
- 逐跳诊断会对每跳建立 TCP 连接，最后再做一次完整 SSH 握手，测试按钮不应高频点击；
- 链路的“健康检查/自动切换”仍不在本版范围。
