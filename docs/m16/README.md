# M16：三处状态交互修复

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.8.1 |
| 结论 | **通过（UI 实测 + 全量回归）** |
| 证据 | [retry-ui.txt](retry-ui.txt) · [retry-ui-app.log](retry-ui-app.log) · [all-tests-green.txt](all-tests-green.txt) |

> **2026-11-26 注记**：M38 的 Route 模型替换了隧道模型，v0.8.1 的“停止重连/真实倒计时/第 N 次”在迁移中遗失。M45 已在**服务器卡片**恢复（`Status.RetryAt`/`Status.RetryCount`，FR-A8 退避）；浏览器与转发卡片暂未展示次数/倒计时。

---

## 1. 重连中无法手动停止

### 原因

前端 `toggleTunnel` 只把 `connected` 映射为 `tunnel:stop`：

```ts
const action = tunnel?.status === 'connected' ? 'tunnel:stop' : 'tunnel:start'
```

`retrying` 被误判为 start。

### 修复

- `connected` 和 `retrying` 都执行 `tunnel:stop`；
- 按钮文案：
  - connected：断开
  - retrying：停止重连
  - stopped：连接
- 停止后状态回到“未连接”。

## 2. 重试倒计时假 3 秒

### 原因

后端 View 只有 `retryCount`，没有下一次重试时间；前端写死：

```tsx
重试中 · {tunnel.retryIn ?? 3}s
```

### 修复

- `tunnel.Tunnel` 增加真实 `retryAt`；
- 每次进入 retrying 前记录 `time.Now().Add(backoff)`；
- Manager View 增加 `retryAt`（Unix 毫秒）；
- 前端每 250ms 计算真实剩余秒数；
- 进入下一次 connecting 时清除过期倒计时，显示“正在重试”。

### 实测

```text
重连中 · 第 2 次 · 3s 后重试
重连中 · 第 2 次 · 1s 后重试
```

不再是固定 3 秒。

## 3. 状态 tag 样式

- 列表状态从纯文本改为状态 chip：
  - 已连接：绿色
  - 重连中：橙色
  - 未连接：灰色
- 详情 pill 增加边框、字重、统一高度；
- “已停止”文案改为“未连接”；
- 未找到字面 `tga` 文本，按“状态 tag 样式”理解处理。

## 4. 回归

```text
go test ./... 全绿
```

## 5. 证据

- [retry-ui.txt](retry-ui.txt)
- [retry-ui-app.log](retry-ui-app.log)
- [all-tests-green.txt](all-tests-green.txt)

## 6. 说明

本版只处理用户提出的三处问题：

1. 重连中停止；
2. 真实重试倒计时；
3. 状态 tag 样式。

未顺手修改其他交互。
