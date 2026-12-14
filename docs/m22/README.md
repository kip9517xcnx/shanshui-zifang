# M22：浏览器会话恢复与宿主信息（v0.9.5）

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.9.5 |
| 结论 | **clean/dirty 会话、启动恢复提示、隐私标签排除、每隧道宿主信息已通过真实应用验证** |
| 证据 | [session-check.txt](session-check.txt) · [all-tests-green.txt](all-tests-green.txt) |

---

## 1. 会话持久化

- 新包 `internal/browsersession`，文件 `data/browser-session.dpapi`，DPAPI 加密；
- 状态：`dirty`、`updatedAt`、可恢复标签列表；
- 应用启动时 `BeginRun()` 标记为 dirty，保留上次未正常关闭的标签；
- 打开/关闭标签时防抖写入（150ms），避免并发写入把刚关闭的标签写回；
- 正常退出时 `MarkClean()`：清空标签、标记 clean，下次启动不提示；
- 崩溃/强杀：dirty 保留，下次启动提示恢复。

## 2. 恢复规则

- 只持久化“保留登录”的标签；`跟随全局` 在写入时按当前全局值判定；
- 隐私模式（关闭即清理）标签不进入会话；
- 恢复时跳过已删除的隧道/站点，以及已改为隐私模式的站点；
- 恢复提示：恢复 / 忽略；
  - 恢复：按保存的站点配置重新打开标签，隧道离线也先打开窗口，外部请求仍 fail-closed；
  - 忽略：清空可恢复标签，但本次运行仍标记 dirty。

## 3. 管理端宿主信息

浏览器页每个隧道显示：

```text
宿主 PID 12960 · 代理 127.0.0.1:52933 · 已阻断 0
```

- 宿主启动/退出时发出 `browser:hosts-changed`，管理端重新拉取；
- 后端 `browser:hosts-request` 异步查询各宿主 `Stats`，不阻塞 UI；
- 未启动时显示“宿主未启动”。

---

## 4. 验证

### 单元/集成

- `TestSessionDirtyAndCleanRoundTrip`：dirty/tabs 加密往返，MarkClean 清空；
- `TestSessionRejectsCorruptFile`；
- `TestPersistBrowserSessionOnlyKeepLogin`：只保存 keep-login/跟随全局为真的标签，全局切换后重新计算；
- `TestSessionDecisionIgnoreClearsTabs`：忽略后 tabs 清空且仍 dirty。

### 应用级（隐藏测试模式 + CDP）

1. 写入 dirty 会话（`tunnel-t8o0zgf` / `M22 标签`），启动应用；
2. 日志：`browser session recovery offered: 1 tabs`，管理端出现恢复模态；
3. 点击“恢复标签”：
   - 日志 `browser session recovery restored 1/1 tabs`；
   - 隧道代理与 browserhost 启动；
   - 浏览器页显示 `宿主 PID ... · 代理 ... · 已阻断 ...`；
4. 点击“忽略”：
   - 管理端提示“已忽略上次的浏览标签”；
   - 会话文件 `{"dirty":true,"tabs":null}`。

---

## 5. 边界

- 不恢复页面滚动位置、表单内容或标签页内历史；
- 恢复只在应用启动时提示一次；运行中 browserhost 崩溃仍由既有自动重启恢复；
- 正常退出不提示恢复，即使当时有标签打开；
- 会话文件 DPAPI 绑定当前 Windows 用户；换用户/换机视为无会话；
- 恢复的标签若绑定隧道未连接，外部页面会显示代理失败，直到隧道连上。
