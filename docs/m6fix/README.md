# M6-fix：关闭窗口后无法重新打开 / 托盘不可见

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 版本 | v0.5.5 |
| 结论 | **补充修复：第二次启动会恢复已隐藏主窗口** |
| 证据 | [activation-check.txt](activation-check.txt) |

---

## 1. 问题

- 点击主窗口 X 后窗口隐藏；
- 托盘图标可能被 Windows 折叠/未显示；
- 再次启动 exe 时，单实例锁只弹“山水已在运行”，不会把旧窗口显示出来；
- 用户无法恢复界面。

## 2. 修复

- 新增 `platform.ActivateExistingWindow(title)`：
  - `FindWindowW` 查找主窗口；
  - `ShowWindow(SW_RESTORE)`；
  - `SetForegroundWindow`；
  - 返回 `IsWindowVisible` 结果；
- 检测到已存在实例时：
  - 先尝试激活旧窗口；
  - 成功则记录 `existing instance activated` 并退出第二实例；
  - 失败才显示“山水已在运行”；
- 托盘图标改用 `assets/tray-32.png`；
- `setupTray` 末尾显式调用 `tray.Show()`；
- 主窗口隐藏时写日志，便于排查。

## 3. 验证

真实 v0.5.5：

```text
second_exited=True code=0 first_alive=True
app.log: existing instance activated
```

第二次启动不再只是报错，会尝试恢复旧主窗口。

## 4. 仍需注意

- 如果 Windows 托盘图标被折叠，图标可能在“^”溢出区域，不一定是没有创建。
- 该修复提供“重新双击 exe 恢复窗口”的兜底，不保证托盘图标一定可见。
- 没有托盘图标时，推荐直接再次双击 `shanshui.exe`。
- 若窗口仍无法恢复，先结束所有 `shanshui.exe` 进程再启动。
