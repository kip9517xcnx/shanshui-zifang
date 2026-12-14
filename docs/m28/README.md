# M28.1 · 授权弹窗移入隧道浏览器

依据：用户明确要求“授权弹窗应该出现在对应的浏览器窗口，而不是主窗口”。只调整授权 UI 的位置与交互，不改白名单语义、代理、指纹或其他功能。

## 问题
旧流程在未知域名导航时：
1. browserhost 在标签内显示“等待确认”页；
2. 主程序收到事件后把主窗口拉到前台；
3. 主窗口弹出 React 授权模态；
4. 用户在主窗口选择后，主程序再回传 browserhost。

主窗口隐藏/最小化时体验错误，弹窗也没有和对应隧道浏览器绑定。

## 改动
- 授权页改为隧道浏览器内的居中卡片，三个按钮：
  - 仅本次允许
  - 加入隧道白名单
  - 拒绝
- 按钮使用内部 `shanshui://domain-decision/allow-once|allow-always|deny` 链接；
- `NavigationStarting` 和 `LaunchingExternalUriScheme` 都会拦截该内部 scheme，取消真实导航并回传一次选择；
- browserhost 新增 `domain-choice` 事件；主程序收到后：
  - 永久允许：写隧道级白名单、刷新代理；
  - 允许一次：给隧道代理发单次令牌；
  - 拒绝：显示阻断页并计入拦截数；
  - 最后通过既有 `domain-decision` 命令让页面继续。
- 删除主窗口授权模态、`browser:domain-prompt` 前端事件、`browser:domain-decision` 前端事件和 `showMain()` 拉起逻辑。
- 重复点击/两个 scheme 事件同时到达时只回传一次选择（`domainChoiceSent`）。

## 验证
- 新增真实 WebView2 测试 `TestDomainPromptButtonsEmitChoice`：
  - 未知域名导航出现授权卡片；
  - 点击“仅本次允许”产生一次 `DomainChoice`；
  - 重复点击不再产生选择；
  - 允许一次后目标页面正常加载。
- `go test ./internal/browserhost` 全量通过（约 99s）。
- `go test .`、`npm run build`、`go build . ./internal/...` 通过。

## 后续修复：预设标签整块可点击

实测：点击标签胶囊的文字可以打开隧道标签，但点击胶囊空白/内边距没有任何反应。原因是只有内部文字按钮绑定了点击。

修复：整个 `.browser-tag` 胶囊现在都可点击（编辑/删除图标除外），并增加手型光标和悬停边框。纯交互修复，不改变打开逻辑。

## 后续修复：起始页预设标签点击

实测：起始页的本地转发条目可以打开，但外部书签条目点击没有反应。外部 HTTPS 书签走 `target="_blank"` 时会被 WebView2 的弹窗判定拦住，事件不稳定。

修复：起始页所有条目改为内部 `shanshui://open/<base64url>` 链接；`NavigationStarting` 拦截后校验目标仍在当前隧道允许范围内，再通过延迟队列在同隧道开新标签。不再依赖 WebView2 的 `target=_blank` / popup blocker。新增真实 WebView2 测试 `TestHomePageLinkOpensTab`。

## 后续修复：会话恢复弹窗导致浏览器窗口被禁用

现象：浏览器打开后整个窗口无法点击，检查发现窗口带 `WS_DISABLED`，且没有可见对话框。

原因：脏会话会触发原生 `MessageBoxW` 会话恢复提示。该调用把浏览器窗口禁用后，对话框未能正常显示/返回，窗口一直保持禁用。与主窗口/浏览器的父子关系无关。

修复：
- 会话恢复提示改为浏览器内的卡片，按钮“恢复标签 / 不恢复”通过 `chrome.webview.postMessage` 回传；
- 主程序收到选择后恢复或清除会话，再让 browserhost 把起始页恢复；
- 删除 browserhost 的 `MessageBoxW` 会话提示和 `SHANSHUI_SESSION_PROMPT` 测试钩子；
- 修复 `ICoreWebView2WebMessageReceivedEventArgs` 三个字符串 out 指针绑定错误；
- 起始页条目也改用同一 WebMessage 机制，真实点击不再依赖自定义 scheme/popup blocker。

验证：真实 WebView2 测试覆盖会话卡片两个按钮、起始页书签点击、域名授权卡片；全量 `go test . ./internal/...` 通过。

## 后续修复：起始页书签整行可点击

现象：起始页里本地转发条目可以点击，书签条目点击没有反应。书签条目只有蓝色名称是链接，右侧灰色 URL 和行空白不可点；本地转发的名称本身就是 URL，所以看起来正常。

修复：书签/转发/白名单条目整行（名称 + URL）都作为链接，点击任意位置都会打开标签；样式改为整行悬停、名称下划线。

## 后续修复：起始页书签改为普通导航拦截

前述 WebMessage 方案在完整应用里仍不稳定。最终改为最小修复：
- 起始页书签/转发/白名单条目使用普通 `href` 链接；
- browserhost 在 `NavigationStarting` 中发现来源是起始页、目标不是起始页自身时，取消起始页导航并在同隧道开新标签；
- 目标仍经过当前隧道的白名单/本地转发校验，未允许则计入拦截；
- 不再依赖 WebView2 的 `target=_blank`、popup blocker 或页面脚本。

验证：真实 WebView2 测试覆盖书签点击、灰色 URL 区域点击、本地转发、未配置 loopback 阻断；全量 browserhost 测试通过。

## 最终修复：只让名称超链接可点，只拦截起始页标记导航

- 起始页条目恢复为“名称超链接 + 地址文本”，点击地址或行空白不再跳转；
- 名称链接指向起始页内部标记 `http://127.0.0.1/__shanshui_open?data=...`；
- `NavigationStarting` 只拦截这个标记地址，其他导航（连接按钮、脚本跳转、普通链接）完全按原有逻辑；
- 标记地址解码后先按主程序提供的起始页数据（书签/转发/白名单）校验，再开新标签；代理仍按隧道白名单出站；
- 不移除超链接、不扩展整行点击、不再使用 `target=_blank` 或页面脚本。
