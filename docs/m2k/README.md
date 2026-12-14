# M2-K：browserhost 窗口关闭回收与站点状态

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 用户关闭 browserhost 窗口时标记 Page 关闭、通知主应用、移出自动恢复列表 |
| 结论 | **通过** |
| 证据 | [window-close-check.txt](window-close-check.txt) |

---

## 1. 实现

### browserhost

- 原生窗口注册表（HWND → nativeWindow）；
- `WM_CLOSE` 调用窗口 `onClose` 回调；
- Page 增加 `closed` 状态：
  - `Page.Closed()`；
  - `Page.Navigate/NavigateToString` 对已关闭页面返回错误；
- Page 关闭通过 `Host.onSiteClosed` 回调；
- control 通道发送异步事件：
  - `{"event":"site-closed","site":"<name>"}`；
- control `open` 遇到已关闭 Page 会删除旧 map 项并新建 Page；
- control 写事件增加互斥，避免异步关闭事件和命令响应交错。

### 主应用

- browserhost 恢复列表以站点名为 key；
- `browserclient` 增加 `ClosedSites()` 通道；
- `watchBrowserSites` 收到关闭事件：
  - 从 `browserSites`/`browserOrder` 删除；
  - 发送 `browser:site-closed`；
- 前端监听并：
  - 将站点状态置为 stopped；
  - Toast 提示窗口关闭。

## 2. 验证

真实 Wails test mode + 后端事件：

1. 打开 `site-a`、`site-b`；
2. 对两个 browserhost 窗口发送 `WM_CLOSE`，`closed=2`；
3. browserhost 子进程保持运行；
4. 日志：
   - `browser site window closed: site-b`
   - `browser site window closed: site-a`
5. 杀掉 browserhost；
6. 两个站点都已从恢复列表移除，因此没有自动重启。

详见 [window-close-check.txt](window-close-check.txt)。

## 3. 已知限制

- 只测试了“关闭全部窗口”场景；单个窗口关闭后再次打开同一站点尚未做独立 UI 验证。
- 关闭窗口不会清理对应 WebView2 Profile。
- 站点状态仍以页面/名称匹配，站点重名会冲突。
- 关闭事件不做持久化。
- 窗口关闭后 browserhost 进程继续存在，符合独立宿主设计。

## 4. 下一步

- 单窗口关闭后重新打开验证；
- 分类型阻断统计；
- M3 加密凭据库/自动填充基础。
