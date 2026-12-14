# M2-G：browserhost 自动重启与最近站点恢复

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 子进程崩溃后无需用户再次点击，按退避自动重启并重新打开最近站点 |
| 结论 | **通过** |
| 证据 | [recovery-check.txt](recovery-check.txt) |

---

## 1. 实现

主应用新增 browserhost 自动恢复状态：

- 记录最近一次成功打开请求 `browserLastReq`；
- 子进程退出后：
  - 清空 host；
  - 发送 `browser:exited`；
  - 安排自动重启；
- 退避：1s → 2s → 4s；
- 最多连续 3 次自动尝试；超过后停止并发送 `browser:error`；
- 重启成功后重新执行最近请求，发送 `browser:reopened`；
- 成功后 30 秒稳定期，之后重置连续崩溃计数；
- 用户手动打开会取消待执行的重启定时器并重置计数；
- 应用退出时置空 host，watcher 不会触发自动恢复。

## 2. 验证

真实 Wails test mode + CDP backend event：

- 打开站点 → browserhost pid=52732；
- 杀掉子进程；
- 不发送第二次打开请求；
- 1 秒后自动启动新子进程 pid=18328；
- 日志：

```text
browserhost exited: exit status 0xffffffff
browserhost auto-restart scheduled in 1s (attempt 1/3)
browserhost auto-restarting (attempt 1/3)
browserhost started pid=18328
browserhost recovered and reopened "auto-recovery"
```

结果：`auto_restarted=True`。详见 [recovery-check.txt](recovery-check.txt)。

## 3. 已知限制

- 仅重开最近一个站点；多窗口恢复未实现。
- 崩溃循环上限 3 次，但未做长期熔断/用户重置入口。
- 页面状态、表单、滚动位置会丢失。
- 没有健康检查，只检测进程退出。
- 30 秒稳定期后重置计数；若 30 秒内反复崩溃会继续按当前次数增长。
- 崩溃循环的自动化测试尚未覆盖（只验证了单次自动恢复）。

## 4. 下一步

- 多站点/多窗口恢复；
- 崩溃循环熔断与 UI 状态；
- browserhost 健康检查/心跳；
- 证书错误/Basic Auth/文件选择。
