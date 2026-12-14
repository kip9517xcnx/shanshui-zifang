# 隐私说明

本文描述山水链路的实际数据流和验证范围。项目目标是隔离浏览器资料、控制外部访问路径，并在所选链路失效时阻止对应访问。

## 浏览器实例

每个浏览器 ID 对应独立的控制管道、宿主生命周期、Gecko 进程和资料目录。持久站点保留其登录资料，临时站点使用独立临时资料，并按标签生命周期清理。窗口、标签恢复、域名授权和登录状态分别管理。

共用链路的浏览器使用各自的本机代理和连接会话。停止或关闭一个浏览器时，只处理该实例拥有的连接和资料。网站收到的网络出口、登录账号或用户提交的信息仍能形成关联。

实现与回归见 [browser_hosts.go](../internal/desktop/browser_hosts.go)、[browserruntime](../internal/browserruntime/runtime.go)、[独立进程环境](../internal/mullvad/desktop.go) 和 [共用链路验收](../internal/browserclient/standalone_windows_test.go)。

## 外部页面与本机转发

外部 HTTP/HTTPS 页面通过浏览器绑定的 loopback 代理进入所选链路。代理根据浏览器授权和链路状态处理请求，断链时主动关闭已有连接。Gecko 的配置包含强制代理、禁用直接回退、关闭 DoH、DNS 预取和 HTTP/3。

本机转发使用明确允许的本机 origin。Gecko 对回环地址使用本机连接，应用核对允许的 origin。内置本机浏览器和外部浏览器分别应用相应的访问策略。

WebRTC 默认阻止，可按站点授权。授权会增加页面能力，浏览器同时设置 `media.peerconnection.ice.proxy_only`。固定 Mullvad 16.0.4 的受控回归中，站点授权后两次 ICE offer 各观察六秒，没有受控 STUN 直连 UDP、ICE 候选或测试目标的原生解析。UDP 与 DNS 观察均使用独立阳性对照。具体条件与覆盖范围记录在[本次发行审查](security/release-review-2026-12-14.md)。

实现见 [Gecko 配置](../internal/mullvad/session.go)、[代理闸门](../internal/browserproxy/route_gate.go)、[本机访问策略](../internal/browserhost/standalone_navigation.go)。

## 链路参与方

| 参与方 | 可能接触的信息 |
| --- | --- |
| 本机网络与首跳 | 首次连接目标、连接时间、流量特征及本机来源。以域名配置首跳时，本机负责建立到该域名的初始连接。 |
| SSH 节点 | 登录账号、认证过程、接入来源、转发目标及流量时间。最终出口能够接触目标地址，HTTPS 请求内容继续受网站 TLS 保护。 |
| SOCKS5 节点 | 代理请求中的目标地址、认证信息与连接活动。普通 SOCKS5 的协议协商与密码认证需要外层链路提供加密保护。 |
| Tor 网络参与方 | 按其在路径中的位置接触入口或出口侧信息。共同观察时间和流量、登录账号与用户主动提交的信息仍会影响关联能力。 |
| 目标网站 | 出口 IP、访问时间、请求内容、账号、Cookie、页面可读取的浏览器特征及用户提交的数据。 |
| 操作系统与获得相应访问权的本机程序 | 运行中的窗口、进程、文件、剪贴板与已经解锁的数据。 |

混合协议链路需要结合每段实际传输分析可见性。节点数量、不同地址和浏览器数量本身无法证明运营者彼此独立。节点运营关系、路径中的加密层及用户操作共同决定保护范围。

实现见 [chain](../internal/chain)、[路径展开](../internal/route/expand.go)、[链路会话](../internal/route/session.go) 和 [Tor 启动](../internal/torruntime/client.go)。

## 管理端连接

服务器自身的连接、终端、诊断、转发和浏览器分别拥有连接生命周期。服务器自身路径来自其入口链设置。

启动自动连接使用每台服务器保存的入口链。设置了入口链的服务器按完整展开路径连接，Tor 或上游连接失败时由原路径重试。明确保存的自动连接选择保留在加密配置中，直连选择也按该设置执行。

旧配置中缺少自动连接字段的服务器保留默认开启语义。对于这种隐式直连，管理端仍检查其地址是否在已保存链路中处于下游位置，或被配置为经其他入口访问。命中时显示“自动连接受阻”及原因，自动转发也显示对应原因。用户核对入口链并保存自动连接选项后，管理端重新评估尚未启动的任务。未知 SSH 主机密钥需先手动连接并核验。

配置保存、主机密钥确认及全局自动连接开启后，会重新评估尚未启动的服务器和转发。已经启动的会话负责自身的重连，手动停止的任务保留本次运行中的停止状态。转发继承所属服务器的入口链。

旧配置的下游检查按端点地址匹配，覆盖同地址重复条目，部分链路展开失败时也保留已知下游信息。域名别名、同一服务的多个地址、节点运营者关系以及主动选择直连的影响，需要结合部署信息判断。

实现与回归见 [runtime_servers.go](../internal/desktop/runtime_servers.go)、[启动编排](../internal/desktop/app.go) 和 [路径保护回归](../internal/desktop/runtime_servers_test.go)。

## 指纹、时区与页面留白

独立窗口保留 Mullvad 的固定尺寸档位和页面四周留白，以减少网页尺寸的差异。默认使用 UTC。

自选时区会启用 `privacy.fingerprintingProtection` 和 `+AllTargets,-JSDateTimeUTC`，关闭 `privacy.resistFingerprinting`，并为页面的 browsing context 设置时区覆盖。程序会重新挂接尺寸留白。自选时区改变了指纹保护配置，页面、Worker、Canvas 和 WebGL 等全部表面的等价性仍需专项核验。

山水自定义了界面、进程启动与运行环境，现有实测结果按相应入口解释。指纹保护效果也依赖相同配置的用户规模、网站观察面和用户行为。

实现与回归见 [window.js](../internal/mullvad/desktop/window.js)、[窗口与时区验收](../internal/browserhost/standalone_viewport_windows_test.go)。

## 钱包

钱包 RPC、索引和行情请求通过其绑定链路发送。查询和估算可能提交公开账户地址、代币合约、付款人与收款人、金额、调用参数。广播提交已签名交易。链路改变访问来源，业务内容仍会向对应服务提供标识。

钱包解锁并绑定后，会在后台同步账户与网络。历史扫描和最新监控分别保存进度，交易写入本地去重合并。切页和缩到托盘后，已启动的后台同步仍会继续。

“使用系统浏览器查看”会在系统浏览器打开包含交易哈希的区块浏览器网址，该浏览器使用自己的网络和资料。选择山水浏览器时，使用所选浏览器的绑定链路。

实现与回归见 [钱包请求](../internal/wallet/transport.go)、[请求路径测试](../internal/wallet/route_test.go)、[交易查看入口](../frontend/src/wallet/TransactionExplorer.tsx) 和[钱包说明](wallet.md)。

## 下载、更新与本机留存

组件下载由管理端的下载客户端处理，使用管理端的网络环境。下载服务可以接触来源与下载时间。固定版本、SHA-256 与安装前核验用于检查下载及安装内容，兼容内核升级由用户确认。

默认配置使用当前 Windows 用户的 DPAPI，可选主密码可移植加密。标签快照使用 DPAPI。持久浏览器资料遵循 Gecko 自身的存储方式。钱包位于独立加密文件中。助记词、明文密码 CSV、手动导出文件和剪贴板具有各自的留存范围。

日志已覆盖密码、Token、URL 查询与片段、私钥块的脱敏，同时保留浏览器标识、进程、端口、目录和部分连接状态等诊断元数据。

实现见 [组件管理](../internal/component/manager.go)、[内核完整性](../internal/mullvadruntime/integrity.go)、[配置存储](../internal/profile/store.go)、[标签快照](../internal/browsersession/store.go) 和 [日志导出](../internal/desktop/logs_export.go)。

## 验证范围

验收按源码检查、本地模拟网络、真实 Gecko 和公网环境分别记录。每项结论只覆盖报告列明的版本、配置和测试条件。完整 Windows 多网卡 DNS / UDP 抓包、更多真实 SSH / SOCKS5 / Tor 组合，以及自选时区的完整指纹核验仍在待完成范围内。

最新结果见[发行前审查](security/release-review-2026-12-14.md)。
