# M13：已有隧道入口跳与多本地转发验收

> 公开发行脱敏说明。本文件中的公网地址已一致映射为 RFC 5737 示例地址，保留跳数与来源关系。认证时间、账号、来源端口、进程号和公钥指纹使用明确占位符。

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.7.2 |
| 结论 | **通过（真实 SSH）** |
| 证据 | [tunnel-hop.txt](tunnel-hop.txt) · [tunnel-hop-app.log](tunnel-hop-app.log) |

---

## 1. 场景

真实应用 + 真实 SSH：

1. 隧道 `jump` 直连 `192.0.2.10:22`，本地 `19101` 转发到远端 `127.0.0.1:22`；
2. 隧道 `target` 以 `jump` 作为入口链第一跳（`type=tunnel`），目标为 `127.0.0.1:22`；
3. 验证 `jump` 自身转发；
4. 验证 `target` 两条本地转发：
   - `19102` → 远端 `127.0.0.1:22`
   - `19103` → 远端 `127.0.0.1:22`

## 2. 结果

```json
{
  "ok": true,
  "jumpBanner": "SSH-2.0-OpenSSH_9.6p",
  "targetBanner": "SSH-2.0-OpenSSH_9.6p",
  "extraBanner": "SSH-2.0-OpenSSH_9.6p",
  "targetConnected": true
}
```

- 已有隧道作为入口链第一跳可用；
- 目标隧道两条本地转发同时可用；
- `target` 日志出现 `status=connected`。

## 3. 证据

- [tunnel-hop.txt](tunnel-hop.txt)
- [tunnel-hop-app.log](tunnel-hop-app.log)
- [tools/check-tunnel-hop.js](../tools/check-tunnel-hop.js)

## 4. 限制

- 只测一跳已有隧道，未测“已有隧道 + SOCKS5”组合；
- 目标仍是同一台服务器，不是真正跨内网主机；
- 未测试入口隧道断开时目标隧道状态；
- 未测试多本地转发高并发/大流量。
