# M2-F：browserhost 进程崩溃恢复

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 检测 browserhost 子进程退出；下一次打开站点自动重启；生命周期日志 |
| 结论 | **通过** |
| 证据 | [recovery-check.txt](recovery-check.txt) |

---

## 1. 实现

`internal/browserclient`：

- `Host.Alive()`：进程是否存活；
- `Host.WaitExit()`：子进程退出信号；
- `Host.ExitError()`：退出原因；
- `Host.PID()`：生命周期日志；
- 单独退出通道，避免事件读取与进程退出互相干扰。

主应用：

- `browserHost` 生命周期加 `browserMu`；
- 打开站点前检查 `Alive()`，已退出则丢弃旧 host；
- 启动后 `watchBrowserHost` 等待退出：
  - 清空当前 host；
  - 日志记录退出原因；
  - 发送 `browser:exited` 事件；
- 下一次打开站点自动启动新 browserhost；
- 前端监听 `browser:exited` 显示 Toast。

## 2. 验证

真实 Wails test mode + CDP 后端事件：

1. 打开站点，browserhost 子进程 pid=51572；
2. 杀掉子进程；
3. 再次打开站点，新子进程 pid=53272；
4. 日志：
   - `browserhost started pid=51572`
   - `browserhost exited: exit status 0xffffffff`
   - `browserhost started pid=53272`

结果：`restarted=True`。详见 [recovery-check.txt](recovery-check.txt)。

## 3. 已知限制

- 崩溃后不会自动重新打开之前已打开的站点窗口；需要用户再次点击打开。
- 没有重启退避/崩溃循环保护；反复崩溃会反复尝试启动。
- 子进程退出时未打开的页面/会话状态丢失。
- browserhost Profile 数据仍在，但窗口不会恢复。
- 没有把 browserhost 状态展示在管理 UI，仅 Toast/日志。
- 未处理 browserhost 无响应（hung）而不仅是进程退出。

## 4. 下一步

- 自动重开最近站点、崩溃循环退避；
- browserhost 窗口关闭回收与站点状态 UI；
- 证书错误/Basic Auth/文件选择；
- browserhost 健康状态展示。
