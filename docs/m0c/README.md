# M0-C：tunnel + browserhost 最小集成与进程隔离

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 隧道建立后打开本地映射 URL；断开显示阻断层；恢复后重新加载；browserhost 崩溃不影响 tunnel |
| 结论 | **通过**（真实 browserhost 子进程 + 本地 SSH/HTTP 测试环境） |
| 证据 | [go-test.txt](go-test.txt) |

---

## 1. 实现范围

| 模块 | 作用 |
|---|---|
| `internal/session/controller.go` | 把 `tunnel.State` 映射成浏览器动作：Connected → Open/Unblock；Retrying/Failed/Stopped → Block |
| `internal/browserhost/control.go` | 长生命周期 JSON Lines 控制通道（`open`/`block`/`unblock`/`ping`/`shutdown`），运行在 browserhost 的 UI 线程上 |
| `internal/browserhost/host.go` | `Page.NavigateToString`，用于显示阻断页；窗口仍离屏、无任务栏、不抢焦点 |
| `cmd/browserhost-spike` | 新增 `-control` 模式，供测试/后续 Wails 通过 stdin/stdout 控制 |
| `internal/tunnel/m0c_test.go` | 真实 browserhost 子进程 + 本地 SSH 服务器 + 本机 HTTP 页面 + 真实 WebView2 页面加载 |

控制通道目前是开发期协议，不是生产 IPC；生产会替换为命名管道并做版本化。

## 2. 验证流程

自动化用例 `TestTunnelBrowserhostIntegration`：

1. 启动本机 SSH 测试服务器、本机 HTTP 页面服务；
2. 启动 `browserhost-spike -control` 子进程（真实独立进程、真实 WebView2 窗口）；
3. 启动 tunnel，本地转发端口随机分配；
4. `session.Controller` 在 tunnel 进入 `Connected` 时调用 `Open`，页面通过本地端口加载；
5. 停止 tunnel：控制器收到 `Stopped` 并下发 `Block`，浏览器导航到阻断页，HTTP 测试服务器收到 `/blocked` 请求；
6. 在同一本地端口重建 tunnel：控制器收到 `Connected` 并下发 `Unblock`，页面重新加载，`/loaded` 计数再次增加；
7. **直接 kill browserhost 子进程**：tunnel 仍为 `Connected`，通过本地转发端口仍能取到内网页面内容。

结果：

```text
=== RUN   TestTunnelBrowserhostIntegration
--- PASS: TestTunnelBrowserhostIntegration (6.14s)
PASS
ok  	github.com/shanshui/shanshui/internal/tunnel	8.026s
```

## 3. 关键结论

- 隧道状态 → 浏览器阻断/恢复是状态驱动的，不是测试脚本手动点按钮；
- 阻断页和恢复页都通过 HTTP 请求验证，避免只验证控制通道回执；
- 恢复使用**同一个本地端口**，验证 tunnel 重建后转发端口可重新绑定；
- 真正 kill 掉 browserhost 进程后 tunnel 仍连接，证明二者没有共享生命周期；
- 测试窗口离屏、无托盘、无焦点、无控制台；全流程后台完成。

## 4. 已知限制

- 控制通道是 stdio JSON Lines 开发协议，只用于 M0-C 验证；生产需命名管道 + 版本号 + 权限校验。
- 阻断页是测试用 HTML，最终应是 Wails UI 同风格的覆盖层。
- 测试中 tunnel 是手动 `Stop` 触发 `Stopped`；真实 SSH 断线进入 `Retrying` 的状态映射已在控制器中实现，M0-B 已单测退避。
- browserhost 目前只管理单个站点/窗口；多隧道多窗口管理在后续阶段。
- 尚未接入 Wails 主应用 UI；当前通过测试进程验证。

> 2026-11-24 修正：阻断页测试原先重定向到外部 HTTP origin，被 browserhost 同源策略拦截，导致 `/blocked` beacon 永远不到达。现改为隧道停止后在同一本地端口临时启动阻断页服务器，测试仍验证“真实 HTML 执行 + beacon”，并符合同源策略。`go test ./...` 已全绿。

## 5. 下一步 M0-D

- 绿色数据根：`<exe>/data`、可迁移、不写用户目录；
- WebView2 Runtime 检测与失败提示；
- 资源泄漏基线：重复开关 tunnel/browserhost 后进程/句柄/内存；
- 再进入 M1：把 M0 的 tunnel/browserhost 接到正式 Wails UI。
