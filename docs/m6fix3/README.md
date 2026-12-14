# M6-fix3：恢复最小化到托盘，并修复二次启动白屏

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 版本 | v0.5.7 |
| 结论 | **通过** |
| 证据 | [ipc-restore-check.txt](ipc-restore-check.txt) · [恢复后截图](../mockups/restored-window.png) |

---

## 1. 问题

- v0.5.6 为了规避白屏，把“关闭主窗口”改成退出，砍掉了最小化到托盘；
- 托盘图标可能被 Windows 折叠，找不到入口；
- 用 Win32 `ShowWindow` 从第二个进程强拉旧窗口，WebView2 不重绘，出现白屏。

## 2. 正确修复

### 2.1 恢复最小化到托盘

- 点 X：取消关闭、隐藏主窗口，进程和隧道继续运行；
- 托盘图标：32px + 启动时和 `ui:ready` 后显式 `Show()`。

### 2.2 单实例激活改为进程内 IPC

- 数据目录派生一个命名事件 `Local\ShanShuiActivate-<hash>`；
- 第一实例创建事件并等待；
- 第二实例检测到单实例锁后，只 `SetEvent` 通知第一实例；
- 第一实例在自己的进程内执行：

```go
application.InvokeAsync(func() {
    mainWindow.Show()
    mainWindow.Focus()
})
```

这样走 Wails 的正常显示流程，WebView2 会重新布局/绘制，不再白屏。

- 第二实例不再直接 `ShowWindow` 旧窗口；
- 第二实例发完信号立即退出。

## 3. 验证

```text
first_hwnd visible=True
WM_CLOSE -> main window hidden to tray; first alive
second launch -> second_exited=True
after_second visible=True; first alive=True
CDP UI_LEN=707, contains SSH 隧道
```

恢复后的窗口截图见 [restored-window.png](../mockups/restored-window.png)，为正常侧栏/隧道 UI，不是白屏。

## 4. 托盘图标说明

- 代码已显式 `Show()`，并使用 32px 图标；
- Windows 11 仍可能把新图标放进任务栏 `^` 溢出区；
- 即使找不到托盘图标，也可以再次双击 `shanshui.exe`：
  - 不会报“已在运行”；
  - 会通过 IPC 把已有窗口显示出来；
  - 实测不会白屏。

## 5. 限制

- 没有自动化验证 Windows 通知区域是否把图标放进溢出区；这是系统 UI 行为。
- 如果托盘图标被用户手动隐藏，需要从 `^` 里找或再次启动 exe。
- 命名事件依赖同一用户会话；跨用户/服务场景不在绿色版范围。
