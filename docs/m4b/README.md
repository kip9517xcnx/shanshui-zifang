# M4-B：WebView2 Tracking Prevention 严格模式

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 启用 WebView2 内置 Tracking Prevention 严格级别，并在管理 UI 显示真实状态 |
| 结论 | **通过** |
| 证据 | [tracking-check.txt](tracking-check.txt) |

---

## 1. 实现

- 每个 Page 创建后通过：
  - `ICoreWebView2_13.GetProfile()`；
  - `ICoreWebView2Profile3.PutPreferredTrackingPreventionLevel(STRICT)`；
  - 回读 `GetPreferredTrackingPreventionLevel()` 并记录到 Host；
- 修复生成绑定中的错误：`GetICoreWebView2Profile3` 之前用 `ICoreWebView2` QueryInterface，已改为 `ICoreWebView2Profile`；
- control `stats` 新增 `trackingLevel`；
- `BrowserStatus` 增加 `trackingLevel`；
- 设置页：
  - 浏览器宿主行显示“追踪防护：严格”；
  - “追踪器拦截”不再显示假的关闭/标准/严格按钮，改为真实状态“严格”。

## 2. 验证

真实 WebView2：

```json
{"id":2,"event":"stats","ok":true,"trackingLevel":3}
```

设置页实际显示：

```text
浏览器宿主
运行中 · PID 53708 · 已阻断 0 个外部请求 · 追踪防护：严格
```

可重复脚本：[tools/check-tracking-prevention.js](../tools/check-tracking-prevention.js)。

## 3. 已知限制

- 使用 WebView2 内置分类，不包含 EasyList/EasyPrivacy 自定义规则。
- Tracking Prevention 只覆盖浏览器识别出的追踪器；同源策略仍会阻断所有跨 origin 子资源。
- 严格级别可能破坏依赖第三方 cookie/嵌入的站点。
- 设置页没有提供级别切换（固定严格，符合当前产品取向）。

## 4. 下一步

- M5 打包/验收；
- 或继续 M4-C：隐私模式/清理策略 UI。
