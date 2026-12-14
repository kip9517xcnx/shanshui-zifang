# M3-B：用户触发的自动填充基础

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 同源顶层页面、用户点击后填充用户名/密码；绝不自动提交 |
| 结论 | **通过（browserhost 控制命令真实表单验证）** |
| 证据 | [autofill-check.txt](autofill-check.txt) |

---

## 1. 安全边界

- **绝不自动填充/自动提交**；
- 仅由用户在站点列表点击“填充”按钮触发；
- 主应用按站点名匹配密码库凭据；
- browserhost 注入脚本要求：
  - `window.top === window`（拒绝 iframe）；
  - `location.origin` 与页面 origin 策略完全一致；
  - 只填第一个可见用户名/密码输入框；
  - 不提交表单、不点击按钮；
- 密码不写日志、不出现在列表；
- 凭据通过本机 stdio 传给 browserhost 子进程。

## 2. 实现

- `Page.Autofill(username,password)`；
- JS 注入填充脚本；
- control 命令：
  - `{"cmd":"autofill","site":"...","username":"...","password":"..."}`；
  - 返回 `{"event":"autofilled","blocked":2}`；
- `browserclient.Host.Autofill`；
- 主应用 `ui:autofill` 事件：
  - 找站点；
  - 按站点名匹配密码库凭据；
  - 找运行中的 browserhost；
  - 执行填充；
  - 返回 `vault:autofill-result`；
- 站点列表“填充”按钮；
- 前端 Toast 结果。

## 3. 验证

本地表单页：

```html
<input type="text" autocomplete="username">
<input type="password">
```

control 命令：

```json
{"result":{"id":2,"event":"autofilled","ok":true,"blocked":2},
 "filledRequests":["/filled?u=alice&p=","/filled?u=alice&p=secret-pass"]}
```

- 用户名、密码都写入输入框；
- 页面只触发 input 事件，没有 form submit；
- 可重复脚本：[tools/check-autofill.js](../tools/check-autofill.js)。

## 4. 已知限制

- 站点名必须与密码库 `site` 完全同名（忽略大小写/空白）才匹配。
- 只支持第一个用户名/密码输入框，不处理多步骤登录、验证码、iframe。
- 不要求先输入主密码/解锁；当前依赖管理窗口本地访问。
- 没有填充失败的具体字段提示。
- 密码会进入渲染进程 DOM（自动填充的必然结果），但没有自动提交。
- 没有自动填充开关/站点白名单。

## 5. 下一步

- 主密码派生密钥、空闲锁定；
- 站点/凭据白名单；
- 多步骤/iframe 拒绝策略；
- 密码更新提示。
