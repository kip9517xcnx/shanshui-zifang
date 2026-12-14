# M0-A：browserhost 独立进程 + 单环境多 Profile 验证

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 验证独立 `browserhost` 进程、单 WebView2 Environment、多 Profile/多窗口、无 Wails 注入、进程隔离 |
| 结论 | **通过** |
| 证据 | [browserhost-selftest-result.json](browserhost-selftest-result.json) |

---

## 1. 实现范围

- 新增 `internal/browserhost`：
  - `win32.go`：离屏、`WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE` 的 Win32 窗口与消息泵；
  - `host.go`：单 WebView2 Environment；`ICoreWebView2Environment10` + `ICoreWebView2ControllerOptions` 创建多 Profile 控制器；
  - `testserver.go`：本机随机端口 HTTP 测试页，页面通过 `fetch /report` 回传 Cookie/UA/运行时标记；
  - `selftest.go`：自动化场景与断言。
- 新增 `cmd/browserhost-spike`：GUI 子系统的测试入口，结果写 JSON，不弹控制台。
- 新增 `internal/webview2/com`：从 Wails v3.1.0 的 MIT 生成绑定复制而来（Wails 的 `internal` 包无法直接 import），只保留 Windows COM 调用层；详见 [NOTICE](../../internal/webview2/NOTICE.md)。
- 主 Wails 应用增加 `SHANSHUI_TEST=1`：隐藏窗口、隐藏任务栏、不创建托盘；用于共存测试。

## 2. 自动化结果

命令（开发机）：

```powershell
go build -ldflags=-H=windowsgui -o bin\browserhost-spike.exe ./cmd/browserhost-spike
.\bin\browserhost-spike.exe -user-data .\.tmp_bh_test -result .\.tmp_bh_test\result.json
```

结果：`ok=true`，9 项断言全部通过，耗时约 10.9 秒。

| 断言 | 结果 |
|---|---|
| Profile A 设置并读回自己的 Cookie | 通过 |
| Profile B 看不到 Profile A 的 Cookie | 通过 |
| 两个 Profile 的 UA 均无 `wails` 标记 | 通过 |
| 两个 Profile 均无 `window.wails` / `window._wails` | 通过 |
| Profile B 设置自己的 Cookie | 通过 |
| Profile A 仍只看到自己的 Cookie | 通过 |
| 两个控制器/窗口创建成功 | 通过 |

实测 UA：

```text
Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/157.0.0.0 Safari/537.36 Edg/157.0.0.0
```

无 `wails.io` 追加，`window.chrome.webview` 存在（WebView2 原生接口，不是 Wails 注入）。

## 3. 进程隔离与共存

另一次运行中：

- Wails 管理应用以 `SHANSHUI_TEST=1` 隐藏启动（无托盘、无任务栏）；
- browserhost spike 独立运行并完成 9 项断言；
- browserhost 退出后，Wails 进程仍存活；
- 测试结束检查：没有残留 `msedgewebview2.exe` 子进程，也没有残留测试窗口。

## 4. 关键实现说明

### 4.1 单环境多 Profile

```text
CreateCoreWebView2EnvironmentWithOptions(userData)
  → ICoreWebView2Environment10.QueryInterface
  → CreateCoreWebView2ControllerOptions()
  → put_ProfileName("shanshui-tunnel-a"/"shanshui-tunnel-b")
  → CreateCoreWebView2ControllerWithOptions(hwnd, options, handler)
```

两个控制器共享同一 Environment/浏览器进程，但 Profile 隔离 Cookie/存储，符合架构决策。

### 4.2 生成绑定的本地补丁

复制 Wails 生成的 COM 绑定后，修正了 `HWND` 参数传递：`CreateCoreWebView2Controller` / `CreateCoreWebView2ControllerWithOptions` 的 `HWND` 是**按值**传递，生成代码中误用了指针；不修正会导致控制器创建回调返回 nil。该补丁只存在于本仓库的 `internal/webview2/com`，后续若 Wails 暴露公开 API 应替换掉这份副本。

### 4.3 不打扰桌面

- 窗口离屏（`x=-32768, y=-32768`）；
- `WS_EX_TOOLWINDOW`：不进入任务栏/Alt+Tab；
- `WS_EX_NOACTIVATE` + `SW_SHOWNOACTIVATE`：不抢焦点；
- 不使用托盘、通知、真实鼠标键盘输入；
- 使用独立 WebView2 用户数据目录；
- 退出后无残留 WebView2 进程。

## 5. 已知限制 / 下一步

- 这是 spike，不是最终 browserhost：还没有 IPC、窗口管理、导航白名单、权限/下载/弹窗策略、崩溃重启。
- 尚未验证 8 窗口内存、长时间稳定性、真实隧道断连恢复。
- 当前测试只覆盖 2 个 Profile；M0 扩展为 4–8 个 Profile/窗口。
- 下一步 M0-B：SSH 转发 + 入口链 + fail-closed/退避；本地临时 OpenSSH/SOCKS5 测试环境。
