# M15：v0.8.0 收尾与回归

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.8.0 |
| 结论 | **通过（UI 收尾 + 反例测试 + 全量回归）** |
| 证据 | [all-tests-green.txt](all-tests-green.txt) · [forward-dialog-ui.txt](forward-dialog-ui.txt) · [autoconnect-negative.txt](autoconnect-negative.txt) |

---

## 1. 本版收尾内容

### 本地转发弹窗

- 添加/编辑转发改为真实表单；
- 本地端口、远端地址、远端端口校验；
- 本地端口冲突提示；
- 后端 `UpdateForwards` 同时拒绝重复本地端口；
- 保存后保留认证和入口链。

### 入口链编辑入口

- “编辑链路”按钮不再提示占位；
- 直接打开隧道编辑向导的“入口链”步骤；
- 标题、步骤均正确。

### 停止状态不自动连接

新增反例测试：

- 保存隧道但从不启动；
- 退出应用；
- 重启后本地转发端口无 SSH banner；
- 日志无 `auto-connect started`。

### 全量回归

```text
go test ./... 全绿
```

## 2. 证据

- [all-tests-green.txt](all-tests-green.txt)
- [forward-dialog-ui.txt](forward-dialog-ui.txt)
- [forward-dialog-app.log](forward-dialog-app.log)
- [chain-editor-ui.txt](chain-editor-ui.txt)
- [stopped-no-autoconnect.txt](stopped-no-autoconnect.txt)

## 3. 已知限制

- 转发编辑只监听 127.0.0.1；
- 运行中修改需要先断开；
- 托盘菜单仍有硬编码示例条目；停止全部已实际生效，但未自动化点击托盘；
- “更多操作”、日志导出、打开数据目录、隐私模式切换仍是原占位提示，本版未新增业务；
- 动态托盘菜单、代码签名、Windows 10 兼容矩阵未在本版完成。

## 4. 发布

```text
release\shanshui-0.8.0-windows-amd64\
```
