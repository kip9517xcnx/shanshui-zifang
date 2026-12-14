# M2-B：站点持久化与隧道绑定

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 站点写入 DPAPI 加密 store；绑定已有隧道；前端真实列表/新建/编辑/删除；打开前校验隧道已连接 |
| 结论 | **通过** |
| 证据 | [go-test.txt](go-test.txt) · [ui-check.txt](ui-check.txt) |

---

## 1. 站点存储

`internal/profile` 新增：

- `Site{ id, name, tunnelId, url, keepLogin }`；
- `Store.Sites/PutSite/DeleteSite`；
- 与 profile/known_hosts 共用 `<data>/profiles.dpapi`，整文件 DPAPI 加密；
- 站点名称、URL 等不出现明文。

## 2. Wails 事件

| 事件 | 方向 |
|---|---|
| `site:list-request` | 前端 → 后端 |
| `site:list` | 后端 → 前端 |
| `site:save` | 前端 → 后端 |
| `site:delete` | 前端 → 后端 |
| `site:error` | 后端 → 前端 |

后端校验：

- 名称/隧道/URL 必填；
- URL 必须 http/https 且 host 为 `127.0.0.1`/`localhost`；
- 绑定隧道必须存在；
- 站点 ID 由后端生成。

## 3. 前端站点页

- 启动时请求真实站点列表，替换 mock；
- 新建/编辑站点弹窗：名称、绑定隧道下拉、本地地址、保留登录态；
- 删除站点；
- 打开站点时传 `siteId`；
- 后端打开前检查绑定隧道状态：
  - 未连接 → `site:error` Toast，不启动 browserhost；
  - 已连接 → browserhost 子进程打开窗口。

## 4. 验证

- `TestStoreRoundTripEncrypted`：站点写入加密文件、重启读取、无明文。
- Wails test mode + CDP：
  1. 向导创建隧道“M2B 隧道”；
  2. 站点页创建“M2B 内部系统”，绑定该隧道；
  3. 重启应用后站点仍在；
  4. 隧道未连接时打开站点，Toast 显示“绑定的隧道未连接，请先启动隧道”，未启动 browserhost。

## 5. 已知限制

- 站点状态使用隧道连接状态近似，不代表 browserhost 窗口真实状态。
- browserhost Profile 目前按站点名哈希；尚未按隧道共享 Profile。
- 尚未做导航白名单/外部请求拦截/权限/下载/弹窗/证书错误。
- URL 目前只允许本地映射地址；内网域名模式未实现。
- 删除站点不清理对应 browserhost profile。
- 新建站点要求先保存至少一个隧道；mock 隧道 ID 无法保存。

## 6. 下一步

- 导航白名单 + 外部请求拦截；
- 权限/下载/弹窗/证书错误；
- browserhost 窗口关闭/崩溃恢复与 Profile 生命周期。
