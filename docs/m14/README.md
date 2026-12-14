# M14：本地转发编辑持久化与停止全部修复

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.7.2 |
| 结论 | **通过（UI + 重启持久化）** |
| 证据 | [forward-edit-ui.txt](forward-edit-ui.txt) · [forward-edit-app.log](forward-edit-app.log) · [all-tests-green.txt](all-tests-green.txt) |

---

## 1. 问题

隧道详情页“添加转发/删除转发”原先只改前端状态，并提示“演示”，刷新/重启后丢失。这属于已约定的本地端口转发功能缺口。

## 2. 修复

- 新增 `tunnel:update-forwards` 事件；
- `Manager.UpdateForwards`：
  - 只更新 Forwards；
  - 保留认证信息；
  - 保留入口链及代理密码；
  - 运行中拒绝修改；
  - 写入加密 profile store；
- 前端“添加/删除转发”改为调用该事件，不再本地假更新。

同时修复托盘“停止全部隧道”：

- 原实现只发 `ui:stop-all` 事件，不实际停止；
- 现在调用 `Manager.Stop` 停止所有运行中隧道，再通知前端。

## 3. 验证

UI：

- 保存 18080；
- 点击“添加转发”，出现 18081；
- 删除 18081，18080 保留；
- 重启后 18080 仍在，18081 不存在。

单元测试：

```text
TestUpdateForwardsPreservesAuthAndChain PASS
```

全量：

```text
go test ./... 全绿
```

## 4. 证据

- [forward-edit-ui.txt](forward-edit-ui.txt)
- [forward-edit-app.log](forward-edit-app.log)
- [all-tests-green.txt](all-tests-green.txt)

## 5. 限制

- “添加转发”仍使用默认值（下一个 18080 端口、`10.0.0.5:8080`），没有专门编辑弹窗；
- 运行中修改会提示先断开，这是后端既有约束；
- 托盘“停止全部”只做了代码修复，没有自动化点击托盘菜单验证。
