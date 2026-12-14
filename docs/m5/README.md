# M5：绿色版打包与首次启动验收

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 版本 | v0.5.0 |
| 结论 | **通过（未签名 portable zip；升级场景为同二进制复启验证）** |
| 证据 | [VERSION.json](VERSION.json) · [SHA256SUMS.txt](SHA256SUMS.txt) · [smoke-check.txt](smoke-check.txt) |

---

## 1. 发布包

脚本：`tools/build-release.ps1`

产物：

```text
release/shanshui-0.5.0-windows-amd64/
  shanshui.exe
  README.txt
  VERSION.json
  SHA256SUMS.txt
release/shanshui-0.5.0-windows-amd64.zip
```

本次构建：

- version 0.5.0；
- channel portable；
- os windows / arch amd64；
- exe SHA-256 `9b5b6d42...727da4e9`；
- zip SHA-256 `d4b8d796...c6e1d0cd`。

`VERSION.json` 记录 git commit（构建时 `5b7f990`）、构建时间、exe 大小/hash、data 布局、WebView2 运行库要求。

## 2. 首次启动冒烟

脚本：`tools/check-portable.ps1`

在临时空目录放入 release exe，设置 `SHANSHUI_TEST=1` 启动：

- 进程存活；
- 自动创建：
  - `data/`
  - `data/webview2/`
  - `data/webview2-browser/`
  - `data/logs/`
- 替换 `shanshui.exe`（同构建）后再次启动同一目录，`data/upgrade-marker.txt` 保留；
- 结果 `PORTABLE_OK=True`。

详见 [smoke-check.txt](smoke-check.txt)。

## 3. 已有边界

- WebView2 Runtime 缺失：启动时已通过 `platform.ShowFatalError` 提示；本切片没有伪造缺失环境做自动化验证。
- 数据目录不可写：`paths.Ensure()` 失败会显示致命错误并退出；没有专门 UI 测试。
- zip 未签名，Windows SmartScreen 可能提示。
- 没有自动更新器；升级方式是替换 exe，保留 `data/`。
- “升级保留数据”测试是替换同构建 exe + marker 保留，不是跨版本 schema 迁移测试。
- release 目录不提交 Git，只提交版本清单和验收证据。

## 4. 下一步

- 单实例/数据目录锁；
- 跨版本升级迁移测试；
- 可选签名/发行渠道；
- M5 验收清单扩展到真实 SSH/浏览器端到端。

