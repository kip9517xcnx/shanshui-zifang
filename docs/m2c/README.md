# M2-C 第一切片：browserhost 导航策略

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 站点初始 origin 之外的外部跳转 fail-closed；窗口内显示阻断原因 |
| 结论 | **通过** |
| 证据 | [go-test.txt](go-test.txt) |

---

## 1. 导航策略

- browserhost 为每个 Page 建立 `NavigationPolicy`：
  - 从打开站点 URL 推导 canonical origin（scheme + host + port）；
  - 只允许同一 origin 的 http/https 导航；
  - `about:blank` / `data:text/html` 仅用于内部阻断页；
- 其他导航：
  - 在 `NavigationStarting` 事件中 `PutCancel(true)`；
  - 立即 `NavigateToString` 显示阻断页；
  - 阻断页包含目标地址、原因，目标文本做 HTML 转义。

## 2. 为什么是 fail-closed

- 初始 URL 不合法时拒绝打开；
- origin 比较包含端口，`127.0.0.1:18080` 不能跳转到 `127.0.0.1:18081`；
- 外部域名、HTTPS 降级/升级、file、javascript 等全部拒绝；
- 策略不可被页面 JS 关闭。

## 3. 验证

```text
TestNavigationPolicyLocalOrigin PASS
TestBlockPageEscapesTarget      PASS
TestSafeProfileName             PASS
```

覆盖：

- 同 origin 不同路径/查询允许；
- 不同端口拒绝；
- 外部域名拒绝；
- `file:` / `javascript:` 拒绝；
- 阻断页对目标地址做 HTML 转义。

## 4. 已知限制

- 当前拦截的是**顶层导航**；页面子资源（CDN、图片、XHR、WebSocket）尚未过滤，下一步加 `WebResourceRequested`。
- 仅按单 origin 允许；站点需要多端口/内网域名时需扩展策略模型。
- 新窗口/弹出窗口尚未处理。
- 阻断页使用 `NavigateToString`，没有“返回/复制目标”按钮。
- 自动化测试覆盖策略纯函数；真实 WebView2 事件窗口仅在构建/手动验证范围内。

## 5. 下一步

- `WebResourceRequested` 子资源/外部请求拦截；
- 新窗口、下载、权限、证书错误；
- browserhost 崩溃恢复。
