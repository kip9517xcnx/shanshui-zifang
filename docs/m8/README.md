# M8：真实 SSH 应用级端到端验收

> 公开发行脱敏说明。本文件中的公网地址已一致映射为 RFC 5737 示例地址，保留跳数与来源关系。认证时间、账号、来源端口、进程号和公钥指纹使用明确占位符。

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.6.1 |
| 结论 | **通过（真实服务器 + 真实密钥）** |
| 证据 | [real-ssh-e2e.txt](real-ssh-e2e.txt) |

---

## 1. 环境

```text
SSH: 192.0.2.10:22
User: <ssh-user>
Key:  SSH_KEY 环境变量（本地 OpenSSH ed25519 私钥）
Remote HTTP: 127.0.0.1:8787
Local forward: 127.0.0.1:19092
```

Go SSH 实际协商到服务器 **ECDSA** 主机密钥：

```text
SHA256:<public-key-fingerprint>
```

（服务器同时有 ED25519 `SHA256:<public-key-fingerprint>`，但 Go 客户端协商的是 ECDSA；验收用实际协商值确认 host key。）

## 2. 流程

`tools/check-real-ssh.js`：

1. 启动 v0.6.1 test mode + CDP；
2. 通过真实 Wails 事件保存隧道：
   - host/port/user；
   - `authType=key`；
   - 私钥路径；
   - 本地转发 → 远端 8787；
3. 启动隧道；
4. 首次主机密钥弹窗确认（实际 ECDSA 指纹）；
5. 访问本地转发端口，校验远端 HTTP；
6. 保存绑定该隧道的站点；
7. `ui:open-browser` 打开站点；
8. 检查 app 日志和 WebView2 隧道 Profile 目录。

## 3. 结果

```json
{
  "ok": true,
  "forwardedStatus": 200,
  "tunnelConnectedLogged": true,
  "browserhostStarted": true,
  "tunnelProfiles": ["WV2Profile_tunnel-71f88020cc6ac252"]
}
```

- 真实 SSH 隧道连接成功；
- 本地端口转发真实返回 HTTP 200；
- 应用日志出现 `tunnel real-ssh-e2e status=connected`；
- 浏览器宿主启动；
- WebView2 实际创建了 `WV2Profile_tunnel-...`，确认 M7 每隧道身份生效。

完整输出见 [real-ssh-e2e.txt](real-ssh-e2e.txt)。

## 4. 限制

- 远端 8787 是静态站点，`/` 返回 Next 错误页但 HTTP 200；只验证转发连通，不验证业务页面内容。
- 没有用真实服务验证“同隧道两站点共享 Cookie”；该行为已在 browserhost 本地 WebView2 自测覆盖。
- 脚本不保存私钥；运行时通过 `SSH_KEY` 环境变量传入。
- 没有做真实 Windows 登录/重启自动连接测试。

## 5. 复现

```powershell
$env:SSH_HOST='<host>'
$env:SSH_USER='<user>'
$env:SSH_KEY='<private key path>'
$env:SSH_FINGERPRINT='SHA256:<actual negotiated host key>'
$env:REMOTE_HTTP_PORT='8787'
$env:LOCAL_FORWARD_PORT='19092'
node tools/check-real-ssh.js
```
