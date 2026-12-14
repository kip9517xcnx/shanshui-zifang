# M18：站点打开无反馈 / 浏览器窗口不可见

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.8.3 |
| 结论 | **通过（真实窗口可见性验证 + 全量回归）** |
| 证据 | [visibility-fix.txt](visibility-fix.txt) · [all-tests-green.txt](all-tests-green.txt) |

---

## 1. 现象

用户配置好隧道和站点后，点击站点没有任何反馈，看起来“打不开”。

## 2. 实际状态

排查发现：

- 主应用正常；
- browserhost 子进程正常启动；
- WebView2 子进程正常启动；
- 站点窗口实际已创建，标题为“山水 · 指纹”；
- 但窗口被创建成隐藏/屏幕外窗口：

```text
旧窗口：
VIS=True
EX=0x08000180  (WS_EX_TOOLWINDOW | WS_EX_NOACTIVATE)
RECT=-32768,-32768 - -31868,-32068
```

所以不是站点配置错误，而是浏览器窗口不可见。

## 3. 根因

### 根因 1：可见性环境变量值不匹配

父进程发送：

```text
SHANSHUI_BROWSERHOST_VISIBLE=true
```

子进程判断：

```go
visible := os.Getenv("SHANSHUI_BROWSERHOST_VISIBLE") == "1"
```

`true` 不等于 `1`，导致正常启动也进入“不可见/测试”分支。

修复：

```go
visibleValue := strings.ToLower(strings.TrimSpace(os.Getenv("SHANSHUI_BROWSERHOST_VISIBLE")))
visible := visibleValue == "1" || visibleValue == "true"
```

### 根因 2：可见分支没有 WS_VISIBLE

即使传入 visible=true，窗口创建后仍保持 `VIS=False`；仅调用 `ShowWindow` 在当前嵌入/激活路径下不足以让窗口显示。

修复：

- 可见窗口创建时加 `WS_VISIBLE`；
- 创建后调用 `ShowWindow(SW_SHOW)`；
- 可见窗口调用 `SetForegroundWindow`，确保用户能看到。

## 4. 修复后验证

真实应用（非测试模式）通过隧道打开测试页：

```text
浏览器窗口：
TITLE=山水 · 指纹
VIS=True
STYLE=0x14CF0000
EX=0x00000100
RECT=114,114 - 1214,874
```

页面服务：

```text
/health -> {"ok": true, "bind": "127.0.0.1", "port": 18080}
```

## 5. 回归

```text
go test ./... 全绿
```

## 6. 影响

- 正常模式：站点窗口可见并显示在前台；
- 测试模式：仍保持隐藏窗口，不影响自动化测试；
- 既有站点/隧道配置无需修改。

## 7. 证据

- [visibility-fix.txt](visibility-fix.txt)
- [all-tests-green.txt](all-tests-green.txt)
