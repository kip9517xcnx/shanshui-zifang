# M25.1：共享本地宿主与空闲回收（v0.9.9）

> 已被 M30.2 取代：隧道浏览器现在始终使用各自独立的 browserhost/WebView2 Environment/Profile/SSH 代理，不再共享 `__local__` 宿主。本文保留为历史记录。

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.9.9 |
| 结论 | **本地-only 隧道共享无代理宿主；外部白名单隧道保持独立代理宿主；共享宿主外部导航硬阻断** |
| 证据 | [shared-host-check.txt](shared-host-check.txt) · [all-tests-green.txt](all-tests-green.txt) |

---

## 1. 路由规则

```text
隧道没有任何外部 host/白名单  ->  共享宿主 "__local__"（无代理）
隧道有外部 URL 或 allowHosts  ->  专用宿主 "<tunnelID>"（每隧道代理）
```

- 共享宿主仍按隧道使用不同 WebView2 Profile，Cookie/登录态隔离不变；
- 本地-only 隧道不再各自启动 browserhost/Environment；
- 隧道后来新增外部白名单时，新打开的标签自动走专用代理宿主；已打开标签若在共享宿主，外部导航会被阻断，需重新打开标签。

## 2. 安全边界

共享宿主没有代理，因此对未知外部顶层导航**不弹允许框**，直接阻断：

```text
该隧道未启用外部代理；请在站点设置中添加白名单并重新打开标签
```

- 避免“用户点允许后直连外网”；
- 专用宿主才允许未知域名提示/白名单代理流程；
- `TestSharedHostBlocksExternalNavigation` 真实 WebView2 验证：共享宿主外部导航被阻断且不触发 prompt。

## 3. 空闲回收

- 专用宿主在对应浏览器窗口关闭后启动 60 秒空闲计时；
- 计时期间重新打开浏览器/标签会取消回收；
- 共享宿主不自动回收（可能仍服务其他本地-only 隧道）；
- 回收只关闭 browserhost 进程，Profile/Cookie 保留，下次打开仍保持登录。

## 4. 真实验证

创建两个隧道并恢复两个标签：

```text
本地标签  http://127.0.0.1:18080/
外部标签  https://example.com/
```

启动日志：

```text
browserhost started host="__local__" pid=44816 proxy="" failClosed=false ...
tunnel proxy started: tunnel-rvbamer addr=127.0.0.1:61543
browserhost started host="tunnel-rvbamer" pid=15484 proxy="127.0.0.1:61543" ...
```

结论：

- 本地隧道与外部隧道没有共用代理环境；
- 本地-only 隧道只占用一个共享宿主；
- 外部隧道仍拥有独立代理和独立 Environment。

## 5. 内存影响

M25 压测的单 Environment、8 窗口为 **735.7 MiB**。在本版路由下：

- 8 个本地-only 隧道共用 1 个 Environment，内存接近该基线，不再乘 8；
- 8 个都有外部白名单的隧道仍会启动 8 个 Environment，仍可能超过 1.5 GB。

后续如需覆盖“8 个外部隧道”，需要更激进的宿主共享/代理路由方案，属于产品取舍。

## 6. 测试

- `TestHostKeyForTunnel`：本地-only → `__local__`；外部 URL/allowHosts → tunnel ID；
- `TestSharedHostBlocksExternalNavigation`：真实 WebView2，外部导航阻断且无 prompt；
- `go test ./...` 全绿。
