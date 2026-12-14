# M0-D：绿色数据根、WebView2 Runtime 检测、资源基线

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 绿色数据根 `<exe>/data`；WebView2 Runtime 检测与友好错误；重复启动/退出资源基线 |
| 结论 | **通过** |
| 证据 | [resource-baseline.json](resource-baseline.json) |

---

## 1. 绿色数据根

新增 `internal/platform/paths.go`：

- 默认数据根：`<exe>/data`；
- 创建并固定使用：
  - `data/webview2`：Wails 主窗口 WebView2；
  - `data/webview2-browser`：browserhost 用户数据；
  - `data/logs`；
- `SHANSHUI_DATA_DIR` 仅作为测试/便携覆盖；生产默认不依赖用户目录；
- `SHANSHUI_WEBVIEW_DIR` 仍作为测试用 WebView2 子目录覆盖。

单元测试：

- `TestResolveDefaultDataUnderExecutable`
- `TestResolveHonorsDataOverride`
- `TestWebView2PathOverride`

Wails test-mode 实际启动验证（隐藏窗口、无托盘）：

```text
2026/11/23 12:13:08 WebView2 Runtime 157.0.4341.60; data root <project>\bin\data
2026/11/23 12:13:08 [WebView2] Environment created successfully
```

启动后 `bin/data` 下生成 `logs`、`webview2`、`webview2-browser`，没有写入用户目录。

## 2. WebView2 Runtime 检测

新增 `internal/platform/webview2.go`：

- 使用 `webviewloader.GetAvailableCoreWebView2BrowserVersionString("")` 检测已安装的 evergreen Runtime；
- 最低支持版本 `109.0.1518.78`；
- 未安装/版本过低时返回友好的中文错误；
- 主应用在创建 Wails 应用前检测；失败时通过 Windows MessageBox 提示并退出，不显示空白窗口。

本机检测结果：`157.0.4341.60`。

## 3. 资源基线

工具：`tools/check-resource-baseline.ps1`  
执行：

```powershell
pwsh -NoProfile -File tools\check-resource-baseline.ps1 -Runs 3
```

每次运行会启动一个 GUI 子系统 browserhost 自测进程（两个离屏 WebView2 窗口、9 项断言），然后退出；脚本记录：

- selftest 退出码/Cookie 隔离断言；
- 立即观测到的 `msedgewebview2.exe` 残留；
- 等待 WebView2 退出的 settle 时间；
- 最终 `browserhost-spike` / `msedgewebview2` 残留数。

本次结果：

| Run | Exit | Selftest | Checks | 立即残留 WebView2 | Settle 后残留 | Settle |
|---|---|---|---|---|---|---|
| 1 | 0 | true | 9 | 0 | 0 | 1 ms |
| 2 | 0 | true | 9 | 2 | 0 | 555 ms |
| 3 | 0 | true | 9 | 5 | 0 | 531 ms |

最终残留：`browserhost-spike=0`，`msedgewebview2=0`。

结论：WebView2 子进程在 browserhost 退出后有短暂收尾（约 0.5 秒），不是泄漏；重复 3 次未发现存活进程累积。

## 4. 已知限制

- 资源基线目前只覆盖 browserhost 自测进程；Wails 主应用反复启动、句柄数、内存增长曲线还未测。
- 只检测系统 evergreen Runtime，不包含固定版本 Runtime 打包/分发。
- 数据目录迁移、备份/恢复、首次运行引导还未实现。
- `SHANSHUI_DATA_DIR` 是测试/便携覆盖，不应作为正式 UI 设置暴露。

## 5. 下一步 M1

把 M0 的 tunnel/browserhost 接入 Wails 正式 UI：

- 隧道列表 → 真实 tunnel 生命周期；
- 打开站点 → browserhost 窗口；
- 断开阻断层/恢复；
- 设置页数据根与 Runtime 状态展示；
- 逐步替换 frontend 的 mock 数据。
