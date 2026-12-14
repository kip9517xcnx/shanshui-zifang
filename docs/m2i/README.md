# M2-I：证书错误、Basic Auth 与文件选择边界

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 证书错误 fail-closed；Basic Auth 默认取消；File System Access/文件输入默认阻断 |
| 结论 | **通过（证书/Basic Auth 真实事件验证；文件选择为脚本注入边界）** |
| 证据 | [go-test.txt](go-test.txt) · [basic-auth-check.txt](basic-auth-check.txt) · [cert-check.txt](cert-check.txt) |

---

## 1. 实现

browserhost 新增：

- `ServerCertificateErrorDetected`（`ICoreWebView2_14`）：
  - `PutAction(CANCEL)`；
  - 记录“证书错误已阻断”；
- `BasicAuthenticationRequested`（`ICoreWebView2_10`）：
  - `PutCancel(true)`；
  - 记录“Basic Auth 已阻断”；
- 文件选择边界：
  - 通过 `AddScriptToExecuteOnDocumentCreated` 注入：
    - 覆盖 `showOpenFilePicker` / `showSaveFilePicker` / `showDirectoryPicker`；
    - 捕获文件 input 点击并阻止默认行为；
- 修复 COM out 指针：
  - `ServerCertificateErrorDetectedEventArgs.GetRequestUri`
  - `BasicAuthenticationRequestedEventArgs.GetUri`

## 2. 验证

### 证书

打开 `https://self-signed.badssl.com/`：

```json
{"blocked":1,"lastTarget":"https://self-signed.badssl.com/","lastReason":"证书错误已阻断"}
```

### Basic Auth

本地 401 + `WWW-Authenticate: Basic` 页面：

```json
{"blocked":1,"lastTarget":"http://127.0.0.1:58949/","lastReason":"Basic Auth 已阻断"}
```

### 文件选择

单元测试 `TestFilePickerGuardScript` 覆盖注入脚本包含三个 File System Access API 和文件 input 拦截。

## 3. 已知限制

- 文件选择只覆盖 File System Access API 与 `<input type=file>` 点击；其他原生文件对话框/拖拽未覆盖。
- 证书错误全部取消，没有“临时信任/查看证书”流程。
- Basic Auth 全部取消，没有凭据库联动。
- 客户端证书选择、下载保存对话框未处理。
- 文件选择注入没有真实 WebView2 集成测试。

## 4. 下一步

- 多窗口关闭回收/状态；
- 客户端证书/文件对话框边界；
- 分类型阻断统计；
- M3 加密凭据库。
