# M2-D：browserhost 子资源与外部请求拦截

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | WebResourceRequested 子资源拦截；允许站点 origin；拒绝外部 CDN/XHR/WebSocket；统计与原因 |
| 结论 | **通过** |
| 证据 | [go-test.txt](go-test.txt) · [policy-check.txt](policy-check.txt) |

---

## 1. 修复的底层问题

M2-C 的导航策略此前只在纯函数层验证。真实 WebView2 事件中 `GetUri()` 返回 `Invalid pointer`，原因是本地生成的 COM 绑定把 out 参数写成了：

```go
var _uri *uint16
Call(uintptr(unsafe.Pointer(_uri))) // 错误：传了 nil 值
```

修复为：

```go
Call(uintptr(unsafe.Pointer(&_uri))) // 传变量地址
```

涉及：

- `ICoreWebView2NavigationStartingEventArgs.GetUri`
- `ICoreWebView2WebResourceRequest.GetUri`

修复后真实 WebView2 的 `NavigationStarting` 与 `WebResourceRequested` 均可工作。

## 2. 子资源策略

- WebView2 注册过滤：
  - `http://*/*`
  - `https://*/*`
  - `ws://*/*`
  - `wss://*/*`
- 只允许站点初始 origin 的 http/https 子资源；
- `data:` / `blob:` / `about:` 内部资源放行；
- 外部 CDN、图片、XHR、WebSocket 返回 403；
- 顶层 document 交给 M2-C 的 `NavigationStarting`，显示阻断页；
- 统计：
  - `Host.BlockedCount()`
  - `Host.LastBlocked()`
  - control `stats` 命令返回 `blocked/lastTarget/lastReason`。

## 3. 验证

### 单元测试

```text
TestNavigationPolicyResources PASS
TestHostBlockedStats          PASS
TestNavigationPolicyLocalOrigin PASS
TestBlockPageEscapesTarget    PASS
```

### 真实 WebView2 集成检查

[policy-check.txt](policy-check.txt)：

- 本地页面加载同 origin `/same.js` 成功；
- 外部 `https://example.com/remote.js` 被阻断：
  - `blocked=1`
  - `lastReason=子资源不在站点允许的本地 origin 内`
- 顶层 `navigate` 到 `https://example.com/` 被阻断：
  - `blocked=2`
  - `lastTarget=https://example.com/`
- 可重复脚本：[tools/check-browserhost-policy.js](../tools/check-browserhost-policy.js)。

## 4. 已知限制

- `data:`/`blob:` 放行；后续需防止通过 blob 间接加载外部内容。
- 仅支持单 origin；多端口/内网域名白名单未实现。
- 未处理新窗口、下载、权限请求、证书错误。
- 阻断统计尚未显示到管理 UI，只通过 control/stats 和内部计数提供。
- 阻断页只用于顶层导航；子资源被静默 403。
- WebSocket 过滤已注册，但没有单独的 WebSocket 集成用例（策略单测覆盖拒绝）。

## 5. 下一步

- 新窗口/下载/权限/证书错误；
- browserhost 崩溃恢复与窗口关闭回收；
- 管理 UI 显示阻断统计。
