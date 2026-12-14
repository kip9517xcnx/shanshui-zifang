# M10：真实服务器启动自动重连验收

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.6.1 |
| 结论 | **通过** |
| 证据 | [auto-connect-e2e.txt](auto-connect-e2e.txt) |

---

## 1. 场景

使用临时真实 SSH 服务器，密码认证：

1. 应用第一次启动，保存隧道；
2. 本地端口转发到远端 `127.0.0.1:22`；
3. 确认 host key；
4. 本地端口收到真实 SSH banner；
5. 通过 `ui:quit` 正常退出山水；
6. 同一 `data/` 再次启动；
7. 不手动操作，验证隧道自动恢复。

## 2. 结果

```json
{
  "ok": true,
  "beforeQuitConnected": true,
  "restoredBanner": "SSH-2.0-OpenSSH_9.6p",
  "autoConnectLog": true
}
```

- 退出前隧道已连接；
- 退出时保存了自动连接状态；
- 重启后应用自动重连；
- 本地转发再次返回真实 SSH banner；
- 日志包含 `auto-connect started: auto-ssh`。

完整输出：[auto-connect-e2e.txt](auto-connect-e2e.txt)

## 3. 覆盖

- 隧道退出快照；
- DPAPI profile 持久化；
- 应用重启恢复 profile；
- 启动自动连接；
- 真实 SSH 连接与 host key 复用；
- 真实端口转发。

## 4. 限制

- 只验证“退出时已连接”的场景；没有验证“退出时已停止则不应自动连接”。
- 没有验证入口链依赖下的自动连接。
- 没有验证可移植主密码模式（该模式需要先解锁，自动连接必须延后）。
- 测试密码仅通过环境变量传入，不写入仓库。

## 5. 复现

```powershell
$env:SSH_HOST='<host>'
$env:SSH_USER='<user>'
$env:SSH_PASSWORD='<password>'
$env:SSH_FINGERPRINT='SHA256:<negotiated host key>'
$env:LOCAL_FORWARD_PORT='19094'
node tools/check-autoconnect.js
```
