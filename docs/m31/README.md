# M31 · 浏览器密码交给 WebView2（v0.9.39）

## 决策

站点登录密码不再由山水自己保存、填充和提供密码库页面。每个隧道浏览器的密码保存与自动填充交给 WebView2 内置密码管理器；山水只在自己的“浏览器”页面里提供只读查看入口。

原因：

- 自研填充固定只允许初始 origin，跨域 SSO、iframe、多步登录都覆盖不了；
- WebView2 内置管理器按 origin 保存和填充，行为更接近浏览器；
- 双方都按 WebView2 Profile 隔离，符合“A/B 隧道浏览器毫无关联”的核心约束。

## 实现

- 对持久登录的 WebView2 Profile 设置 `IsPasswordAutosaveEnabled = true`：
  - 在页面导航前、controller 创建后设置；
  - 修正 `ICoreWebView2Profile6` 的 QueryInterface：从 Profile 查询，而不是从 WebView 查询。
- 移除：
  - “密码库”页面、侧栏入口和主密码/凭据 UI；
  - 自研的密码捕获脚本、保存密码条触发、自动填充、标签小锁和站点“允许自动填充”开关。
- 保留：
  - 设置里的“可移植主密码加密”；它保护的是 `profiles.dpapi` 中的隧道/站点配置，不是浏览器登录密码。
  - 旧 `profiles.dpapi` 文件不动；旧凭据不会再出现在 UI 中。
- 新增“浏览器”页面的只读密码视图：
  - 每个隧道浏览器卡片有“密码”按钮；
  - 弹窗按该隧道列出 WebView2 已保存的 `origin / 用户名 / 最后使用`；
  - 密码默认打码，点“显示”按条解密，点“复制”写入剪贴板；
  - 不提供单条编辑、删除、导入，也不提供整库清空按钮。

## 读取方式

- 路径：`data/webview2-browser/hosts/<host hash>/EBWebView/WV2Profile_tunnel-<hash>/Login Data`；
- 使用 Windows 自带的 `winsqlite3.dll` 只读查询，不引入第三方 SQLite 依赖；
- 读取 `Local State` 的 `os_crypt.encrypted_key`，用 DPAPI 解出 AES-256 密钥；
- `password_value` 按 Chromium `v10`（12 字节 nonce + AES-256-GCM 密文/tag）解密；旧式 DPAPI blob 兼容；
- `v20/v21`（应用绑定加密）不猜测，UI 显示“无法解密”，但用户名/来源仍可列出；
- 浏览器运行中数据库被锁时，复制 `Login Data`、`-wal`、`-shm` 到临时目录再读，不改原文件；
- 列表接口不返回密码；只有用户点“显示/复制”时才按条解密，且不写日志。

## 已知边界

- 只能在 WebView2 弹出保存提示并且用户确认后才有数据；
- 关闭即清理（InPrivate）的站点不会保存；
- 同一网站如果发生在别的 origin（如 SSO 跳转），会按实际 origin 单独出现；
- 不同隧道要各自保存一次；
- 单条密码的编辑/删除/导入没有公开 API；如需清空，只能删除该隧道浏览器的 WebView2 数据；
- 旧山水密码库的三条凭据不会自动迁移到内置库；
- 如果未来 WebView2 改为 app-bound 加密，密码显示会降级为不可解密；
- 可移植主密码加密只保护 `profiles.dpapi`；WebView2 保存的密码仍绑定当前 Windows 用户的 DPAPI 密钥，换机器/换 Windows 用户后可能只能列出用户名而无法显示密码。

## 测试

- `internal/browserpasswords`：路径映射、v10 解密、旧 DPAPI 兼容、v20 拒绝、空 Profile；
- `internal/browserhost`：真实 WebView2 中 `IsPasswordAutosaveEnabled` 为 true；
- `go test . ./internal/...`；
- 前端 `npm run build`。
