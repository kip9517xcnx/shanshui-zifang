# 山水·子房

山水·子房是一款运行在 Windows 上的便携工具。你可以把 SSH 服务器、SOCKS5 代理和 Tor 节点串成一条网络链路，再为每个浏览器和钱包分别选择访问路径。

例如，两个浏览器可以共用同一条链路，分别登录同一网站的不同账号。它们各自保存 Cookie 和站点数据。钱包可以走另一条链路查询余额和同步交易，转账在本机签名。

## 链路与转发

链路决定一次连接依次经过哪些节点。以 `本机 → SSH A → SOCKS5 B → 网站` 为例，本机连接 A，A 再连接 B，网站看到的出口是 B。首跳可以看到本机的连接来源。

服务器和代理都可以配置入口链。当它们位于第一跳时，程序会先接通入口链，再连接该节点。链路支持 SSH 主机密钥核验、逐跳诊断和断线重连。

启动时，程序会检查后台自动连接的路径。在上面的例子中，如果某个后台会话会从本机直接连接 B，程序会跳过该会话及其自动转发，避免向 B 暴露本机地址。

你还可以通过 SSH 打开远程终端，或将服务器能够访问的内网服务转发到本机端口。

## 独立浏览器

浏览器基于 Mullvad Browser / Gecko 运行。每个实例都有自己的进程、资料目录、本机代理和连接会话。持久站点可以保留登录状态。临时站点的资料在最后一个相关标签关闭后清理。

外部 HTTP 和 HTTPS 请求经绑定的链路发送。链路中断时，对应实例会关闭已有代理连接并阻止新的外部请求。共用链路的浏览器仍可能使用相同的出口 IP，网站也可以通过相同账号关联访问。详见[隐私说明](docs/privacy.md)。

## 本地钱包

钱包支持 Ethereum、Base、BNB Smart Chain（BSC）、Polygon PoS 和 TRON，可管理多个账户、添加自定义 EVM 网络和代币、估算手续费并跟踪交易状态。钱包文件在本机独立加密。余额查询、历史同步和广播已签名交易都使用钱包绑定的链路。节点仍会收到查询所需的公开地址。

本机发起的转账会写入本地数据库。交易记录从本地读取，离线也能搜索和翻页。钱包解锁并连上链路后，两个任务在后台静默同步，按账户和网络分别保存进度。

- **历史回补**从近期开始，逐段查询更早的交易。读完可用的地址索引或覆盖已跟踪资产的历史范围后，程序保存完成标记，重启时跳过已完成的范围。手动重扫只重置当前账户在该网络的历史进度。
- **最新监控**从上次成功处理的位置继续，补齐离线期间的交易，并持续跟踪新的收付款。EVM 网络按已确认的区块高度推进，TRON 按已确认的区块时间推进。

同步时，程序把链上记录与本机已有记录去重合并。同一笔交易中的多次转账会分别保留。BSC 的 Binance-Peg USDT 和 Polygon 的 USDT0 还会按收款地址核对入账。各网络能回查的交易类型取决于节点和索引服务，详见[钱包说明](docs/wallet.md)。

## 从源码构建

以下命令适用于 Windows 10/11 x64。安装 Git、Go 1.26.11 和 Node.js 24 后，在仓库根目录打开 PowerShell 7，依次执行以下命令。首次构建需要访问 Go 模块源和 npm。

### 安装构建工具并编译前端

```powershell
$env:CGO_ENABLED = '0'
$env:GOOS = 'windows'
$env:GOARCH = 'amd64'
$env:GOBIN = Join-Path (Get-Location) '.bin'

New-Item -ItemType Directory -Force -Path .bin, bin | Out-Null
go install github.com/wailsapp/wails/v3/cmd/wails3@v3.1.0

Push-Location frontend
npm.cmd ci
npm.cmd run build
Pop-Location
```

### 生成 Windows 资源并编译主程序

```powershell
& .\tools\stamp-winres-info.ps1
Push-Location build
& ..\.bin\wails3.exe generate syso `
    -arch amd64 `
    -icon windows/icon.ico `
    -manifest windows/wails.exe.manifest `
    -info windows/info.json `
    -out ../wails_windows_amd64.syso
Pop-Location

go build -mod=readonly -tags production -trimpath -buildvcs=auto `
    '-ldflags=-w -s -H windowsgui' `
    -o bin/shanshui.exe .
```

主程序为 `bin/shanshui.exe`，版本取自 `VERSION`。运行需要 Microsoft Edge WebView2 Evergreen Runtime 157 或更高版本。浏览器和 Tor 组件由管理端按需下载并校验，下载使用管理端的网络连接。

### 生成便携包

```powershell
node tools/update-third-party-licenses.mjs bin/shanshui.exe
& .\tools\build-release.ps1 -SkipBuild
```

便携包输出到 `release/shanshui-<版本号>-windows-amd64.zip`。解压到可写目录后运行 `shanshui.exe`。程序在同级 `data/` 目录保存配置、浏览器资料和钱包，在 `runtime/` 目录保存运行组件。配置默认使用当前 Windows 用户的 DPAPI 加密，也可以改用主密码加密以便迁移。

## 许可证

本项目的原创代码、文档和素材允许自由二次开发、商用和闭源分发。分发本项目或衍生作品的源码或二进制文件时，只需在 README、许可证或其他随附说明中保留原仓库地址。

<https://github.com/kip9517xcnx/shanshui-zifang>

详见 [LICENSE](LICENSE)。第三方组件各自遵循其原有许可。
