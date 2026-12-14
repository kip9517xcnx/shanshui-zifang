# Mullvad Browser 接入实测

实测日期为 2026 年 11 月 27 日，时区为 Asia/Shanghai。

2026 年 11 月 28 日的产品接入结果见 [Mullvad Browser 产品接入](integration.md)。指纹检测与功能回归结果见 [指纹网站后台验收](fingerprint-verification.md)。

## 结论

Mullvad Browser 的 Windows 独立发行文件可启动，可经山水现有浏览器代理访问 HTTPS，可通过 Win32 父子窗口挂接进入原生宿主。隐藏浏览器工具栏后，已得到宿主地址栏下方显示 Mullvad 页面内容的原型。

直接使用 WebDriver BiDi 可以完成导航、标签创建与关闭、SPA 地址事件通知，并保留原生启用的 uBlock Origin、NoScript 和 Mullvad Browser Extension。启用控制会话时，页面读取 navigator.webdriver 的结果为 true，这项差异需要纳入接入决策。

当前成果覆盖技术可行性验证。山水产品入口的浏览器后端接入仍需开发与回归验收。

## 环境与证据

| 项目 | 结果 |
|---|---|
| 系统 | Windows 11 Pro x64，Build 26200 |
| 浏览器 | Mullvad Browser 16.0.3，Gecko 153.8.0esr |
| 辅助验收工具 | geckodriver 0.37.1、本机网页探针、Win32 原生宿主、WebDriver BiDi |
| 下载包 | 110171352 字节，约 105.1 MiB |
| 浏览器目录 | 295824480 字节，约 282.1 MiB，178 个文件 |
| 校验 | 下载包 SHA-256 与 GitHub 发行资产记录一致，安装包 Authenticode 签名有效，签名主体为 THE TOR PROJECT, INC. |
| 测试数据 | 使用新建的隔离 Profile 与测试页面 |

完整结果见 [evidence.json](evidence.json)。嵌入截图见 [embedded.png](embedded.png)。

![Mullvad 内容区嵌入原型](embedded.png)

截图中的原生宿主用于验证窗口、输入和控制。其地址框、按钮与字体均为测试控件。

## 浏览器自身能力

| 能力 | 本次观察 | 对山水的价值 |
|---|---|---|
| 抗指纹基础 | privacy.resistFingerprinting 为 true，页面 hardwareConcurrency 为 4，WebGL 返回 Mozilla，页面本地字体枚举 API 为 undefined | 使用浏览器内部实现减少宿主硬件信息暴露 |
| 时区 | 页面时区为 Atlantic/Reykjavik，时区偏移为 0 | 收敛系统时区信息 |
| 语言 | 完成首次语言初始化后的页面语言为 en-US、en，HTTP Accept-Language 随后与页面保持一致 | 采用一套一致的页面与请求语言策略 |
| Canvas | 同页连续两次读取产生不同哈希 | 已有浏览器内部读取保护，接入时需要清点现有注入脚本 |
| Letterboxing | 开关为 true，宿主缩放后页面读取到 600×350、600×450、1000×500 等分桶尺寸 | 隐藏精确的窗口尺寸，同时带来页面边缘留白 |
| 站点分区 | privacy.firstparty.isolate 为 true | 提供第一方隔离基础，跨站场景仍需专项测试 |
| 私密浏览 | 默认 privatebrowsing.autostart 为 true，同一 Profile 完整退出并重启后 Cookie 和 LocalStorage 测试标记清空 | 适合临时身份与关闭清理 |
| 扩展 | 普通启动和直接 BiDi 启动中，uBlock Origin 1.77.0、NoScript 13.6.39.1984、Mullvad 扩展 0.9.11 均启用 | 可沿用内置追踪与脚本控制能力 |
| WebRTC | 默认可创建 RTCPeerConnection，代理条件下的 ICE 限制开关为 true | 需要接入山水既有 WebRTC 策略 |
| 设备权限 | 定位、通知、摄像头、麦克风默认查询结果为 prompt | 需要映射山水的默认拒绝与按站点授权策略 |
| 密码保存 | signon.rememberSignons 为 false | 保留登录和密码功能需要明确对应模式并单独验收 |
| 遥测 | 运行时 toolkit.telemetry.enabled 与 healthreport 上传开关为 false | 可以复用其已有配置 |
| DNS | 发行默认 network.trr.mode 为 3，使用 Quad9 DoH 地址 | 接入代理后需要核验 DoH 与目标域名解析路径 |

字体检测中的 document.fonts.check 仅作为探针记录。它可以因字体回退返回 true，这份数据不足以证明字体枚举完全受限。完整字体防护以官方设计说明和后续专项验收为依据。

## 与山水的联调

本次直接调用仓库中的 internal/browserproxy.StartWithOptions、SetHosts 和 SetDialer。测试 Dialer 提供受控网络出口，用于验证代理接口。实际 SSH 与 Tor 链路的端到端连接仍待对应环境验收。

| 场景 | 结果 |
|---|---|
| 链路尚未准备好 | HTTPS 页面进入连接错误状态 |
| 设置可用 Dialer | example.com 成功打开，标题为 Example Domain |
| 访问白名单外域名 | 访问被阻断 |
| 移除 Dialer 并关闭测试链路连接 | HTTPS 页面进入连接错误状态 |
| 普通 HTTP 外部测试地址 | 默认 HTTPS-Only 策略尝试升级为 HTTPS |

代理回读中 network.proxy.failover_direct 为 false。上述测试验证了本次导航的断链阻断行为，抓包级的 DNS、DoH、WebRTC 与后台连接审计仍需补充。

浏览器独立 Profile 与山水每个浏览器独立身份的模型契合。山水的链路管理、本地代理、域名白名单和连接等待状态可以复用。标签恢复可以消费 BiDi 的导航与 historyUpdated 事件，已有持久化逻辑仍需接入新的标签标识映射。

## 嵌入与控制

原型使用独立浏览器进程和独立原生宿主，通过 SetParent 挂接 HWND，并跟随宿主客户区调整大小。最终原型在隔离 Profile 中增加 userChrome.css 和界面样式加载设置，隐藏 Mullvad 自带的导航区与标签栏。浏览器二进制保持原始发行文件。

| 操作 | 结果 |
|---|---|
| 父子窗口挂接 | GetParent 回读为测试宿主 HWND |
| 隐藏自带导航区 | 页面内容显示在宿主地址栏下方 |
| 宿主地址框与访问按钮 | 成功驱动页面跳转 |
| 前进与后退 | WebDriver 与直接 BiDi 路径均通过宿主按钮验证 |
| 新建与关闭标签 | WebDriver 与直接 BiDi 路径均通过 |
| SPA 地址变化 | 收到 browsingContext.historyUpdated |
| 宿主缩放 | 子窗口尺寸跟随变化，Letterboxing 继续生效 |
| 中文基础输入 | 初始挂接出现输入焦点异常，补充激活与焦点事件转交后，直接 BiDi 保留扩展的原型输入通过 |
| Ctrl+T | 能创建浏览器内部标签，需要同步至山水自绘标签栏 |
| Ctrl+N | 会产生新的顶层窗口，需要统一接管窗口创建 |
| 宿主关闭 | 原型按测试流程解除挂接，随后结束控制会话并关闭浏览器 |

SetParent 的跨进程行为受窗口样式和 DPI 感知上下文影响。原型选用浏览器的 DPI 上下文创建宿主。多显示器切换、不同缩放比和 IME 候选窗仍需实机验收。

## 控制方式的差异

geckodriver 能快速完成浏览器级控制，但本次新建测试 Profile 会关闭发行包内的三个扩展。通过 geckodriver 控制浏览器界面还需要显式启用特权访问。

直接 WebDriver BiDi 路径保留了三个内置扩展，已经验证页面导航、标签生命周期和 SPA 事件。最终嵌入原型使用这个控制通道，并通过 Profile 样式隐藏原生工具栏。

两条控制路径下 navigator.webdriver 都为 true。普通启动下为 false。正式接入需要评估这个可见差异，或验证能满足同样控制需求的应用桥接方式。

直接 BiDi 初次使用等待完整加载的导航命令时曾超时，重建隔离会话后，使用导航事件与显式页面状态读取完成复测。生产控制需要明确导航完成条件和会话回收责任。

## 接入边界

建议保持当前浏览器控制协议，增加职责集中的 Mullvad 宿主适配。该适配负责进程、窗口挂接、激活与焦点、标签命令及事件转换。链路与代理继续沿用当前模块，UI 继续由山水负责。

正式接入的验收范围包括以下内容。

- 顶层窗口、弹出窗口和新标签创建统一受控。
- 原有快捷键、地址栏、标签顺序与关闭操作同步。
- 启动等待、链路故障、进程退出和会话恢复协同。
- 摄像头、麦克风、定位、文件、下载与外部协议权限映射。
- 默认临时模式与保留登录模式的产品语义。
- WebView2 登录态和密码数据的迁移方案。
- 远程控制对隐私特征的影响。
- 多显示器、DPI、中文输入法候选窗、弹出菜单、网页全屏和休眠恢复。

本次环境还未覆盖真实 Tor 连接、真实 SSH 服务器、完整网络泄漏审计和上述产品回归项。

## 参考资料

- [Mullvad Browser 16.0.3 发行包](https://github.com/mullvad/mullvad-browser/releases/tag/16.0.3)
- [Mullvad Browser 隐私设计](https://mullvad.net/en/browser/hard-facts)
- [Firefox WebDriver BiDi](https://firefox-source-docs.mozilla.org/remote/webdriver-bidi/index.html)
- [Firefox 远程控制测试说明](https://firefox-source-docs.mozilla.org/remote/Testing.html)
- [Windows SetParent 与 DPI 行为](https://learn.microsoft.com/en-us/windows/win32/api/winuser/nf-winuser-setparent)
