# M30 · 标签并入标题栏（品牌区布局）

> 注：M30.4/M30.5 的自研密码保存/自动填充已在 M31（v0.9.39）移除，站点密码改由 WebView2 内置密码管理器保存和填充。

依据：用户要求美化浏览器顶部，让标签代替独立标题栏，类似 Chrome 的布局；在两种方案中选择“保留品牌区”。

## 布局

- 移除原 34px 独立标题栏和 32px 独立标签栏，合并为一条 40px 顶部条：
  - 左侧品牌区：`山` 图标 + `山水 · 隧道名`；
  - 品牌区右侧：标签；标签不足时剩余空白可拖动；
  - 右侧：最小化 / 最大化-还原 / 关闭按钮；
  - 标签溢出时：标签视口左右两端显示滚动箭头，超出视口的标签片段会被裁掉，不再压住窗口按钮。
- 工具条保留 40px，状态栏 24px。
- 内容区顶部从 106px 降为 80px；凭据保存条显示时仍额外下移 40px。
- 品牌区、空白顶部条支持拖动和双击最大化；标签、滚动箭头、窗口按钮为可点击区域，不影响窗口拖动。

## 标签视觉

- 当前标签使用顶部圆角卡片，底部与工具条连通；不再使用独立强调线，靠卡片、粗体和蓝色图标区分。
- 非当前标签透明；悬停时使用顶部圆角底色。
- 每个站点标签保留图标和关闭 `×`；关闭按钮只在标签完整处于可视区时显示。
- 标签标题继续按中英文估算宽度并省略；超长标签最多 260px。
- 标签溢出位置和滚动由新的标签视口计算，品牌区和窗口按钮不会与标签命中区重叠。

## 验证

- 更新：
  - 96/120 DPI 内容区顶部断言（80/100）；
  - 顶部条 HTCAPTION 命中；
  - 标签起始位置、顶部/底部边界；
  - 标签溢出时当前标签可见和左右滚动按钮。
- 预览检查：浅色、深色、125% DPI、凭据保存条、标签溢出。
- `go test ./internal/browserhost` 全量通过。
- `go test . ./internal/...` 全量通过。

## 未做

- 未加入 Chrome 的标签组、标签搜索、固定标签或悬停卡片。
- 自绘最大化按钮仍不提供 Windows 11 Snap Layouts 浮层。
- 标签达到上限时使用左右滚动箭头，不做 Chrome 式动态缩小标签。

## M30.2 · 每隧道浏览器完全隔离（v0.9.35）

核心不变量：**A 隧道浏览器和 B 隧道浏览器毫无关联。** 它们应当在进程、WebView2 Environment、Profile、Cookie、代理和网络出口上全部独立。

此前 `hostKeyForTunnel` 在没有外部白名单时会返回共享的 `__local__` 宿主，导致本地-only 隧道共用一个 browserhost/Environment；这与“隧道浏览器”的语义冲突，也会让旧窗口在后来添加白名单/站点后继续停留在 local-only 状态。

调整：

- `hostKeyForTunnel(tunnelID)` 对任何非空隧道 ID 都返回该隧道 ID，不再回退到共享本地宿主。
- 每个隧道都启动自己的 browserhost 进程和 WebView2 Environment，使用该隧道的 Profile 目录和代理。
- 每个隧道浏览器始终拿到自己的 `--proxy-server`，`allowExternal` 对隧道浏览器为 true。
- 浏览器先做第一道域名判断：
  - 本地转发 origin、隧道白名单、站点主机允许；
  - 其他外部域名进入未知域名授权流程；
  - 拒绝的域名不会到达代理。
- 代理继续做第二道 fail-closed 判断，只转发浏览器已允许的域名；代理 dialer 始终来自对应 SSH 隧道，不会直连。
- `127.0.0.1/localhost` 继续走 `--proxy-bypass-list` 和 SSH 本地转发，不经过外部代理。
- 删除“白名单变化时在共享宿主/隧道宿主之间迁移浏览器”的中间逻辑；宿主不再切换，迁移失去意义。
- 代价是每个隧道都有自己的 WebView2 环境和代理，不能再依赖共享本地宿主省内存。

更新测试：
- `TestHostKeyForTunnel`：本地-only、空站点、白名单、外部站点隧道均返回各自隧道 ID。
- `TestTunnelHostKeyDoesNotDependOnWhitelist`：白名单变化不改变宿主，A/B 不共享。
- `TestTunnelTabOptionsEnableExternalForEveryTunnel`：每个隧道浏览器都启用外部导航，由浏览器策略决定是否放行。

升级后需要关闭旧浏览器窗口并重新打开，才能让旧进程退出、使用新的独立宿主。

## M30.3 · 每隧道独立任务栏图标（v0.9.36）

目标：A 隧道浏览器和 B 隧道浏览器在 Windows 任务栏上必须是两个独立图标，而不是被合并成同一个 `shanshui.exe` 图标。

实现保持低耦合，只改 browserhost 的任务栏身份：

- 每个隧道使用稳定哈希生成独立 AppUserModelID：
  - `ShanShui.Browser.<tunnelID 的 SHA1 前 8 字节>`；
  - browserhost 进程在创建窗口前通过环境变量拿到 host key 并调用 `SetCurrentProcessExplicitAppUserModelID`；
  - 同一隧道重开使用同一 AUMID，固定任务栏不会漂移。
- 每个窗口生成 16px/32px 两个 HICON：
  - 背景色从隧道 ID 稳定映射到 12 色高对比调色板；
  - 图标中心绘制隧道名首字（英文/数字保留，中文取首字，空名用“山”）；
  - 通过 `WM_SETICON` 设置窗口小/大图标；
  - 窗口销毁时释放 HICON。
- browserclient 仅增加一个 `TaskbarID` 透传字段；主程序只传 host key。没有修改代理、导航策略、白名单、Profile 或 WebView2 Environment。
- 因为 M30.2 后每个隧道本来就使用独立 browserhost 进程，AUMID + 独立图标后任务栏、Alt+Tab 和固定行为都按隧道分开。

验证：
- `TestTaskbarIdentityIsStableAndUnique`：A/B AUMID 不同，同隧道稳定。
- `TestTaskbarIconGeneration`：标签、颜色、16/32 图标生成。
- 任务栏图标预览：浅色桌面下生成不同颜色/首字的图标。
- `go test ./internal/browserhost`、`go test . ./internal/...` 全量通过。

注意：这是 Windows 任务栏身份方案，任务栏实际分组/固定效果需要在普通桌面真机确认。

## M30.4 · 自动填充入口与代理空闲回收（v0.9.37）

- 自动填充：
  - 站点卡片中，允许自动填充的标签新增锁定图标按钮；
  - 点击后前端发送 `ui:autofill {id}`，复用既有后端 `Page.Autofill`，不新增业务路径；
  - 只有该标签页已经打开时可填充，未打开会提示；默认不自动提交；
  - 密码库页面说明同步更新，不再显示“下一阶段接入”。
- 代理空闲回收：
  - `closeIdleBrowserHost` 在关闭空闲 browserhost 时，同时停止该隧道的 HTTP CONNECT 代理；
  - 持有 `browserMu` 时停止代理，避免新 browserhost 在关闭和停止之间重新启动；
  - 下次打开浏览器时按需重建代理，不影响隧道重连。
- 验证：
  - 前端 `npm run build`；
  - `go test ./internal/browserhost`；
  - `go test . ./internal/...`。

## M30.5 · 打开站点自动填充（v0.9.38）

- 新增/恢复的站点标签会在页面加载后自动尝试填充：
  - 条件：站点开启“允许自动填充”、密码库已解锁且存在同名凭据；
  - 浏览器会短暂重试，等待异步登录表单出现；
  - 只填充，不提交。
- 覆盖两条打开路径：
  - 主窗口站点卡片打开；
  - 起始页书签打开（起始页书签标签现在保留书签名称，便于匹配站点和显示）。
- browserhost 的 `autofill` 命令除了旧的 `sites` 表，还会按隧道窗口内的标签名查找页面；之前 `tunnel-open-tab` 路径没有注册旧 `sites` 表，导致自动/手动填充都报“site is not open”。
- 同一标签只自动填一次；关闭后重新打开会重新尝试。
- 手动锁定按钮保留，用于自动填充错过或页面后续才显示登录表单的情况。
- 测试：`TestPageAutofillFillsFormWithoutSubmitting` 覆盖按标签查找和填充；起始页书签测试适配保留书签名称。
