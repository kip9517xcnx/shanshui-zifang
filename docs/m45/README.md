# M45 · 服务器会话与浏览器白名单开关

| 项目 | 内容 |
| 版本 | v0.14.0（补丁 v0.14.1） |
| 目标 | 服务器成为可独立连接/停止的有状态单位；每浏览器可关闭域名白名单；收尾已沟通的交互与构建项 |
| 结论 | 服务器自动连接、手动启停、停止重连、真实倒计时；浏览器级白名单开关；白名单 `*` 显式报错；标签右键补“复制地址/重新加载”；版本资源随 `VERSION` |

---

## 1. 服务器会话模型

服务器不再只是配置：它拥有自己的 SSH 会话（管理器键 `srv:<id>`），与浏览器链路（`brw:<id>`）、转发（`fwd:<serverID>`）会话相互独立。

- **自动连接**：应用启动（`ui:ready` / 可移植解锁）时，对每个 `autoConnect` 开启的服务器建立会话。总开关是设置页的「启动后自动连接」（`AutoConnectOnLaunch`）；关闭后服务器与转发都不自动启动。
- **主机密钥保护**：自动连接前检查该服务器路径上所有 Server 跳的主机密钥；任一未信任则跳过，不弹窗、不阻塞启动。首次手动连接仍走既有确认流程。
- **手动启停**：服务器卡片新增「连接 / 停止」。停止会关闭该服务器自己的会话，并切断所有经过该服务器的浏览器链路与转发（相关 SSH 连接关闭、进入重试并显示「服务器已停止：<名称>」）；浏览器窗口与转发监听保留，重新启动服务器后自动重连。低耦合：只断网络，不停窗口/监听。未显式停止过的服务器不设闸，依赖者仍可按需连接。
- **停止重连**：重连中的服务器点击「停止」会取消退避循环，进入 `stopped`。
- **真实倒计时**：`route.Session` 在进入 `retrying` 时写入 `Status.RetryAt`（Unix 毫秒）与 `Status.RetryCount`，服务器卡片显示「重连中 · 第 N 次 · Ns 后重试」；进入连接/就绪/停止时清除倒计时，成功连接清零次数。退避按 FR-A8：base 1s、×2、上限 60s、±20% 抖动，连接稳定 60s 后才重置退避。
- **状态口径**：服务器卡片优先显示自己的会话状态；没有自己的会话时回退到依赖者聚合状态。手动停止后显示「已停止」。`activeSessions` 仍表示依赖它的浏览器/转发会话数。
- **编辑与删除**：编辑正在连接的服务器会在保存后重建会话；删除前先释放会话。

### 数据兼容

`route.Server` 新增可选字段：

```json
{"autoConnect": false}
```

- 缺失即为开启；保存默认值时不写该键，旧文件保持不变。
- 旧版本读取时忽略该键，仍按需连接，不会报错。
- 新增 `TestServerAutoConnectDefaultsOn` 覆盖缺失/显式 false/默认不写键。

### 与转发的边界

- 退出时不再把转发运行状态写回 `ForwardRule.AutoStart`（删除 `persistForwardAutoStart`）。用户配置的 `AutoStart` 保持原样；上次临时启动的转发不会在下次启动自动恢复。
- 设置页「启动后自动连接」现在是唯一总开关：启动服务器 + 启动 `AutoStart` 的转发。

---

## 2. 每浏览器域名白名单开关

浏览器配置新增「启用域名白名单」复选框（仅绑定链路的浏览器显示）。

- 关闭后，该浏览器的外部访问不再按域名拦截：顶层导航、子资源、新窗口、代理 CONNECT 全部放行。
- 本机地址始终拦截：`localhost`、`*.localhost`、回环、`0.0.0.0`、`::`、链路本地（含云元数据地址）、IPv4 简写与空主机名。
- 仅本机浏览器没有外部链路，开关无效且不持久化。
- 实时生效：保存后同步到代理与已打开窗口的所有标签，无需重开浏览器。
- 崩溃恢复同样尊重开关：关闭白名单的浏览器可恢复任意外部标签，本机地址仍拒绝。
- 起始页白名单卡片标注「已关闭，不拦截」；浏览器卡片显示「白名单：已关闭，不拦截」。
- 数据：`route.Browser.disableDomainWhitelist` 可选字段，缺失即白名单开启；默认不写键。覆盖测试见 `internal/route/browser_whitelist_test.go`、`internal/browserpolicy/local_target_test.go`、`internal/browserproxy/allow_switch_test.go`、`internal/browserhost/navigation_domain_switch_test.go`。

---

## 3. 交互与构建收尾

- **白名单 `*` 显式报错**：`browserpolicy.ValidateValues` 拒绝 `*` 与 `*.x`，以及无效域名/IP；白名单保存返回具体错误，不再静默丢弃。
- **标签右键菜单**：新增「复制地址」「重新加载」，与既有“复制标签页/关闭标签/关闭其他/关闭右侧”并列。
- **版本资源**：新增 `tools/stamp-winres-info.ps1`，从 `VERSION` 同步 `build/windows/info.json` 与 `build/config.yml`；`generate:syso` 任务在生成前执行。脚本显式按 UTF-8 读写，避免 PowerShell 5.1 ANSI 误读中文。
- `VERSION` 升至 `0.14.0`。

---

## 4. 验证

```text
go test -count=1 ./...                       通过（20 个包，退出码 0；日志 .cache/m45-test-final2.txt）
npm --prefix frontend run build              通过（tsc + vite）
go build ./internal/... .                    通过
go build -tags production -trimpath ...      bin\shanshui.exe 生成
wails3 generate syso + VersionInfo           FileVersion / ProductVersion = 0.14.0
```

- `go vet ./internal/route ./internal/browserpolicy ./internal/browserhost .`：仅原有 5 条 `unsafe.Pointer` 警告（`chrome.go`/`win32.go`）。
- `go build ./...` 仍会在 `build/ios`（Wails iOS 模板，无 `main`）失败；该目录未被本批修改。
- 真机验收待办：服务器自动连接/手动停止/重连中停止与倒计时、白名单开关、右键复制地址/重新加载。

---

## 6. v0.14.1 补丁：停止服务器未切断依赖者

真机反馈：0.14.0 中点击服务器「停止」只关闭了服务器自己的会话，浏览器仍可经链路访问，出口 IP 不变。原因是浏览器/转发各自持有独立 SSH 连接，服务器会话停止不影响它们。

修复：`route.Manager` 增加服务器停止闸门。

- 停止服务器时 `SetServerDisabled(id, true)`：所有经过该服务器的会话立即关闭相关 hop 并进入重试，错误为「服务器已停止：<名称>」。
- 启动服务器时清除闸门并唤醒等待中的会话，立即重连。
- 未显式停止过的服务器不设闸，依赖者仍可按需连接。
- 浏览器窗口、转发监听不关闭，符合低耦合。
- 新增 `TestSessionServerDisabledGate`、`TestManagerServerGate`。
- v0.14.1 验证：除 `internal/browserhost` 真实 WebView2 用例外的 19 个包全部通过（日志 `.cache/m45-1-nonbh.txt`）；该包的 `TestTunnelTabURLTracksTopLevelNavigation`、`TestTunnelWindowStaysEnabled`、`TestHomePageLinkOpensTab`、`TestTunnelHomePageAndLocalForwardOrigins` 在本机连续跑包时偶发 `0xc0000005`（`pumpOnce`/`DispatchMessage`，历史已知问题），逐个单独运行均通过；本补丁未修改 browserhost。`bin\shanshui.exe` FileVersion/ProductVersion = 0.14.1。

---

## 5. 未做 / 待决策

- 浏览器标签右键「固定标签」、拖拽预览动画：仍为后续项。
- 仅本机浏览器真实窗口打开状态：仍以 `local` 状态口径表达。
- 备份文件区分 DPAPI/可移植类型：需要后端类型元数据。
- 启动 fatal `MessageBoxW` 品牌化：仅极端启动失败路径。
- WebView2 `alert/confirm/prompt` 仍阻断（防钓鱼默认）；如需放行需单独确认。
- 关闭白名单后权限仍按标签页勾选授予（不按请求来源判断），第三方 iframe 可能继承页面权限；如需收紧需单独确认。
- 本机地址防护只覆盖字面量（`localhost`、回环、链路本地等）；域名解析到这些地址的情况不拦截，与白名单开启时的规则一致。
- 浏览器与转发卡片暂未展示重试次数/倒计时（仅服务器卡片展示）；两者仍按同一 `route.Session` 退避重连。
- 服务器会话与浏览器/转发各自一条 SSH：停止/启动通过 `route.Manager` 的服务器闸门保证依赖者同步断网/恢复，但健康状态可能短暂不一致；共享连接需要改 route 核心，本次不做。
