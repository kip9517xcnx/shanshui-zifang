# M11：真实 SOCKS5 入口链应用级验收

> 公开发行脱敏说明。本文件中的公网地址已一致映射为 RFC 5737 示例地址，保留跳数与来源关系。认证时间、账号、来源端口、进程号和公钥指纹使用明确占位符。

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.7.0 |
| 结论 | **通过（1/2/3 跳真实 SOCKS5 链）** |
| 证据 | [chain-1hop.txt](chain-1hop.txt) · [chain-2hop.txt](chain-2hop.txt) · [chain-3hop.txt](chain-3hop.txt) · [server-auth-sources.txt](server-auth-sources.txt) |

---

## 1. 测试拓扑

```text
山水应用
  -> SOCKS5 代理 1（真实认证）
  -> [可选 SOCKS5 代理 2]
  -> [可选 SOCKS5 代理 3]
  -> 真实 SSH 服务器 192.0.2.10:22
  -> 远端 127.0.0.1:8787 HTTP
```

三台代理均使用用户名/密码认证；凭据仅通过测试环境变量传入，不写入仓库和文档。

## 2. 结果

| 跳数 | SSH 隧道 | 远端 HTTP | browserhost | SSH 服务器看到的来源 IP |
|---|---|---|---|---|
| 1 跳 | 连接成功 | 200 | 启动 | `192.0.2.11` |
| 2 跳 | 连接成功 | 200 | 启动 | `198.51.100.10` |
| 3 跳 | 连接成功 | 200 | 启动 | `198.51.100.11` |

服务器侧 `auth.log` 显示：

```text
Accepted publickey for <ssh-user> from 192.0.2.11 ...
Accepted publickey for <ssh-user> from 198.51.100.10 ...
Accepted publickey for <ssh-user> from 198.51.100.11 ...
```

这证明 SSH 连接确实经过对应最后一条 SOCKS5 代理，而不是直连。

## 3. 覆盖

- 真实 SOCKS5 用户名/密码认证；
- 多跳 SOCKS5 链（第一跳作为第二跳的 Base Dialer）；
- 应用事件层保存带 `chain` 的隧道；
- host key 确认；
- 真实 SSH 握手；
- 本地端口转发；
- 远端 HTTP 200；
- browserhost 启动；
- WebView2 每隧道 Profile 创建。

## 4. 证据

- [chain-1hop.txt](chain-1hop.txt)
- [chain-2hop.txt](chain-2hop.txt)
- [chain-3hop.txt](chain-3hop.txt)
- [server-auth-sources.txt](server-auth-sources.txt)
- [tools/check-real-ssh.js](../tools/check-real-ssh.js)

## 5. 限制

- 目标 SSH 是公网 VPS，不是最终内网服务；
- 入口链只用 SOCKS5，没有测试“已有隧道跳”作为第一跳；
- 没有测试代理失败重试/切换；
- 没有测代理延迟和吞吐；
- 没有验证 3 跳以上（产品上限 3 跳）；
- 代理是临时测试资源，可能随时失效。

## 6. 复现

```powershell
$env:SSH_HOST='<target>'
$env:SSH_USER='<user>'
$env:SSH_KEY='<private key>'
$env:SSH_FINGERPRINT='SHA256:<negotiated host key>'
$env:REMOTE_HTTP_PORT='8787'
$env:LOCAL_FORWARD_PORT='19098'
$env:SOCKS5_CHAIN='[{"type":"socks5","host":"...","port":...,"username":"...","password":"..."}]'
node tools/check-real-ssh.js
```
