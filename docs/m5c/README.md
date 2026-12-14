# M5-C：真实 SSH 后端验收与真实日志页

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 版本 | v0.5.2 |
| 结论 | **通过（真实 crypto/ssh fixture；非外部生产 SSH）** |
| 证据 | [ssh-tests.txt](ssh-tests.txt) · [logs-page-check.txt](logs-page-check.txt) |

---

## 1. 真实 SSH 后端验收

使用 `tunnelmanager` 内置的本地 SSH fixture（`golang.org/x/crypto/ssh` 真服务器 + 本地 HTTP 服务），运行：

```text
TestManagerPersistsProfileAndKnownHost        PASS
TestManagerRejectsFirstHostKeyUntilConfirmed  PASS
TestManagerExistingTunnelEntryChain           PASS
TestManagerRejectsEntryChainCycle             PASS
TestManagerSocks5EntryChain                   PASS
TestManagerPortConflictIsReported             PASS
TestManagerRealTunnelLifecycle                PASS
```

覆盖：

- 真实 SSH 握手、密码认证；
- 首次 host key 待确认、错误指纹拒绝、确认后持久化；
- direct-tcpip 本地端口转发到 HTTP 服务并校验 body；
- 已有隧道入口链；
- SOCKS5 入口链；
- 入口链循环拒绝；
- 端口冲突；
- 停止/生命周期。

详见 [ssh-tests.txt](ssh-tests.txt)。

## 2. 真实日志页

- 新增 `logs:list-request` / `logs:list`；
- 标准库 `log` 输出同时送到：
  - stderr；
  - `data/logs/app.log`（5MiB 轮转）；
  - 内存 300 条环形日志（供 UI 初始加载）；
- 随后新增日志通过 `app:log` 实时推送；
- 日志页不再使用 mock 数据，改读真实日志；
- 去掉重复的标准库时间戳；
- 隐私提示改为真实文案：错误信息可能含主机名/路径。

Wails test mode + CDP 验证：

```text
HAS_START=true
21:30:40 INFO app 山水 starting version=0.5.2 data=...
21:30:40 INFO app WebView2 Runtime 157.0.4341.60; data root ...
21:30:40 INFO app [WebView2] Environment created successfully
```

详见 [logs-page-check.txt](logs-page-check.txt)。

## 3. 已知限制

- SSH 验收在本地 fixture 上完成，没有使用外部生产 SSH 服务器/真实凭据。
- 没有自动化 UI 级“点击保存隧道→启动→打开站点”的 Wails 端到端测试；事件处理代码已编译，后端链路已测。
- 私钥认证路径未在本次 fixture 中单独覆盖（当前测试主要密码认证）。
- 日志页没有服务端搜索/分页；仅前端过滤。
- 日志仍可能包含主机名、路径或错误文本；没有完整脱敏器。
- `ChainsPage` 独立页面仍以演示数据为主；入口链实际配置在新建/编辑隧道向导中。

## 4. 下一步

- 私钥认证 fixture；
- 跨版本升级；
- 移除/改造 ChainsPage；
- 主密码加密方案。
