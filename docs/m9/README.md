# M9：真实服务器上的同隧道浏览器身份验收

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.6.1 |
| 结论 | **通过（真实 SSH + 真实 WebView2）** |
| 证据 | [identity-e2e.txt](identity-e2e.txt) · [remote-cookie-log.txt](remote-cookie-log.txt) |

---

## 1. 场景

临时测试服务器使用密码认证。远端启动了一个带 Cookie 的 HTTP 服务：

- `/set?name=A`：设置 `shanshui_identity=A`；
- `/probe`：把收到的 `Cookie` 头写入远端日志。

通过山水应用：

1. 保存隧道（真实 host/user/password，本地端口转发到远端 18080）；
2. 首次 host key 确认；
3. 保存两个绑定同一条隧道的站点：
   - 身份设置页 → `/set?name=A`
   - 身份探测页 → `/probe`
4. 依次打开两个站点；
5. 读取远端日志。

## 2. 结果

应用输出：

```json
{
  "ok": true,
  "forwardedStatus": 200,
  "tunnelConnected": true,
  "browserhostStarted": true,
  "tunnelProfiles": ["WV2Profile_tunnel-e5e43f2f5245a147"]
}
```

远端日志关键两行：

```text
SET A
PROBE shanshui_identity=A
```

说明第二个站点确实复用了第一个站点的 Cookie。这正是“每个隧道一个浏览器身份”的目标行为。

完整证据：

- [identity-e2e.txt](identity-e2e.txt)
- [remote-cookie-log.txt](remote-cookie-log.txt)

## 3. 额外验证

- WebView2 只创建了一个 `WV2Profile_tunnel-*`，说明同隧道两个站点共享同一 Profile；
- 本地转发 HTTP 200；
- 应用日志存在 `tunnel identity-ssh status=connected` 和 `browserhost started pid=`。

## 4. 限制

- 使用临时测试服务器密码认证；未使用长期生产服务器。
- 测试脚本通过环境变量传密码，不写入仓库或文档。
- 没有验证不同隧道下同名站点的真实 Cookie 隔离；该部分由 browserhost 本地自测和 page key 单测覆盖。
- 临时远端 HTTP 服务只用于本次验收，已清理。

## 5. 复现

```powershell
$env:SSH_HOST='<host>'
$env:SSH_USER='<user>'
$env:SSH_PASSWORD='<password>'
$env:SSH_FINGERPRINT='SHA256:<negotiated host key>'
$env:REMOTE_HTTP_PORT='18080'
$env:LOCAL_FORWARD_PORT='19093'
node tools/check-real-ssh-identity.js
```
