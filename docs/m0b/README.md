# M0-B：SSH 转发、入口链、fail-closed 与退避验证

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 验证 SSH 密码/私钥认证、本地端口转发、SOCKS5/已有隧道入口链、失败不直连、无限退避、不可恢复错误停止 |
| 结论 | **通过**（8 个集成用例） |
| 证据 | [go-test.txt](go-test.txt) |

---

## 1. 实现模块

| 包 | 职责 |
|---|---|
| `internal/domain` | 错误分类（auth/host_key/network/port_in_use/config/forward）、目标/认证/转发配置 |
| `internal/chain` | `Dialer` 抽象、Direct、SOCKS5（RFC 1928/1929，含用户名密码） |
| `internal/sshclient` | SSH 密码/私钥认证、主机密钥校验包装、错误分类、已有 SSH 客户端作为 `Dialer` |
| `internal/forward` | 本地 `127.0.0.1:port` 监听，所有连接只经传入的 dialer（不直连） |
| `internal/tunnel` | 连接状态机、转发生命周期、指数退避、fatal 停止、Stop 清理 |

依赖方向保持：`domain` 不依赖 SSH/网络；`sshclient`/`forward` 依赖 `chain`；`tunnel` 只编排这些能力。

## 2. 测试环境

全部在本地 Go 进程中启动，不访问外网、不需要真实凭据：

- 本机随机端口 SSH 测试服务器（支持密码/公钥认证、`direct-tcpip`）；
- 本机 SOCKS5 测试代理（支持无认证/用户名密码，可将 `ssh.internal:22` 映射到真实测试服务器）；
- 本机 HTTP 测试服务作为“内网 Web”；
- 随机本地转发端口。

## 3. 用例与结果

| 用例 | 验证点 | 结果 |
|---|---|---|
| `TestPasswordAuthAndLocalForward` | 密码认证 + 本地转发 HTTP | PASS |
| `TestPrivateKeyAuthAndLocalForward` | 私钥认证 + 本地转发 HTTP | PASS |
| `TestAuthFailureStopsWithoutRetry` | 错误密码 → 只尝试 1 次、`ErrAuth`、不重试 | PASS |
| `TestSocks5EntryChainAndForward` | SOCKS5（含用户名密码）→ SSH → 本地转发 | PASS |
| `TestSocks5FailureIsFailClosed` | 入口代理失败时 SSH 服务器 TCP 接受数为 0 | PASS |
| `TestExistingTunnelAsEntryHop` | 已建立 SSH 隧道作为下一跳入口，二次 SSH + 转发 | PASS |
| `TestNetworkFailureRetriesWithBackoff` | 网络错误无限退避，至少 2 次尝试；上下文取消后停止 | PASS |
| `TestHostKeyMismatchStopsWithoutRetry` | 主机密钥不匹配 → 只尝试 1 次、`ErrHostKey` | PASS |

`go test ./...` 全仓库通过；完整输出见 [go-test.txt](go-test.txt)。

## 4. 关键行为

### 4.1 Fail-closed

入口链失败时，`chain.SOCKS5` 返回错误，`sshclient.Connect` 直接返回；tunnel 只做退避重试，没有“失败后直连”的分支。`TestSocks5FailureIsFailClosed` 中目标就是真实 SSH 地址，如果发生直连，SSH 测试服务器会收到 TCP 连接；实际接受数为 0。

### 4.2 无限退避

- 网络错误：`Initial=10ms / Max=50ms` 测试参数下持续重试；生产默认从 1s 开始、最大 30s、倍率 2。
- 认证/主机密钥/端口占用/配置错误：归类为 fatal，停止并保留最后错误。
- `Stop()` 取消上下文并关闭转发监听/活动连接，`Wait()` 等待退出。

### 4.3 入口链复用

`sshclient.ClientDialer` 把已建立的 `*ssh.Client` 适配为 `chain.Dialer`，可直接作为下一个隧道的入口（已有隧道跳）。测试中跳板 SSH → 最终 SSH → 内网 HTTP 全链路通过。

### 4.4 本地转发的关闭

本地转发使用独立 listener；`Forwarder.Close()` 关闭 listener 和所有活动连接，避免 `tunnel.Stop()` 被半开连接卡住。测试中 HTTP 请求完成后可快速停止。

## 5. 已知限制（进入 M0-C 前）

- 还未接入 Wails UI/配置持久化；当前通过 Go 集成测试验证。
- 入口链组合目前覆盖：SOCKS5 单跳、已有 SSH 隧道作为入口；尚未实现 SOCKS5 多跳协议链的完整编辑器模型。
- 主机密钥目前由测试传入 `ssh.HostKeyCallback`；生产需要 known_hosts/TOFU 持久化。
- 没有 keepalive、流量统计、动态 SOCKS5 监听（需求中的动态 SOCKS 属后续阶段）。
- 测试 SSH 服务器是 Go 实现，尚未与真实 OpenSSH 版本矩阵做兼容性验证；如需要再用临时测试机补。
- 本地端口冲突归类为 fatal，未做自动重新分配。

## 6. 下一步 M0-C

将 browserhost 与 tunnel 连接：

- tunnel 建立后可通知 browserhost 打开 `http://127.0.0.1:<本地端口>`；
- 隧道断开时浏览器页面显示阻断层，恢复后刷新；
- browserhost 崩溃不影响 tunnel，tunnel 断开不影响 Wails；
- 窗口/站点按隧道 ID 隔离；
- 用测试模式运行，不打扰桌面。
