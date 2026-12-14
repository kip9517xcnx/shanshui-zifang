# M6-fix4：关闭主窗口改为最小化到任务栏

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 版本 | v0.5.8 |
| 结论 | **通过** |
| 证据 | [minimize-check.txt](minimize-check.txt) |

---

## 1. 背景

v0.5.7 恢复了“X 隐藏到托盘 + 二次启动 IPC 显示窗口”，但 Windows 11 仍可能把新托盘图标放进隐藏的 `^` 溢出区，用户不容易找到入口。

用户要求不要用“关闭即退出”来绕过问题，因此改为：

> **点 X = 最小化到任务栏，进程和隧道继续运行。**

这样任务栏一定保留一个可见入口，不再依赖托盘图标是否被系统折叠。

## 2. 实现

- `WindowClosing` 钩子：
  - 取消关闭；
  - `mainWindow.Minimise()`；
  - 日志 `main window minimized to taskbar`；
- 再次启动 exe：
  - 单实例锁检测到已有实例；
  - 通过命名事件 IPC 唤醒第一实例；
  - 第一实例执行：
    ```go
    d.mainWindow.Restore()
    d.mainWindow.Show()
    d.mainWindow.Focus()
    ```
- 托盘图标继续保留并显式 `Show()`，作为额外入口；
- 不再从第二个进程用 Win32 `ShowWindow` 强拉窗口，避免白屏。

## 3. 验证

```text
before close: visible=True iconic=False
WM_CLOSE -> process alive, iconic=True, visible=True
second exe -> second_exited=True
after second: iconic=False, visible=True
CDP UI_LEN=705, contains SSH 隧道
```

- X 后进程仍在，任务栏有最小化窗口；
- 任务栏点击或再次启动 exe 都能恢复；
- 恢复后是正常 UI，不是白屏。

## 4. 行为说明

- 点击 X 不再退出应用，隧道继续运行；
- 任务栏入口始终存在，不依赖托盘图标；
- 托盘图标仍可能出现，也可能被 Windows 收进 `^` 溢出区；
- 真正退出请使用托盘菜单“退出山水”或任务栏右键关闭。

## 5. 限制

- 这是“最小化到任务栏”，不是完全隐藏到托盘；如果后续确认托盘图标在所有目标 Windows 上都可见，可再增加“仅托盘”模式。
- 未验证 Windows 任务栏自动隐藏场景下的入口显示。
