# M2-H：管理 UI 展示 browserhost 健康与阻断统计

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 管理界面显示 browserhost 运行状态、PID、阻断计数、最近阻断原因 |
| 结论 | **通过** |
| 证据 | [ui-check.txt](ui-check.txt) |

---

## 1. 后端

- `browserclient.Stats()`：通过 control `stats` 获取 blocked/lastTarget/lastReason；
- 主应用新增 `browser:status-request` / `browser:status` 事件；
- `BrowserStatus`：
  - running / pid；
  - blocked；
  - lastTarget / lastReason；
  - error；
- 未启动时返回 `running=false`；
- 进程退出/恢复后前端会重新请求状态。

## 2. 前端

设置页“浏览器与隐私”新增“浏览器宿主”行：

```text
浏览器宿主
运行中 · PID 54864 · 已阻断 0 个外部请求
[运行中] [刷新]
```

- `browser:status-request` 请求；
- `browser:status` 更新；
- 运行态 chip 绿色，未启动灰色；
- 显示最近阻断原因和错误（如有）。

## 3. 验证

Wails test mode + CDP：

1. 通过后端事件打开 browserhost；
2. 打开设置页并点击“刷新”；
3. 页面显示：
   - `浏览器宿主`
   - `运行中`
   - `PID 54864`
   - `已阻断 0 个外部请求`

详见 [ui-check.txt](ui-check.txt)。

## 4. 已知限制

- 统计只统计外部资源/窗口/权限等阻断次数，没有分类明细。
- 浏览器宿主未启动时不显示历史阻断数。
- 状态是轮询/事件触发，不是实时推送。
- 多窗口/PID 级状态未展示。
- 站点页状态仍按隧道连接近似，不等于 browserhost 窗口实际状态。

## 5. 下一步

- 多窗口恢复/窗口关闭回收；
- 证书错误/Basic Auth/文件选择；
- 分类型阻断统计；
- M3 加密凭据库。
