# M7：每个隧道一个浏览器身份

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.6.0 |
| 结论 | **通过（browserhost 真实 WebView2 自测）** |
| 证据 | [identity-check.txt](identity-check.txt) · [browserhost-selftest.json](browserhost-selftest.json) |

---

## 1. 改动前

```text
WebView2 ProfileName = safeProfileName(siteName)
```

每个站点一个 Profile。同一条隧道下的两个站点互不共享登录态，不符合“每个隧道启动的浏览器算一个用户”的要求。

## 2. 改动后

```text
WebView2 ProfileName = sha1("tunnel:" + tunnelID)
```

- 同一隧道下的多个站点共享同一个 WebView2 Profile / Cookie / 登录态；
- 不同隧道之间 Profile 完全隔离；
- 窗口标题仍然显示站点名；
- 没有站点 ID 的演示入口保留旧的按站点 Profile 行为。

调用链：

```text
site.TunnelID
  -> OpenBrowserRequest.TunnelID
  -> browserclient.Host.OpenIdentity(site, tunnelID, url)
  -> browserhost control "open" {site, identity, url}
  -> Host.OpenIdentity
  -> profileKey(site, identity) = "tunnel-<hash>"
```

## 3. 真实 WebView2 自测

`browserhost-spike` 自测新增：

```text
same tunnel shares cookie                 PASS
same tunnel does not see other tunnel cookie PASS
different tunnel isolation                PASS
three controllers/windows created         PASS
```

完整结果见 [browserhost-selftest.json](browserhost-selftest.json)。

## 4. 测试

- `TestProfileKeyTunnelIdentity` PASS；
- 现有 `TestSafeProfileName` 保留，验证无 identity 时仍按站点隔离；
- `browserhost-spike` 自测 PASS。

## 5. M7.1：同名站点 page key 修复

browserhost control 和 `browserSites` 的 key 从：

```text
siteName
```

改为：

```text
PageKey(siteName, tunnelID) = tunnelID + 0x1f + siteName
```

- 两个隧道打开同名站点不会互相覆盖；
- `browser:site-closed` 同时返回展示用站点名和 `pageKey`；
- 旧的无站点 ID 入口保持原 key。

证据：[page-key-check.txt](page-key-check.txt)

## 6. 已知限制

- 旧版本按站点名生成的 Profile 不会自动迁移为隧道 Profile；升级后第一次打开站点可能需要重新登录一次。
- `browserSites`/browserhost control 的站点 map 仍以站点名为 key；两个不同隧道下**同名站点**同时打开存在 key 冲突风险，后续可改为包含隧道 ID 的 page key。
  - 已在 M7.1 修复：改为 `browserprotocol.PageKey(site, tunnelID)`。
- 尚未做应用级 UI 的“同隧道两站点登录态共享”自动化验收；目前是 browserhost 层真实 WebView2 自测。
- 隧道 ID 必须稳定；当前 profile 由保存的隧道 UUID 生成。
