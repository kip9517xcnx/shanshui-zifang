# M46 · 浏览器地址栏与真实页面标题

| 项目 | 内容 |
| --- | --- |
| 版本 | v0.15.0（补丁 v0.15.1/v0.15.2） |
| 目标 | 浏览器窗口显示真实页面标题；工具条增加可输入的地址栏；域名拦截规则不变 |
| 结论 | 标签与窗口标题跟随 `document.title`；工具条“标签标题 → 地址栏 → 状态芯片”；地址栏只接受 http(s) 地址，输入的任何目标都走既有白名单/提示/代理规则 |

---

## 1. 标题

- 每个标签注册 WebView2 `DocumentTitleChanged`，并在 `NavigationCompleted` 兜底读取 `GetDocumentTitle`。
- 标签标签页显示真实页面标题；标题为空时回退到站点名（起始页为“起始页”）。
- 顶栏品牌区固定显示 `山水 · <浏览器名>`，不随页面标题变化；原生窗口标题（任务栏/Alt+Tab）与标签页显示当前页标题。
- 切换标签、页面动态改标题都会同步刷新；非活动标签只更新标签文字。
- 起始页 HTML 增加 `<title>起始页</title>`。

### COM 修复

`internal/webview2/com/ICoreWebView2.go` 的 `GetDocumentTitle` 与 `GetSource` 原先把空的 `*uint16` 传给 COM，返回 `E_POINTER`（“Invalid pointer”），导致标题拿不到、`Source()` 一直为空。两处改为传 `&_title`/`&_uri` 输出指针。

---

## 2. 地址栏

布局（工具条 40px，从左到右）：

```text
[后退 前进 刷新 关闭标签 复制 新标签] [当前标签标题] [地址栏] [链路状态芯片]
```

- 未编辑时显示当前标签 URL；起始页显示占位“输入网址”。
- 点击地址栏进入编辑：原生 Win32 `EDIT` 子控件覆盖地址栏内部，自动全选，支持输入、粘贴、IME、选择与右键菜单。
- `Enter` 导航，`Esc` 取消；无效地址保持编辑状态并把文字变红。
- 失焦、切换标签、关闭窗口会退出编辑，不改变当前页面。
- 明暗主题、DPI 缩放、窗口尺寸变化都会重新定位与重绘。

### 输入规则

- 只接受 `http://` / `https://` 地址，不提供搜索引擎/建议/自动补全。
- 无协议时补全：本机/回环/链路本地地址用 `http://`，其他用 `https://`。
- 明确拒绝 `javascript:`、`data:`、`file:`、`vbscript:`、`about:` 与含空白的输入。

### 拦截规则不变

- 普通标签输入地址：`page.Navigate` 触发既有 `NavigationStarting`，白名单、未知域名提示、POST 阻断、代理 fail-closed 全部照旧。
- 起始页输入地址：打开新标签，但用 `http://home.shanshui.invalid/` 作为策略初始 origin，再导航到输入地址；输入的外部域名仍会弹“拒绝/允许一次/永久允许”或被阻断，不会因为“标签初始地址”而绕过白名单。
- 本机转发 origin、白名单 host、关闭白名单的浏览器行为与之前一致。

---

## 3. 验证

```text
单元测试                          TestNormalizeAddressInput / TestTabDisplayTitle / TestAddressEditControlLifecycle
真实 WebView2                     TestTunnelTabShowsDocumentTitle（标题 + 原生窗口标题 + 地址栏导航）
真实 WebView2                     TestTypedAddressOnHomeTabUsesPrompt（起始页输入外部域名仍进入提示流程）
非 browserhost 全量              19 个包通过（.cache/m46-nonbh.txt）
Chrome 预览                       light/dark/125%/overflow 布局检查通过
```

- browserhost 的真实 WebView2 用例在本机连续跑整包时仍偶发 `0xc0000005`（`pumpOnce`/`DispatchMessage`，既有环境问题）；上述用例单独运行通过。
- 生产构建：`bin\shanshui.exe` 0.15.0，版本资源同步。

---

## 4. 未做 / 后续

- `Ctrl+L`/`Alt+D` 聚焦地址栏、搜索建议、历史自动补全：未做，当前点击地址栏即可。
- 固定标签、拖拽惯性/淡出动画、浏览器/转发卡片倒计时仍为后续项。
- 关闭白名单后的权限来源收紧、`alert/confirm/prompt` 放行策略仍待产品确认。

---

## 5. v0.15.1 补丁：标题/地址栏跟随与空白标签页

1. **标签标题随页面动态变化**：`DocumentTitleChanged` 已覆盖；补充 `document.title` 运行时修改的回归测试。
2. **地址栏随页面 URL 变化**：注册 `SourceChanged`，覆盖重定向与 `history.pushState`/`replaceState` 等同文档跳转；`notifyState` 读取修正后的 `GetSource`。
3. **去掉工具条标签文字**：地址栏从工具按钮后开始，一直延伸到链路状态芯片；标签标题只保留在标签栏。
4. **空白标签页**：`+` 按钮创建空白标签（不再切回起始页），自动聚焦地址栏；输入地址后在该标签内导航。空白页没有初始文档，避免与 `NavigateToString` 的加载竞态；新增 `PageOptions.SkipInitialNavigate`。空白标签的策略 origin 仍是 `http://home.shanshui.invalid/`，输入外部域名仍走白名单/提示。
   - 空白标签 URL 为空时不进入崩溃恢复快照；一旦导航到真实地址，变成普通标签。

验证：动态标题、pushState 地址跟随、空白标签导航、代理地址导航真实 WebView2 用例单独运行通过；19 个非 browserhost 包通过（`.cache/m46-1-nonbh.txt`）；`bin\shanshui.exe` 0.15.1。

---

## 6. v0.15.2 补丁：品牌区不跟随页面标题

品牌区是应用/浏览器身份，不应随标签页标题变化。v0.15.2 起：

- 顶栏品牌固定为「山水 · 浏览器名」，宽度稳定，不随页面标题抖动。
- 标签页与原生窗口标题（任务栏/Alt+Tab）继续跟随 `document.title`。
- 新增回归断言：活动标签有页面标题时，`brandLabel()` 仍返回浏览器名。

---

## 7. v0.15.3 补丁：断开提示、主窗口抖动与 tooltip

- **浏览器断开不再替换页面**：通过注入的角落通知（右下角 fixed 通知）显示「链路已断开，正在重连…」，页面内容保持；重连后自动隐藏。真实 WebView2 测试覆盖“页面不被替换 + 通知出现/消失”。
- **主窗口卡片不再抖动**：浏览器/转发/服务器卡片在 connecting/retrying/waiting（含 `waiting-hostkey`/degraded）等过渡状态不渲染原始错误行，状态 pill 已表达；最终错误仍显示并带 `title` 全文；错误行改为单行省略。
- **浏览器 tooltip**：工具条与窗口按钮增加原生 tooltip（后退/前进/刷新或停止加载/关闭标签/复制地址/新建标签/最小化/最大化或还原/关闭窗口），悬停后出现。
- **链路诊断日志**：`route.Session` 现在把 hop 断开、最后一跳代理降级/探测失败、重试原因写入 `app.log`，用于定位“打开 ip138 后频繁断开”。现有日志显示服务器会话稳定 `ready`，浏览器链路在 `connected`/`retrying` 间约每 6 秒抖动；具体 hop 原因需新日志确认。

验证：`TestConnectionNoticeKeepsPage`、`TestTooltipControlCreation` 通过；19 个非 browserhost 包通过；前端构建通过；`bin\shanshui.exe` 0.15.3。

---

## 8. v0.15.4 补丁：原生角落提示、tooltip 重做、浏览器卡片去链路状态

- **断开提示改为独立原生浮层**：右下角、置顶、不抢焦点、点击穿透；页面与 DOM 完全不动。首次连接不提示；重连时显示「链路已断开，正在重连…」，连接后隐藏。链路断开导致的导航失败也不再替换页面。
- **浏览器卡片不再显示链路状态**：主窗口浏览器卡片移除状态 pill 与错误行；链路健康只在浏览器窗口内部（chip + 角落提示）表达。
- **区分首次连接与重连**：首次连接「连接中」；重连中的连接尝试显示「重连中 · 第 N 次」（服务器卡片、转发卡片、浏览器窗口 chip）。
- **tooltip 改为自绘浮层**：用 Microsoft YaHei UI 绘制，移除原生 tooltip 控件，解决中文乱码与对窗口控制按钮的干扰。
- 验证：`TestStatusNoticeOverlay`、`TestTooltipOverlayShowHide`、19 个非 browserhost 包、真实 WebView2 标题用例通过；`bin\shanshui.exe` 0.15.4。

---

## 9. v0.15.5 补丁：最大化/还原按钮的悬停与按下状态

最大化按钮为保留 Windows 11 Snap Layouts，命中测试返回 `HTMAXBUTTON`（M36）；Windows 因此不发客户端鼠标消息。此前只有最小化/关闭按钮有自定义 hover/pressed/tooltip，最大化/还原没有，造成三个按钮 UI 不一致。

v0.15.5：

- 在 `WM_NCMOUSEMOVE` 驱动自定义 hover 与 tooltip，并用 `TrackMouseEvent(TME_NONCLIENT)` 收尾。
- 在 `WM_NCLBUTTONDOWN/UP` 驱动 pressed 状态；失焦、退出尺寸循环、捕获变化时清理，避免按钮卡在按下态。
- 图标仍由 `windowIsZoomed` 决定；预览验证最大化单方框、还原双方框。
- Snap Layouts 悬停浮层保留。如果这个系统浮层本身被视作干扰，可改为完全自绘按钮（不再弹 Snap 布局）。

验证：`TestStatusNoticeOverlay`、`TestTooltipOverlayShowHide`、chrome 最大化预览、19 个非 browserhost 包通过；`bin\shanshui.exe` 0.15.5。

---

## 10. v0.15.6 补丁：窗口控制按钮全部自绘

用户明确要求最大化/还原也走全自绘，避免系统按钮与自绘按钮两套行为。

- 移除最大化按钮的 `HTMAXBUTTON` 命中：三个窗口按钮（最小化/最大化-还原/关闭）全部返回 `HTCLIENT`。
- 最大化/还原与另外两个按钮共用同一条自绘路径：hover、pressed、tooltip、点击、图标切换完全一致。
- Windows 11 的 Snap Layouts **悬停布局浮层**随之移除；拖动窗口到屏幕边缘的 Snap 分区仍由系统保留。
- 移除上一版为非客户区按钮添加的 `WM_NCMOUSEMOVE`/`WM_NCLBUTTONDOWN/UP` 特殊处理；非客户区鼠标移动只负责清理悬停。

验证：提示/tooltip 测试、最大化预览、19 个非 browserhost 包通过；`bin\shanshui.exe` 0.15.6。
