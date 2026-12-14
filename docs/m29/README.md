# M29 · 隧道浏览器自绘外壳

依据：用户确认测试链路基本可用后，要求开始浏览器 UI 部分并自行推进。本里程碑只改浏览器窗口的绘制与交互外观，不改隧道、代理、白名单、授权、会话恢复和起始页导航语义。

## 范围

- 一个隧道仍然是一个浏览器窗口，多标签只是同一窗口内的标签。
- 窗口标题为 `山水 · 隧道名`；v0.9.26 起原生标题栏也被替换为自绘标题栏。
- 不增加地址栏、书签编辑或其他未沟通过的功能。
- 起始页仍然只有名称超链接可点，地址文本不可点；普通导航仍不会被超链接标记拦截。

## 改动

### 自绘外壳

- 删除原有的原生 `BUTTON` 标签/工具条和 `STATIC` 文本控件，改为在窗口客户区用 GDI 自绘。
- 固定四段布局，按 DPI 缩放：
  - 标题栏 34 px（v0.9.26 起自绘，含窗口控制）；
  - 标签栏 32 px；
  - 工具条 40 px；
  - 状态栏 24 px；
  - WebView 内容区从 106 px 到窗口底部减 24 px。
- 窗口使用 `WS_CLIPCHILDREN`，避免父窗口绘制覆盖 WebView 子窗口。
- 保留 `onCommand(toolNewTab)` 等工具入口，现有测试和业务调用不受影响。

### 标签栏

- 每个标签带图标：起始页使用 Home，站点使用 Globe。
- 当前标签使用白色/深色卡片背景、顶部 2 px 强调线和半粗体标题。
- 非当前标签支持悬停底色；站点标签带独立关闭 `×`，悬停关闭按钮时变红。
- 标签标题按中英文分别估算宽度，超长使用省略号。
- 标签超出窗口宽度时，标签栏两端显示左右滚动按钮；滚轮也可横向滚动。切换/新建/关闭标签时自动保证当前标签可见。

### 工具条

- 使用 Segoe MDL2 Assets 图标：
  - 后退、前进；
  - 刷新，加载中切换为停止方块；
  - 关闭标签；
  - 复制当前地址；
  - 新标签（回到起始页，保持原有行为）。
- 图标支持悬停、按下和禁用态；禁用图标不响应悬停和点击。
- 左侧显示当前标签名，右侧显示隧道连接状态胶囊：
  - 已连接：绿色；
  - 连接中/重连中：琥珀色；
  - 未连接：灰色。

### 状态栏

- 左侧：`已拦截 N 个外部请求 · WebRTC 已禁用/已允许 · 隐私增强已开启`。
- 右侧：`独立会话 · 隧道名`。
- 拦截计数变化时主动重绘状态栏，不需要等待页面状态变化。

### 主题与 DPI

- 读取 `AppsUseLightTheme` 自动选择浅色/深色配色；监听 `WM_SETTINGCHANGE` / `WM_THEMECHANGED` 刷新。
- 通过 `DwmSetWindowAttribute` 让原生标题栏跟随深色主题。
- 通过 `GetDpiForWindow` 和 `WM_DPICHANGED` 按 100%/125%/150% 等比例缩放布局、字体、标签和状态胶囊。
- 起始页、阻断页、未知域名授权卡和会话恢复卡补充 `prefers-color-scheme: dark` 样式，并与外壳背景色对齐。

### 交互细节

- 工具按钮按下时 `SetCapture`，鼠标在按钮外松开不会误触发，窗口失去捕获时清除按下态。
- 标签/工具条区域显示手型光标；离开窗口清除悬停态。
- 标签栏滚轮滚动后清除悬停，避免关闭按钮停在错误标签上。

## 验证

- `TestChromeContentRectScalesWithDPI`：96/120 DPI 下内容区边界正确。
- `TestChromeTabAndToolbarHitTesting`：标签矩形、关闭按钮、工具按钮和状态胶囊的命中范围正确。
- `TestChromeToolEnabledState`：后退/前进/关闭/复制在起始页和站点页的启用状态正确。
- `TestChromeKeepsActiveTabVisibleOnOverflow`：标签溢出时当前标签自动滚入可视区，左右滚动按钮可命中并改变滚动位置。
- `TestChromeClickHitPath`：隐藏的真实 WebView2 窗口中，通过 Win32 鼠标消息点击标签、工具条关闭、标签关闭和新建标签，行为与原有逻辑一致。
- `go test ./internal/browserhost` 全量通过。
- `go test . ./internal/...` 全量通过。
- 使用 `SHANSHUI_CHROME_PREVIEW=1 go test ./internal/browserhost -run TestChromePreview` 生成浅色、深色、125% DPI、加载中、重连、未连接和标签溢出预览图，逐项检查布局、文字省略、状态色和按钮图标。

## 未做

- 未加入地址栏、书签管理、下载管理或其他新功能。
- 未改白名单、代理、授权、会话恢复和起始页链接拦截逻辑。
- 未启动生产版 `bin\shanshui.exe` 做自动冒烟测试；未签名 exe 会触发 Windows SmartScreen，需用户手动启动验证。

## 后续修复：顶部闪烁与自绘标题栏（v0.9.26）

用户实测反馈：“界面顶部闪烁的有点严重”，并且原生标题栏和自绘内容不协调。处理如下：

- 自绘外壳改为双缓冲：内存 DC + 兼容位图绘制完整 chrome，再 BitBlt 顶部（标题栏/标签栏/工具条）和底部状态栏；父窗口启用 `WS_CLIPCHILDREN`，不覆盖 WebView 子窗口。
- 窗口创建改为“先隐藏、安装消息处理、换掉原生非客户区、再显示”，避免启动时先闪出原生标题栏。
- 通过 `WM_NCCALCSIZE` 让客户区覆盖整个窗口；最大化时客户区限制在显示器工作区。
- 新增 34px 自绘标题栏：应用图标、`山水 · 隧道名`、最小化/最大化-还原/关闭按钮；关闭按钮悬停红色，按钮支持按下态。
- 自绘标题栏可拖动、双击最大化；`WM_NCHITTEST` 提供四边/四角缩放命中区，内容区保持 HTCLIENT。
- 使用 `DWMWA_WINDOW_CORNER_PREFERENCE` 让 Windows 11 窗口保持圆角；固定布局随 DPI 缩放。
- 内容区顶部从 72px 调整为 106px（标题栏 34 + 标签栏 32 + 工具条 40），底部状态栏仍为 24px。
- 新增 `TestChromeCustomFrameAndHitTesting`：验证客户区覆盖整个窗口、标题栏 HTCAPTION、窗口按钮 HTCLIENT、四边缩放命中和内容区命中。
- 预览测试更新为包含自绘标题栏，并增加关闭按钮悬停态预览。
- `go test ./internal/browserhost` 与 `go test . ./internal/...` 全量通过；重新构建 `bin\shanshui.exe`。

## 后续修复：标签切换闪屏/透明（v0.9.27）

用户实测反馈：切换标签会闪屏，甚至窗口短暂透明看到桌面。

原因有两处：

1. `activateTab` 按标签索引顺序逐个设置可见性，切到后面的标签时会先隐藏旧标签，再显示新标签，中间存在一段所有 WebView 都不可见的空档。
2. 双缓冲只回贴了标题栏/标签栏/工具条和状态栏，内容区从未写入父窗口背景；WebView 空档期间内容区没有可显示的像素，DWM 会露出桌面。

修复：

- 切换时先设置新标签可见，再隐藏其他标签；
- 双缓冲改为整窗 BitBlt，父窗口启用 `WS_CLIPCHILDREN`，有 WebView 时不会覆盖子窗口，无 WebView 时用主题背景填满内容区；
- 建窗后、创建 WebView 前先用主题背景填充整个客户区，保证内容区底层始终有不透明背景；
- 切换完成后主动 `UpdateWindow`，立即补画暴露区域；
- 为每个 WebView2 控制器设置与当前主题一致的不透明默认背景色，主题切换时同步更新；
- 修正 `COREWEBVIEW2_COLOR` 的 Win64 COM 调用：4 字节结构按值放入寄存器，原绑定误传指针导致背景色没有生效；真实 WebView2 测试读取默认背景色确认已生效；
- 保留隐藏 WebView2 真实点击测试，新增的背景绘制不改变标签/工具条命中逻辑。

验证：`go test ./internal/browserhost`、`go test . ./internal/...` 全量通过；重建 `v0.9.27`。屏幕闪烁/透明只能在真机交互中确认，需用户手动启动验证。

## 后续功能：窗口位置记忆与登录密码保存提示（v0.9.28）

### 窗口大小/位置

- 每个隧道在加密 profile 中保存最近一次正常窗口矩形（`TunnelWindows[tunnelID]`）和最大化状态。
- 拖动/缩放结束（`WM_EXITSIZEMOVE`）、最大化/还原、关闭浏览器窗口时都会上报最新位置。
- 重新打开该隧道浏览器时，按保存的矩形创建窗口；如果保存位置已经离开当前所有显示器，则自动居中到主屏。
- 最大化状态使用 `WINDOWPLACEMENT` 的正常矩形 + `SW_MAXIMIZE` 恢复；最小化状态只保存正常矩形，不会以最小化状态重新打开。
- 新增 `TestChromeCapturesWindowBounds`、`TestStoreWindowPlacementPersists`。

### 登录密码保存提示

- 站点页面注入登录表单监听脚本：
  - 仅顶层文档；
  - 监听 `submit` 和密码框上的 Enter；
  - 只处理一个可见、非 `autocomplete="new-password"` 的密码框；
  - 不拦截提交，不改变登录行为；脚本不记录日志。
- 捕获到用户名/密码后，在隧道浏览器工具条下方显示自绘保存条：
  - `保存密码？ 用户名 @ 主机`；
  - `保存` / `不保存` 两个按钮；
  - 保存条显示期间 WebView 内容区自动下移，关闭后恢复；
  - 密码不会显示在界面上。
- 用户点击“保存”后，browserhost 才通过本机控制管道把凭据送回主程序；主程序：
  - 先按隧道 ID、URL 主机和路径前缀匹配已配置站点，尽量保存为站点名；
  - 同站点同用户名已有凭据时更新密码，否则新增；
  - 通过现有 `profile.Store` 写入加密 profile/可移植保险库；
  - 更新密码库列表并提示“密码已保存到密码库”。
- 自动填充后直接提交相同凭据不会再次弹出保存提示；修改密码后会提示。
- 密码库锁定时保存在主窗口提示“密码库已锁定，请先在主窗口解锁”，不会写入明文。
- 新增真实 WebView2 测试 `TestCredentialCaptureShowsPromptAndEmitsSave`，覆盖表单提交捕获、保存条出现、保存事件内容和密码不落日志。
- 新增 `TestChromeCredentialPromptLayout` 和主程序 `TestSaveBrowserCredentialResolvesSiteAndUpdates`。
- 说明：M29.4 先覆盖点击/DOM/URL/整页跳转路径；M29.5 再补 fetch/XHR 成功登录检测。

## M29.4 · 登录保存闭环完善（v0.9.29）

- 增加 SPA/fetch 登录的保守检测：点击登录类按钮后，如果 URL 变化、密码框消失或表单被替换，再上报凭据；整页跳转时通过 `pagehide` 补报；不 monkeypatch `fetch`/XHR，不改变页面网络行为。
- 登录按钮仅限 `type=submit` 或文案匹配“登录/登陆/sign in/log in/login/提交/submit”的按钮，减少“显示密码/忘记密码”等误弹。
- 保存结果回传浏览器：点击“保存”后状态栏先显示“正在保存密码…”，主程序完成写入后回传：
  - 成功：绿色“密码已保存到密码库”；
  - 失败/密码库锁定：红色错误提示；
  - 6 秒后自动清除，不改变浏览器布局。
- 新增 `credential-result` 控制命令，主程序通过现有 browserhost 控制管道回传结果。
- 新增真实 WebView2 SPA 点击/整页跳转测试 `TestCredentialCaptureSPAClick`、`TestCredentialCaptureSPANavigation`，以及状态栏提示测试 `TestChromeCredentialNoticeExpires`。
- 如果页面登录按钮没有可识别文案或不是 submit 类型，且登录请求也不符合 M29.5 的同源登录请求条件，仍可能不提示；需要按具体页面适配。

## M29.5 · 网络登录保存兼容（v0.9.30）

- 在页面注入脚本中包装 `fetch` 和 `XMLHttpRequest`，不改变原请求参数、返回值和响应处理；仅观察同源非 GET 请求。
- 仅在以下任一条件满足时考虑登录请求：
  - URL 路径包含 login/signin/auth/session/token/sso/logon/password 等关键词；
  - 请求体包含当前密码框或用户名的值。
- 只有请求成功（fetch 2xx/重定向、XHR 200–399）后才上报凭据；普通刷新、统计等 POST 不弹保存条。
- 新增真实 WebView2 测试：
  - `TestCredentialCaptureFetchLogin`
  - `TestCredentialCaptureXHRLogin`
  - `TestCredentialCaptureIgnoresUnrelatedPost`
- 剩余限制：登录请求使用跨域接口、用户名和密码不在同一请求体、或响应始终为 200 但实际登录失败的站点，可能仍需按具体页面适配。
