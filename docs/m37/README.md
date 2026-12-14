# M37 · 安全、日志与运维收尾（v0.9.46）

## WebSocket 边界

- 隧道浏览器不再依赖页面级 WebSocket 拦截：WebView2 不把 WebSocket 握手送到 `WebResourceRequested`，实际约束由每隧道 HTTP CONNECT 代理完成。
- 代理是 fail-closed：未知主机、无白名单 token、代理未启动时都不会回退直连。
- 本地-only 浏览器（没有隧道代理）也改为指向 `127.0.0.1:1` 死代理，并保留 `127.0.0.1;localhost` 代理旁路；这样 WebSocket/HTTP 外部直连都被关闭，本地转发仍可用。
- 结论：浏览器域名门负责 HTTP(S) UI 提示；WebSocket 由代理第二道门兜底，不再有绕过隧道的直连路径。

## browserhost 日志

- `browserclient.Options` 新增 `OnLog`，读取 browserhost 子进程 stderr。
- 主进程把子进程日志以 `browserhost[<tunnel>]` 前缀写入 `app.log`，日志页按 `browser` 来源归类。
- browserhost 启动时输出一行 `browserhost: starting data=... visible=...`，便于确认子进程生命周期。

## 配置备份恢复

- 设置页“配置备份”列出 `profiles.dpapi.*.bak`：
  - `.pre-upgrade.bak`
  - `.pre-portable.bak`
  - `.pre-dpapi.bak`
  - `.pre-password-change.bak`
  - `.pre-recovery.bak`
  - `.pre-restore.bak`
- 恢复使用“下次启动生效”：
  - 选择备份后写入 `profiles.dpapi.restore-pending`；
  - 不修改当前运行中的 store；
  - 退出并重新打开山水时，在打开 store 之前应用；
  - 当前配置先备份为 `profiles.dpapi.pre-restore.bak`。
- 恢复的文件可以是 DPAPI 模式或可移植密码模式，启动时仍走原有 `IsPortableFile`/解锁流程。

## 已知边界

- 旧 M30.2 之前按站点创建的 WebView2 Profile 不会自动合并到按隧道 Profile；旧 Cookie/会话可能不可见，但文件不会被删除，也不会导致启动报错。
- 旧山水密码库 `credentials` 仍在 `profiles.dpapi` 中，新 UI 不再展示；没有自动迁移到 WebView2 内置密码库。
- WebSocket 不会出现浏览器内域名授权卡；它属于代理层阻断，失败表现为连接失败。
- favicon、更多标签右键菜单、拖拽动画仍在后续打磨。

## 真机验收清单

- 任务栏：A/B 隧道同时打开时是否分组为两个独立入口，图标颜色/首字正确。
- DPI：125%/150% 下标签、窗口按钮、标题栏文字、弹窗不模糊。
- 多显示器/缩放：移动窗口后重启是否恢复到合理位置。
- 托盘：关闭主窗口到托盘、退出确认、托盘“退出山水”是否正常。
- 浏览器：断线后重试页、恢复连接自动重试、主题切换实时同步、Snap Layouts、标签中键/右键/拖拽。
- 数据：升级后 `.pre-upgrade.bak`、备份列表、下次启动恢复流程。

## 测试

- 新增 `TestApplyPendingProfileRestore` / `TestApplyPendingProfileRestoreWithoutCurrent`：验证恢复排队、当前配置安全备份、无当前配置场景。
- `go test . ./internal/...`、前端构建、Wails 生产构建通过。
