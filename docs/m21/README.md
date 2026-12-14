# M21：隐私模式与站点权限（v0.9.4）

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.9.4 |
| 结论 | **登录态保留/关闭即清理、按站点权限、WebRTC 站点开关已通过真实 WebView2 与管理端验证** |
| 证据 | [privacy-check.txt](privacy-check.txt) · [all-tests-green.txt](all-tests-green.txt) |

---

## 1. 登录态模式

### 全局默认

- 设置页“默认登录态”接入真实配置：保留登录 / 关闭即清理；
- 站点登录态是三态：**跟随全局 / 保留登录 / 关闭即清理**；
- “跟随全局”的站点在打开时读取当前全局值；新建标签默认“跟随全局”；
- 旧数据没有 `loginMode` 时沿用已保存的 `keepLogin`，不改变现有行为；
- 变更全局值不需要批量改写站点配置。

### 站点级

- `Site.LoginMode` 三态：`inherit` / `persist` / `ephemeral`；
- 保留登录：使用隧道持久 Profile（同一隧道多站点共享 Cookie/登录态）；
- 关闭即清理：使用按站点隔离的 InPrivate Profile，关闭标签后不保留 Cookie；
- `inherit` 在打开时读取全局默认值；
- Profile 键：
  - 持久：`tunnel-<sha1(tunnelID)>`
  - 隐私：`ephemeral-<sha1(tunnelID + siteName)>`
- 变更登录态需要重新打开标签后生效。

---

## 2. 站点权限

- 站点编辑器新增权限勾选：摄像头、麦克风、定位、通知、读取剪贴板；
- 默认全部拒绝；勾选后 `PermissionRequested` 返回 `ALLOW`，否则 `DENY` 并计入阻断统计；
- 权限持久化在加密配置中，运行中保存会同步到已打开标签；
- 其他 WebView2 权限（自动播放、本地字体、MIDI 等）继续拒绝。

### WebRTC

- 站点编辑器增加“允许 WebRTC”开关，默认关闭；
- 关闭时继续注入隐私脚本，阻断 `RTCPeerConnection` / `getUserMedia` / `getDisplayMedia`；
- 开启时不注入该阻断脚本，但仍受摄像头/麦克风权限与站点自身请求约束；
- 开启会暴露本机网络信息，UI 已标注；变更需要重新打开标签。

---

## 3. 验证

### 真实 WebView2

`TestPrivacyProfileAndPermissions`：

- 持久 Profile 设置带 `max-age` 的 Cookie，关闭/重开标签后仍存在；
- InPrivate Profile 设置 Cookie，关闭/重开标签后不存在；
- 允许通知的站点 `Notification.requestPermission()` 返回 `granted`；
- 未授权站点返回 `denied`；
- 权限映射单测：camera/clipboard 允许，microphone 未授权仍拒绝。

### 管理端（隐藏测试模式 + CDP）

- 设置页切换“关闭即清理”，保存后重启仍保持；
- 站点编辑器勾选摄像头、读取剪贴板、WebRTC，取消保留登录；
- 保存、重启后重新打开编辑器，勾选状态与全局默认值均保持。

---

## 4. 边界

- InPrivate 在关闭对应 Profile 的最后控制器后清理；不承诺立即擦除磁盘缓存。
- 未做“权限请求时弹窗”的逐次确认，采用站点预授权；未授权仍是默认拒绝。
- 摄像头/麦克风即使勾选，也需要站点自身调用 `getUserMedia`；没有真实硬件/假设备集成测试。
- 允许 WebRTC 会削弱本机 IP 防护，属于用户显式选择。
- 登录态/WebRTC 变更对已打开标签不即时生效，需要重新打开。
