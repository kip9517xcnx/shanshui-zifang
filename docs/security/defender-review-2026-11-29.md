# 山水 Defender 告警核查 · 2026-11-29

本文记录上述日期的历史构建核查与处置。检测标识、事件记录号、精确时间、环境版本、构建摘要和内部快照编号已脱敏，完整明细见内部记录。

**结论：保留隔离，暂停分发。** 检查的业务源码中没有发现记录日常键入文本或将浏览器密码发送到外部服务器的路径；主要第三方构建输入也有独立的摘要对照。但上述结果不能判定被隔离的 EXE 是误报，也不能证明电脑已感染或凭据已泄露。

## 能证明什么

- 当日，项目 `bin/shanshui.exe` 两次被实时保护识别为 `Trojan:Win32/Bearfoos.A!ml`（严重）。检测事件类型为 1116，处置事件类型为 1117，动作为隔离，错误码为 0。检测标识、精确时间、引擎和安全情报版本见内部记录。此前相同文件路径已报警，不代表两次样本字节相同；不能把原因归结于新动效。
- **样本边界**：项目成品已不在 `bin`。发布时记录的 SHA-256 及参考源码提交见内部记录。本次限定路径和告警时间窗口内没有找到对应的 1120 文件哈希事件；没有取出样本，不能独立重算隔离件的哈希或验签。没有对应用做动态恶意行为鉴定或对整台主机取证。

## 独立对照的构建输入

| 项目 | 核查方法 | 结果 |
| --- | --- | --- |
| 7-Zip 26.06 x64 | 从 `ip7z/7zip` 官方发布 API 取得安装包 SHA-256，与项目缓存安装包核对后用系统已安装的归档工具静态解开，并逐个比较将被 Go 嵌入的文件。 | `7z.exe`、`7z.dll` **2/2** 相同，摘要值见内部记录。 |
| Mullvad Browser 16.0.3 x64 | `mullvad/mullvad-browser` 官方发布记录、项目 `release.json` 与缓存安装包实测的 SHA-256 一致，具体摘要值见内部记录。按大小写提取安装包的 `Browser\` 树；包中另有 `browser\` 路径，不能在 Windows 上混合提取作为基准。 | 项目 `bin/runtime/mullvad/Browser` 的 **178/178** 个官方文件 SHA-256 相同，包括主程序、`nss3.dll`、`xul.dll`、两份 `omni.ja` 和三个 `.xpi`。额外四个文件是两份 PDF、两份 PNG，均与官方包中另一位置的对应文件相同。未读取用户浏览器资料目录。 |
| Go | 在不下载依赖、不编译程序的情况下运行 `go mod verify`，再对照 Windows `production` 主程序依赖、缓存 ziphash、仓库 `go.sum` 和 `sum.golang.org` 的公开记录。 | 模块缓存校验通过；**8/8** 个实际外部模块的摘要相同。Go 工具版本和本地 Wails 生成器的构建元数据已查看，不等于独立验证了编译器或所有构建工具。 |
| 前端 | 把锁文件中 **65** 个公开包的完整性值与 npm 官方版本元数据对照；对当前安装的 **34** 个包，验证缓存 tar 的 SHA-512，再把其中普通文件与 `node_modules` 对照。未运行 npm 安装脚本或打包器。 | **65/65** 摘要相同，**1,789/1,789** 个包内普通文件相同；在上述包目录内未查到额外文件（嵌套包独立统计）。此结果不等于验证了整个打包产物。 |

**构建可追溯性有缺口**：当次在含未提交终端、路由等工作的目录构建；例如 `main.go` 调用未跟踪的 `terminal_window.go`。Go 同时嵌入未纳入 Git 的 `frontend/dist`，当前其中包含终端模块。不能只检出当时的参考提交就把它当作原 EXE 的全部输入；依赖哈希也不是对最终二进制的证明。

## 行为与代码问题

1. **快捷键**（`internal/browserhost/mullvad.go:615–656`）：安装桌面范围的低级键盘钩子，在回调中核对前台山水窗口、活动内核页和地址栏编辑状态，只把匹配的快捷键变为宿主命令，其余交给下一钩子。此路径没有普通键入文本的收集、落盘或外发。这个 API 权限较宽，但不能据此认定它是 Defender 的命中点。
2. **密码明文的接收范围过大（优先修）**：`browser_passwords.go:117` 定位本软件选定浏览器的持久资料；`internal/browserpasswords/firefox_windows.go:105–147` 中列清单解密用户名，显示/复制指定条目才解密密码。问题在 `main.go:435–469`：后端未核对请求是否来自已解锁的管理主窗口，解密后的密码通过应用级事件返回。Wails v3.1.0 默认桌面 IPC 将该事件分发给应用的打开窗口，不只是发起操作的窗口。前端收到后再筛选不能替代后端控制。这是**本地应用内的明文暴露面，不是发现互联网外传**。建议在后端验证请求来源、解锁状态和所选浏览器，仅向请求窗口返回该条结果。未操作真实密码或复现滥用。
3. **已安装内核的可信性（优先修）**：下载时单连接和多连接都检查固定 SHA-256；但 `internal/mullvadruntime/runtime.go:54–89` 的就绪判定仅看几个文件是否存在且非空，以及 `application.ini` 的版本、构建号，不认证已安装代码内容。随后密码功能会加载其中的 `nss3.dll`。建议对官方固定版本的关键可执行文件/库建立可信摘要，并在运行或加载敏感组件前核验。**本次实际核验并未发现这些文件被替换。**

## 处理建议与外部依据

先保持原告警和隔离不变；把预期交付的源代码、锁文件和构建步骤固定到干净版本，在独立可信的构建环境复核。修复以上权限/完整性问题不是为了绕过检测。要判定原样本是否误报，可在用户明确授权后按微软软件开发者渠道提交程序样本；不提交配置、密码或浏览器资料。本次仅获取公开发布信息、核对本机源文件与官方安装包，未运行或恢复报毒程序、未改变安全设置、未向外上传样本、哈希或个人数据。

官方参考：Microsoft Security Intelligence 的 `Trojan:Win32/Bearfoos.A!ml` 条目（未提供具体检测技术细节），Microsoft Learn 的 Defender 事件 1116、1117、1120，GitHub Releases `ip7z/7zip@26.06` 与 `mullvad/mullvad-browser@16.0.3`，Wails v3.1.0 的 `v3/pkg/application/transport_event_ipc.go`（源码提交 `4b454e443f6f11ccb64679c5c3d3f3bf5e6fb440`），Go Modules Reference 与 npm 锁文件完整性文档。

原始校验清单与核查时展开的官方参考文件保存在内部记录中。`canonical-browser-hashes.json` 是区分大小写的最终对照。该目录不含被隔离的山水程序。

## 2026-11-29 修复与复验

本地修复已形成独立提交。Windows x64 候选位于 `bin/shanshui.exe`，程序版本为 0.15.16。包含本地已有终端和界面工作的实际构建输入存于内部 Git 快照，含前端生产文件与 Windows 资源。从该快照重新编译，两次 EXE 的 SHA-256 相同。源码提交、快照编号和摘要值见内部记录，构建参数及工具版本记录于 `bin/shanshui.build.json`。

- 用一次性加密配置在隔离桌面打开管理窗口和 SSH 终端。锁定时密码请求被拒绝。解锁后，管理窗口能列出、显示和隐藏该浏览器的测试凭据，终端发起请求会被拒绝，旁听时收到的密码事件为零。切换浏览器后不可读取原条目。复制操作用测试接收器核对了明文，系统剪贴板未参与。两个应用日志均未出现测试用户名、站点密码和主密码。
- 官方 Mullvad 16.0.3 x64 安装包通过固定摘要、真实解包及 178 个文件校验。相同长度的篡改、额外动态库、缺件、使用中改写或替换，以及损坏的暂存安装均被拒绝。安装失败后原组件可用。NSS 的库在加载前单独核验，真实浏览器原生保存、更新和读取密码均通过。
- 前端类型检查与生产构建通过。真实内核用例还验证了网页跳转、弹窗、持久和临时资料、标签恢复。全套 Go 测试中，两条既有起始页断言要求 HTML 无脚本，在修复前的基线提交上也可复现。浏览器宿主包整包运行达到 250 秒上限，当时执行的标签快照及恢复提示用例随后单独验证通过。
- 本机 Microsoft Defender 对新 EXE 的单文件扫描返回未发现威胁，所用安全情报版本见内部记录。原隔离样本的告警原因仍未确定。

项目内复验记录位于 `tmp/security-repair/`。其中 `management-native.log` 记录双窗口实测，`browserhost-final.log` 记录真实内核与恢复提示用例，`defender-scan.txt` 记录新成品的扫描结果。

## 后续再次告警

当日后续核查中，Defender 先后隔离了用户安装目录的 `<application>\shanshui.exe` 与项目审查目录的 `bin/review/shanshui.exe`。两处的检测名称均为 `Trojan:Win32/Bearfoos.A!ml`。项目副本的处置事件类型是 1117，结果为 `0x00000000`。精确时间、事件记录号、引擎和安全情报版本见内部记录。

审查版构建清单保存了源码提交、实际构建输入快照和发布 SHA-256，具体值见内部记录。此次两份隔离件的哈希均待确认。两份项目内 Mullvad 16.0.3 组件各有 178 个文件与固定清单一致。Go 模块缓存校验通过。

源码审查发现，嵌入式浏览器此前为网页快捷键安装了桌面级低级键盘钩子。修订后，由获得焦点的 Gecko 浏览器窗口接收受信任的快捷键，只向宿主转发匹配的命令。普通文本输入和宿主的新建标签、聚焦地址栏均已在隔离测试页验证。Defender 事件没有标出触发检测的具体代码，判定原因有待微软样本分析。

开发者送检时可附上上述构建摘要、检测名、引擎及安全情报版本，说明原版使用低级键盘钩子的范围和新版修改。隔离样本的送审状态为待提交。[Microsoft Security Intelligence 文件分析入口](https://www.microsoft.com/en-us/wdsi/filesubmission)

## 使用目录再次被隔离

当日，一份项目内构建在 Defender 单文件扫描中返回 `found no threats`。随后，实时保护将使用目录的 `<application>\shanshui.exe` 标记为 `Behavior:Win32/DefenseEvasion.A!ml` 并成功隔离。此前一轮的检测名为 `Trojan:Win32/Bearfoos.A!ml`。两轮使用相同安全情报版本，具体版本、源码提交和时间见内部记录。

本轮检测与处置事件类型分别是 1116 和 1117，事件记录号、检测标识与威胁标识见内部记录。Defender 将类别记为“可疑行为”，严重性记为“严重”，相关进程字段为 `C:\Windows\explorer.exe`。这些字段不足以定位到程序中的具体操作。扫描至隔离的时间段内，Defender 操作日志中未见实时保护关闭、配置更改或篡改防护拦截事件。

项目构建的 SHA-256 见内部记录。本轮告警未附使用目录副本的哈希，所查时间段也未发现对应的 1120 文件哈希事件。这次核查确认了隔离顺序和路径，两个目录中样本的字节一致性仍待确认。**建议暂停使用及分发这个构建，保留隔离，向微软申请技术判定。**

## 两个目录均出现同名告警

| 路径 | 实时检测 | 隔离结果 | 检测名 |
| --- | --- | --- | --- |
| `<application>\shanshui.exe` | 当轮两次 | 成功 | `Behavior:Win32/DefenseEvasion.A!ml` |
| `<project>\bin\review\shanshui.exe` | 当轮一次 | 成功 | `Behavior:Win32/DefenseEvasion.A!ml` |

使用目录的两次检测与项目目录的一次检测均记录隔离成功。本轮出现的三个 1117 事件结果均为 `0x00000000`。检测标识、事件记录号及精确时间见内部记录。

该轮核查中，核查人员用 PowerShell 读取项目发布路径以计算 SHA-256，操作受到实时保护拦截。此次核查未启动该程序。随后 Defender 记录隔离完成，并确认项目发布路径上的 EXE 已不存在。发布清单和此前单文件扫描回执仍可核对；表中两处的本轮告警均未提供隔离样本哈希。具体触发条件和误报与否有待微软判定。

项目内事件明细见内部记录。两处的隔离记录均应保留；该构建暂停交付，微软送审仍待授权。

### 本轮告警的原因判断

项目发布路径在该轮核查中的已知操作是读取文件计算哈希。Defender 的 1116 记录与同一时间、同一文件、同一 PowerShell 进程吻合，随后 1117 记为隔离成功。该威胁的四个检测实例在查询时均为实时保护检测（来源 3）、阻止执行（执行状态 1）、已隔离（威胁状态 3）。该威胁的汇总 `DidThreatExecute` 为 `False`。这些字段仅描述本轮 `DefenseEvasion` 检测。可确认在文件访问环节就能复现拦截；首次分类所依据的行为、文件特征或代码位置仍未知。

此前两次构建记录给出相同 SHA-256。将实际编译目录逐文件与交付时记录的 Git 输入快照对照，944 个文件共 13,585,334 字节全部匹配，无额外文件，快照编号见内部记录。该快照的 Go 模块缓存校验通过。发布源码已移除旧版桌面级键盘钩子，这一项改动未消除告警。从单文件扫描到本轮隔离完成的 Defender 操作日志中也未发现保护关闭、配置更动或篡改保护拦截记录。构建一致性不能代替恶意软件判定。

当前账户可读的记录没有将规则命中关联到具体函数，Defender 支持日志目录返回访问被拒绝。开发者门户可用哈希查询已有结果，正式文件复核表单要求提供样本。该构建保留隔离，待样本获得微软判定。[检测状态字段](https://learn.microsoft.com/en-us/previous-versions/windows/desktop/defender/msft-mpthreatdetection) · [行为类别命名](https://learn.microsoft.com/en-us/defender-endpoint/client-behavioral-blocking) · [开发者样本复核](https://www.microsoft.com/en-us/wdsi/filesubmission)

### 微软开发者送检说明模板

Shanshui is a Windows desktop SSH client with an embedded browser. Please review the following Defender detections for our Windows desktop application. On November 29, 2026, a custom scan of the project build reported no threats. Subsequent real-time protection detected `Behavior:Win32/DefenseEvasion.A!ml` for `shanshui.exe` in a separate installation directory, and quarantine succeeded. The quarantined samples’ SHA-256 values remain unconfirmed. Detailed detection identifiers, timestamps, environment versions and the project build manifest are retained in internal records for an authorized submission. Please advise how to correlate the quarantined samples with the corresponding project build and what remediation you recommend.
The same behavior classification recurred in the installation directory. Defender also quarantined the project executable when PowerShell attempted to read it for hashing. The build manifest contains the delivery checksum. Please advise which sample and diagnostic materials are required for a formal review.

## 使用目录再次触发 Bearfoos 检测

当日稍后，Microsoft Defender 实时保护在 `<application>\shanshui.exe` 上记录 `Trojan:Win32/Bearfoos.A!ml`，两条 1117 事件均记录隔离成功。同一使用路径在浏览器诊断版本构建前已有相同检测名。精确时间、引擎和安全情报版本见内部记录。

| 检测实例 | 1116 检测 | 1117 隔离 |
| --- | --- | --- |
| 实例 A | 已记录 | 成功 |
| 实例 B | 已记录 | 成功 |

一条事件的进程字段是使用目录里的山水，执行状态为“正在执行”。部分记录的进程字段是 Windows 输入面板 `TabTip.exe`。这些字段不足以定位触发检测的函数。两条隔离记录均未给出样本哈希，当晚相邻时间窗口也未找到该路径的 1120 哈希事件。项目清单中的 SHA-256 对应当晚的项目构建，摘要与源码提交见内部记录，与使用目录隔离件的对应关系仍待确认。保留隔离，暂停该构建的试用与分发。

### Go 工具链发布包对照

该次构建清单记录使用 `go1.26.4 windows/amd64`。核查时从 Go 官网取得同版本 Windows x64 ZIP，校验其官方 SHA-256（具体值见内部记录），随后逐文件比较安装目录与 ZIP 中的 `bin`、`pkg/tool/windows_amd64`、`pkg/include` 和 `src`。两个命令文件、八个工具程序、五个头文件和 11,474 个源码树文件均匹配。上述目录共检查 11,489 个文件，未见缺失或额外文件。核查对象是当前安装的 Go 工具链。隔离件哈希及其触发检测的具体原因仍待确认。[Go 官方发行包与校验值](https://go.dev/dl/#go1.26.4)
