# M2-J：多站点崩溃恢复

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | browserhost 崩溃后自动恢复该进程上打开的全部站点，而不只最近一个 |
| 结论 | **通过** |
| 证据 | [multisite-check.txt](multisite-check.txt) |

---

## 1. 实现

主应用 browserhost 恢复状态从“最近一个请求”升级为：

- `browserSites map[string]OpenBrowserRequest`；
- `browserOrder []string` 保持打开顺序；
- 每次打开站点按 `siteId`（或站点名）登记/更新；
- 崩溃后自动重启并依次重新打开全部登记站点；
- `browser:reopened` 消息包含恢复站点数量；
- 退避/3 次上限/30 秒稳定期规则沿用 M2-G。

## 2. 验证

真实 Wails test mode + CDP 后端事件：

1. 打开 `site-a` 与 `site-b`；
2. 杀掉 browserhost pid=21624；
3. 无需用户操作，1 秒后自动启动 pid=45360；
4. 日志：

```text
browserhost auto-restarting (attempt 1/3, 2 sites)
browserhost started pid=45360
browserhost recovered and reopened 2 sites
```

详见 [multisite-check.txt](multisite-check.txt)。

## 3. 已知限制

- 只恢复“当前打开请求”登记的站点；窗口手动关闭不会从登记表移除（下一阶段处理窗口关闭事件）。
- 恢复时页面状态/表单丢失。
- 多页面恢复时任何一个 Open 失败会关闭整个 browserhost 并重新退避。
- 恢复顺序固定为登记顺序。
- 未限制站点数量/窗口数量。

## 4. 下一步

- browserhost 窗口关闭事件 → 从登记表移除并更新站点状态；
- 分类型阻断统计；
- 证书/文件选择真实集成测试；
- M3 加密凭据库。
