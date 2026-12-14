# M17：连接时长、连接语义、滚动重置

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.8.2 |
| 结论 | **通过（UI 实测 + 全量回归）** |
| 证据 | [ui-fixes.txt](ui-fixes.txt) · [ui-fixes-app.log](ui-fixes-app.log) · [all-tests-green.txt](all-tests-green.txt) |

---

## 1. 已连接时长做真实

### 原因

后端没有连接时间，前端 `connectedFor` 只有 mock/占位，详情一直显示 `00:00:00`。

### 修复

- Manager View 增加 `connectedAt`（Unix 毫秒）；
- `StateConnected` 时写入当前时间；
- stopped/retrying/failed/connecting 时清零；
- 前端每秒基于 `connectedAt` 计算 `HH:MM:SS`；
- 只使用真实后端时间，不再依赖 `connectedFor`。

### 实测

```text
已连接 · 00:00:00
已连接 · 00:00:02
```

## 2. 连接/重连语义区分

### 原因

后端已有 `connecting` 状态，但前端把它统一映射成 `retrying`：

```ts
view.status === 'connected' ? 'connected' : view.status === 'stopped' ? 'stopped' : 'retrying'
```

所以首次连接也显示“重连中”。

### 修复

- 前端 `TunnelStatus` 增加 `connecting`；
- 保留 `connecting` 状态，不再映射成 `retrying`；
- 新增蓝色“连接中”状态 chip；
- 首次连接按钮显示“停止连接”；
- 重连状态仍显示“重连中”和真实倒计时。

### 实测

首次连接真实显示“连接中”，不是“重连中”。

## 3. 切换隧道重置滚动条

### 原因

右侧详情使用同一个 `.tunnel-detail` DOM，只替换内容，`scrollTop` 会保留上一个隧道的滚动位置。

### 修复

- 给详情容器加 `ref`；
- 监听选中隧道 ID 变化；
- 切换时执行：

```ts
detailRef.current?.scrollTo({ top: 0 })
```

### 实测

```text
滚动测试A scrollTop = 1267.33
点击滚动测试B 后 scrollTop = 0
```

## 4. 回归

```text
go test ./... 全绿
```

## 5. 证据

- [ui-fixes.txt](ui-fixes.txt)
- [ui-fixes-app.log](ui-fixes-app.log)
- [all-tests-green.txt](all-tests-green.txt)

## 6. 范围说明

本版只修改用户提出的三处：

1. 已连接时长；
2. 连接/重连语义；
3. 切换隧道滚动重置。

未修改其他功能。
