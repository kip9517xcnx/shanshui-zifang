# M2-E：新窗口、下载、权限与脚本弹窗策略

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | browserhost 默认阻断新窗口/下载/权限请求/脚本弹窗，并记录原因 |
| 结论 | **通过** |
| 证据 | [go-test.txt](go-test.txt) · [security-check.txt](security-check.txt) |

---

## 1. 实现

browserhost 注册：

- `NewWindowRequested`：`PutHandled(true)`，记录“新窗口已阻断”；
- `PermissionRequested`：`PutState(DENY)`，记录“权限请求已拒绝: 定位/摄像头/...”
- `DownloadStarting`（`ICoreWebView2_4`）：`PutCancel(true)` + `PutHandled(true)`，记录“下载已阻断”；
- `ScriptDialogOpening`：注册 handler 且不调用 `Accept`，同时 `PutAreDefaultScriptDialogsEnabled(false)` 关闭 Chromium 默认 JS 弹窗；
- 所有事件通过 `Host.recordBlocked` 累计，`control stats` 返回 `blocked/lastTarget/lastReason`。

同时修复了以下 COM 绑定 out 指针错误：

- `ICoreWebView2NewWindowRequestedEventArgs.GetUri`
- `ICoreWebView2PermissionRequestedEventArgs.GetUri`
- `ICoreWebView2ScriptDialogOpeningEventArgs.GetUri/GetMessage/...`
- `ICoreWebView2DownloadStartingEventArgs.GetResultFilePath`

## 2. 验证

单元测试：

```text
TestSecurityEventNames PASS
TestHostBlockedStats    PASS
```

真实 WebView2 集成（`tools/check-browserhost-security.js`）：

```json
{"newWindow":{"delta":1,"lastReason":"新窗口已阻断"},
 "download":{"delta":1,"lastReason":"下载已阻断"},
 "permission":{"delta":1,"lastReason":"权限请求已拒绝: 定位"},
 "dialog":{"delta":1,"lastReason":"脚本弹窗已阻断: alert"}}
```

结论：

- 新窗口、下载、定位权限、alert 脚本弹窗均被真实阻断；
- 脚本弹窗通过关闭 WebView2 默认 JS 弹窗 + handler 双重兜底，离屏集成已验证 `ScriptDialogOpening` 触发并计数。

## 3. 已知限制

- 脚本弹窗已禁用默认对话框；自定义页面内弹窗仍需后续 CSP/注入策略。
- 权限默认全拒绝，没有按站点白名单/用户确认。
- 下载默认全部取消，没有下载管理 UI。
- 新窗口全部阻断，没有“在受控窗口打开”的选项。
- 证书错误、Basic/Cert 选择、文件选择对话框尚未处理。
- `control stats` 只保留最后一次阻断原因，没有分类型计数。

## 4. 下一步

- 可见窗口手动确认脚本弹窗；
- 证书错误/Basic Auth/文件选择；
- 分类型阻断统计与管理 UI；
- browserhost 崩溃恢复。

