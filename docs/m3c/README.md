# M3-C：按站点自动填充授权（默认关闭）

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 自动填充从“站点名匹配即可”改为“站点显式授权 + 用户点击” |
| 结论 | **通过** |
| 证据 | [consent-check.txt](consent-check.txt) |

---

## 1. 实现

- `profile.Site` 新增 `AllowAutofill`，默认 `false`，随 DPAPI store 持久化；
- 站点保存请求/视图新增 `allowAutofill`；
- 后端 `ui:autofill` 门禁：

```text
站点不存在 -> 拒绝
site.AllowAutofill == false -> “该站点未授权自动填充”
凭据站点名不匹配 -> 拒绝
browserhost 未运行 -> 拒绝
```

- 站点编辑弹窗新增“允许密码库自动填充（仅在用户点击填充时执行，不自动提交）”；
- 新建站点默认关闭；
- 站点列表“填充”按钮在未授权时禁用；
- 已有站点迁移后默认关闭，需要用户显式开启。

## 2. 验证

- `go test ./internal/profile ./internal/browserhost` 通过；
- store 测试覆盖 `AllowAutofill` 加密持久化；
- 前端/后端编译、Wails 生产构建通过；
- 完整“建隧道→站点→打开→填充”全链路 UI 测试仍受本地 SSH fixture 限制，本切片以门禁代码 + store 测试为主。

详见 [consent-check.txt](consent-check.txt)。

## 3. 已知限制

- 没有主密码或后端会话锁；管理窗口打开期间授权即可用。
- 没有凭据级别的站点绑定，只按站点名字符串匹配。
- 没有授权审计日志。
- 需要用户手动编辑站点开启；没有全局开关。

## 4. 下一步

M3-D：密码库会话锁/空闲锁定（不改变 DPAPI 文件加密），随后 M4 隐私边界。
