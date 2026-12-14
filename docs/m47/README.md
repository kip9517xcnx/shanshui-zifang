# M47 · SOCKS5 目标级拒绝不再降级链路

| 项目 | 内容 |
| --- | --- |
| 版本 | v0.15.7 |
| 问题 | 访问 `https://kedaya.ai/login?redirect=/dashboard`、`https://ip138.com/` 时，整条链路频繁 `connected`/`retrying`，浏览器不断提示断开 |
| 根因 | 最后一跳 SOCKS5 代理对部分目标返回 `0x02`（规则拒绝）/`0x03`（网络不可达）；`route.Session.DialContext` 把任何代理拨号错误都当成整条链路降级 |
| 修复 | `chain.SOCKS5ReplyError` 保留回复码；route 只在非目标级错误时降级或失败；有明确 SOCKS5 回复说明代理本身健康 |

## 1. 日志证据

`<DATA_DIR>\logs\app.log`（0.15.4+ 的诊断日志）：

```text
11:30:05 route session brw:tunnel-lswxwse: last proxy degraded: hop 3 proxy 2:
         network: socks5 connect: proxy rejected request: 0x02
13:18:38 route session brw:tunnel-lswxwse: last proxy degraded: hop 3 proxy 2:
         network: socks5 connect: proxy rejected request: 0x02
```

- 服务器会话 `srv-tunnel-lswxwse` 一直 `ready`。
- 浏览器链路 `brw:tunnel-lswxwse` 的最后一跳是代理（hop 3 proxy 2）。
- 每出现一个被代理规则拒绝的目标，整条链路就被标记为 `degraded`，触发重连提示；代理探测之后又回到 `ready`，形成 6 秒左右的抖动。

## 2. 修复

- `internal/chain/socks5.go`
  - 新增 `SOCKS5ReplyError{Code}`；CONNECT 非 0 回复时携带具体码返回。
  - 回复码文本：`0x01` 一般失败、`0x02` 规则拒绝、`0x03` 网络不可达、`0x04` 主机不可达、`0x05` 拒绝连接、`0x06` TTL 过期、`0x07` 命令不支持、`0x08` 地址类型不支持。
- `internal/route/session.go`
  - `DialContext` 遇到 `SOCKS5ReplyError` 时只把错误返回给调用方，不改变链路状态、不启动代理探测。
  - 握手 EOF/认证失败/代理不可达等非目标级错误仍按原逻辑降级或失败。

代理返回了 SOCKS5 回复，说明代理进程可达且完成了协商；失败的是**这一个目标/连接**，不是整条链路。

## 3. 行为

- 被代理规则拒绝的资源：该连接失败（页面可能缺图片/脚本/接口），链路保持连接，不再弹断开提示。
- 如果**主页面本身**被代理规则拒绝，页面仍会加载失败，但链路不会断开；需要在代理端调整规则/允许该域名。
- 真正的代理健康问题（握手失败、认证失败、EOF）仍会降级并触发重连。

## 4. 测试

```text
TestSOCKS5ReplyErrorCarriesCode       通过（0x02/0x03/0x05 均携带回复码）
TestSOCKS5TargetReplyKeepsRouteReady  通过（目标级拒绝后 route 仍为 ready）
TestSOCKS5HandshakeFailureDegrades     通过（握手 EOF 仍降级）
TestIsTargetReply                      通过（普通网络错误不误判）
go test ./internal/chain ./internal/route ./internal/browserruntime ./internal/forwardgroup  通过
20 个非 browserhost 包通过（.cache/m47-nonbh.txt）
```

`bin\shanshui.exe` 0.15.7。
