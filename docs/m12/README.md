# M12：入口链失败恢复与经代理自动重连

> 公开发行脱敏说明。本文件中的公网地址已一致映射为 RFC 5737 示例地址，保留跳数与来源关系。认证时间、账号、来源端口、进程号和公钥指纹使用明确占位符。

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.7.0 |
| 结论 | **通过（真实不可达代理 + 真实 SOCKS5 自动重连）** |
| 证据 | [chain-resilience.txt](chain-resilience.txt) · [chain-resilience-app.log](chain-resilience-app.log) · [server-auth-sources.txt](server-auth-sources.txt) |

---

## 1. 场景

真实应用 + 真实 SOCKS5 代理 + 真实 SSH 服务器。

### 失败链

```text
SOCKS5 -> 127.0.0.1:1（不可达）
```

期望：

- 进入 `retrying`；
- 重试后 `stopped`；
- 错误明确落在 `dial socks5 proxy`；
- 不出现本地端口监听/连接；
- 不会静默回退直连。

### 恢复链

```text
SOCKS5 -> 192.0.2.11:6716（真实认证）
```

期望：

- 隧道连接成功；
- host key 确认；
- 本地转发返回 SSH banner；
- 退出后重启自动重连仍走 SOCKS5。

## 2. 结果

```json
{
  "ok": true,
  "badChainRejected": true,
  "badErrorLogged": true,
  "goodChainBanner": "SSH-2.0-OpenSSH_9.6p",
  "autoConnectLog": true,
  "restoredBanner": "SSH-2.0-OpenSSH_9.6p"
}
```

失败日志：

```text
status=retrying retry=1 error="network: dial socks5 proxy: ... 127.0.0.1:1 ..."
status=retrying retry=2 ...
status=stopped retry=2 ...
```

成功日志：

```text
auto-connect started: chain-resilience
tunnel chain-resilience status=connected
```

服务器侧两次自动连接来源：

```text
Accepted publickey for <ssh-user> from 192.0.2.11 ...
Accepted publickey for <ssh-user> from 192.0.2.11 ...
```

证明重启自动重连仍经过 SOCKS5，而不是直连。

## 3. 覆盖

- 入口链连接失败；
- 重试次数与最终 stopped；
- 错误信息可读；
- 不可达代理不静默直连；
- 修正代理后重新保存/启动；
- host key 确认；
- 真实端口转发；
- 退出重启自动重连；
- 自动重连继续走 SOCKS5。

## 4. 证据

- [chain-resilience.txt](chain-resilience.txt)
- [chain-resilience-app.log](chain-resilience-app.log)
- [server-auth-sources.txt](server-auth-sources.txt)
- [all-tests-green.txt](all-tests-green.txt)

## 5. 限制

- 只测“不可达代理”，没测“代理认证失败/代理中途断开”；
- 没有代理自动切换/负载均衡；
- 没有测试多跳链其中第二跳失败；
- 没有测试 UI 上入口链编辑流程；
- 自动重连只验证一次重启，没有连续多次重启。

## 6. 复现

```powershell
$env:SSH_HOST='<target>'
$env:SSH_USER='<user>'
$env:SSH_KEY='<private key>'
$env:SSH_FINGERPRINT='SHA256:<negotiated host key>'
$env:LOCAL_FORWARD_PORT='19100'
$env:SOCKS5_CHAIN='[{"type":"socks5",...}]'
$env:BAD_SOCKS5_CHAIN='[{"type":"socks5","host":"127.0.0.1","port":1}]'
node tools/check-chain-resilience.js
```
