# M2-A：站点 → 可见 browserhost 窗口

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 主应用以独立子进程启动 browserhost，打开站点窗口；生产可见、测试离屏 |
| 结论 | **通过** |
| 证据 | [go-test.txt](go-test.txt) · [ui-check.txt](ui-check.txt) |

---

## 1. browserhost 可见窗口

- `Host` 增加 `visible` 选项；
- `createWindow` 分两种模式：
  - 生产：普通顶层窗口，显示在桌面/任务栏，可用原生边框缩放；
  - 测试：离屏、无任务栏、无焦点（沿用 M0 行为）；
- `RunControl` 支持 `WithVisible(true/false)`；
- WebView2 Profile 名使用稳定 ASCII 哈希（`site-<8字节哈希>`），窗口标题保留中文站点名；修复 WebView2 对中文 profile 名返回 `The parameter is incorrect` 的问题。

## 2. 主应用接入

- 同一 `shanshui.exe` 增加隐藏子模式 `--browserhost-control`；
- 主应用通过 `browserclient` 启动子进程，stdio JSON Lines 控制；
- 站点页“打开”事件由主应用转发给 browserhost；
- 生产窗口可见；`SHANSHUI_TEST=1` 时窗口离屏；
- 主应用退出/关闭时关闭 browserhost 子进程；
- 浏览器错误通过 `browser:error` 事件 Toast 提示。

## 3. 验证

- `TestSafeProfileName`：中文站点名的 profile key 为确定性 ASCII，且不同站点不冲突。
- Wails test mode + CDP：
  - 点击站点页“打开”；
  - 观测到父进程 `bin/shanshui.exe` 和子进程 `bin/shanshui.exe --browserhost-control`；
  - 无 browser error；子进程保持运行；
  - 测试模式窗口离屏，不干扰桌面。

## 4. 已知限制

- 站点数据仍为前端 mock；尚未和真实 tunnel/端口绑定。
- browserhost 窗口只有原生边框和页面，无地址栏/工具栏/关闭回收 UI。
- 尚未做导航白名单、外部请求拦截、权限/下载/弹窗/证书错误。
- Profile 目前按站点名哈希；后续应按隧道 ID + 站点绑定。
- 子进程控制通道仍是 stdio，不是命名管道；尚未做版本化协议。
- 生产可见窗口路径已实现，但自动测试只覆盖离屏模式。

## 5. 下一步 M2-B

- 站点持久化与 tunnel 绑定；
- 导航白名单 + 外部请求拦截；
- 权限/下载/弹窗/证书错误处理；
- browserhost 崩溃恢复、窗口关闭回收、Profile 生命周期。
