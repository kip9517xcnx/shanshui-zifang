# Mullvad 内核与指纹网站后台验收

验收日期为 2026 年 11 月 28 日，时区为 Asia/Shanghai。

## 结果

山水的 Mullvad 网站适配已经实际运行 Gecko。BrowserLeaks 和 CreepJS 读取到的浏览器特征、原生应用身份及隐私扩展状态一致。

本轮在独立不可见 Windows 桌面运行，使用系统临时目录中的隔离资料。测试通过本机临时 HTTP CONNECT 代理访问检测网站，出口采用当前机器网络。

## 实际访问的检测页面

| 检测页面 | 验收内容 | 结果 |
|---|---|---|
| BrowserLeaks JavaScript | UA、时区、CPU 核数、语言与屏幕数据 | 已取得结果 |
| BrowserLeaks Canvas | Canvas 支持、页面签名和重复读取 | 已取得结果 |
| BrowserLeaks WebGL | 图形供应商、渲染器和图形报告 | 已取得结果 |
| BrowserLeaks WebRTC | WebRTC API 与 IP 泄漏测试 | 显示 No Leak |
| CreepJS | Gecko 引擎、Worker、一致性与自动化识别 | 已取得结果 |

## 两套内核的本机对照

| 项目 | Mullvad | WebView2 |
|---|---|---|
| 网页读取的内核 | Gecko，Firefox 153 | Chromium，Edge/WebView2 158 |
| 原生应用身份 | MullvadBrowser，Vendor 为 Mullvad，应用版本 153.8.0 | 由 WebView2 Runtime 渲染 |
| 时区 | Atlantic/Reykjavik，偏移 0 | Asia/Shanghai，偏移 -480 |
| CPU 核数 | 页面和 Worker 均为 4 | 页面为 12，Worker 为 36 |
| 图形信息 | 页面和 Worker 均显示 Mozilla | 页面显示定制的 Intel 信息，Worker 读到本机 NVIDIA 信息 |
| Canvas 重复读取 | 同一 Canvas 的重复读取值发生变化 | 本次自定义探针重复读取值相同 |
| WebRTC 默认构造 | 抛出 NotAllowedError | 抛出 NotAllowedError |
| 自动化标记 | navigator.webdriver 为 true | navigator.webdriver 为 false |
| 隐私扩展 | uBlock Origin、NoScript、Mullvad Browser Extension 均启用 | 使用现有 WebView2 注入逻辑 |

新内核的 privacy.resistFingerprinting 和 Letterboxing 均处于启用状态，network.proxy.failover_direct 为 false。CreepJS 的 Worker 读取到的 UA、CPU 核数和时区与页面一致。

本轮 Canvas 探针对同一画布两次读取的摘要为 `acb0f019` 和 `3d655391`，重新绘制同样内容后的摘要为 `aac5f1a8`。探针使用 FNV-1a 摘要记录变化。

## 功能回归

- 首次连接等待和网页请求启动顺序。
- POST fetch、前进后退、SPA 地址和标题同步。
- 未知域名的一次允许、永久允许和拒绝，以及未知 POST 阻断。
- 自动弹窗阻断、用户手势弹窗转标签，以及自动下载拦截策略。
- 摄像头权限映射、密码保存确认、加密密码读取与解密。
- 持久 Cookie 和 localStorage、临时资料隔离、临时标签关闭后的清理。
- 上次最后地址的标签快照、手动关闭标签移出快照、恢复询问的记住选项、等待链路就绪后恢复。
- 代理实际关闭后显示连接中断页，错误页只响应当前导航的有效网络失败。
- 实际编译产物的后台启动、本地页面请求，以及强制结束宿主后的浏览器进程回收。

全量 Go 回归与前端生产构建通过，现有浏览器快捷键测试单独连续复测两次通过。

## 本轮修正

补订阅 WebDriver BiDi 的 network.fetchError，将当前顶层请求的网络失败接入原有连接中断页。错误处理依据目标地址过滤旧请求，并跳过 NS_BINDING_ABORTED。

检测页面的完成条件使用已经生成的检测结果元素。外部子资源可能延迟页面 load 事件，检测结果就绪后即可完成对应项目的验证。

## 仍可被网站识别的特征

CreepJS 能读取 webdriver 自动化标记，并识别 Canvas 像素修改。BrowserLeaks 的 Canvas 页面仍会给出唯一性统计，本轮同时保存了重复读取发生变化的证据。

本轮实际网络出口为本机测试代理。真实 SSH 和 Tor 出口、多显示器与真实输入法候选窗、完整 DNS 与网络泄漏审计继续列入后续验收。

## 验收入口

`internal/browserhost/mullvad_fingerprint_test.go` 提供 TestBrowserFingerprintSites。设置 SHANSHUI_FINGERPRINT_REPORT 后才会访问外部检测站点，SHANSHUI_FINGERPRINT_ENGINE 选择 mullvad 或 webview2，默认全量回归跳过外网检测。

`internal/browserhost/mullvad_integration_test.go` 提供隔离资料与本地网页的功能回归。

本机原始结果、页面截图和运行日志保存在 `tmp/mullvad-fingerprint`。

## 临时资料

测试进程已退出。两份产品测试资料保留在系统临时目录，自动审批以 blocked by policy 拦截了本轮递归清理命令。对应目录名为 shanshui-product-fingerprint-a773ab935f0647b5b418498c3f2ab54c 和 shanshui-product-fingerprint-3e1a2081878e4825a1456fcf1f6a890b。
