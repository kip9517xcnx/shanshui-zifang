# M1-A：真实隧道接入 Wails 后端与隧道页

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 第一个纵向切片：真实 tunnel 管理器接入 Wails 事件；隧道页启动/停止真实 profile；设置页展示真实数据根与 Runtime |
| 结论 | **通过（第一切片）** |
| 证据 | [go-test.txt](go-test.txt) |

---

## 1. 实现范围

### 后端

新增 `internal/tunnelmanager`：

- `Save`：保存内存中的隧道配置（服务器、用户、认证、转发）；
- `Start`：读取密码或私钥，创建真实 `tunnel.Tunnel`；
- `Stop`：断开并关闭本地转发；
- `List`：供界面读取的脱敏 View（不含密码/私钥）；
- 状态回调：`connecting/connected/retrying/stopped`，含 retry 次数、错误、主机密钥指纹；
- 首次连接执行 TOFU（信任并记住本次进程内的主机密钥），后续同一进程内不匹配则拒绝；
- 密码/私钥只保存在内存，不写入前端状态或磁盘。

`main.go` 新增事件桥：

| 事件 | 方向 | 作用 |
|---|---|---|
| `tunnel:list-request` | 前端 → 后端 | 请求隧道列表 |
| `tunnel:list` | 后端 → 前端 | 返回脱敏隧道列表 |
| `tunnel:save` | 前端 → 后端 | 保存向导配置 |
| `tunnel:start` / `tunnel:stop` | 前端 → 后端 | 启动/停止 |
| `tunnel:status` | 后端 → 前端 | 真实状态更新 |
| `tunnel:error` | 后端 → 前端 | 可读错误（Toast） |

### 前端

- `App.tsx`：启动时请求真实列表；收到非空列表后替换 mock 数据；监听状态/错误；
- `NewTunnelWizard`：保存时把密码/私钥路径/转发规则发给后端；
- `TunnelsPage`：连接/断开对真实 profile 调用 `tunnel:start/stop`；mock 数据仍保留回退提示；
- `SettingsPage`：展示真实 `dataDir`、WebView2 Runtime 版本与可用状态；
- 侧栏/状态栏版本更新为 `v0.2.0 · M1`。

## 2. 验证

### 后端真实生命周期

`TestManagerRealTunnelLifecycle`：

- 本地 SSH 测试服务器 + HTTP 服务；
- `Save` 密码 profile + 本地转发；
- `Start` 后状态变为 `connected`，记录主机密钥指纹；
- 通过本地转发端口取得 HTTP 内容 `m1-tunnel-ok`；
- `Stop` 后状态 `stopped`。

```text
=== RUN   TestManagerRealTunnelLifecycle
--- PASS: TestManagerRealTunnelLifecycle (0.01s)
PASS
ok  	github.com/shanshui/shanshui/internal/tunnelmanager	1.838s
```

`go test ./...` 全仓库通过；前端 `npm run build` 通过。

### UI 实测（Wails test mode + CDP）

- 设置页显示真实数据目录和 `WebView2 Runtime 157.0.4341.60 可用`；
- 通过向导保存一条隧道后，后端日志出现 `tunnel saved`，隧道页从 mock 切换为真实列表，状态显示“已停止”；
- 状态栏统计随真实列表变为 `1 个已停止`。

## 3. 已知限制（M1-B 继续）

- 密码/私钥、profile 只存在内存；重启应用丢失；还没有 DPAPI/AES-GCM 持久化。
- 主机密钥只在本次进程内 TOFU，未落 known_hosts；首次连接还没有用户确认 UI。
- 入口链尚未接入 `tunnelmanager`（当前 direct）；向导中的 chain 只是界面展示。
- “保存后自动连接”尚未实现，复选框已标注 M1-B。
- 站点页仍打开旧的 Wails browser demo；还未改成 browserhost 子进程。
- mock 数据仍在后端列表为空时作为回退展示。

## 4. 下一步 M1-B

- 加密凭据/profile 持久化（DPAPI/AES-GCM，绿色数据根）；
- known_hosts/首次指纹确认；
- 入口链接入 manager；
- 打开站点 → browserhost 子进程，接入已有的阻断/恢复；
- 删除 mock 路径。
