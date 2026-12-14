# M25：稳定性与发布验收（v0.9.8）

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.9.8 |
| 结论 | **自动化稳定性验收通过；8 个独立隧道的内存目标仍受每隧道宿主架构影响，需后续优化** |
| 证据 | [stress-check.txt](stress-check.txt) · [all-tests-green.txt](all-tests-green.txt) |

---

## 1. 自动化验收结果

### 8 窗口 + 20 次开关循环

真实 WebView2（单 Environment，8 个 Profile/窗口）：

```text
8 windows: webview2 processes=13 workingSet=735.7 MiB
after 20 cycles: webview2 processes=5 workingSet=240.2 MiB
PASS (91.31s)
```

- 8 个窗口全部加载；
- 关闭后连续开关 20 次无崩溃；
- 关闭窗口后 WebView2 进程/内存回落；
- 测试结束无 `.cache` 路径残留的 WebView2 进程，无 shanshui/browserhost-spike 残留。

### 全量回归

```text
go test ./... 全绿
```

覆盖 SSH、入口链、加密存储、浏览器策略、代理、会话恢复、权限、指纹、流量/keepalive。

### 生产构建

- `wails3 build` 成功；
- 冒烟启动 v0.9.8，数据根正确；
- 未设置 `SHANSHUI_DEBUG` 时 9222 调试端口关闭。

---

## 2. 已知风险：每隧道宿主的 8 隧道内存

M20-D 为了“同一域名跨多个隧道独立路由”，改为**每个使用浏览器的隧道一个 browserhost + WebView2 Environment**。

本次压测的 735.7 MiB 是**一个 Environment、8 个窗口**的结果；8 个独立隧道会启动多个 Environment，实际内存很可能超过原需求的 1.5 GB 目标。

这是架构取舍，不是回归。后续可选优化：

1. 空闲隧道宿主回收：所有标签关闭后关闭该 tunnel 的 browserhost，下次打开再启动；
2. 本地-only 隧道共享一个无代理宿主（Profile 仍按隧道隔离），只有需要外部白名单的隧道使用独立宿主；
3. 限制同时活跃的浏览器宿主数量，超出时提示或回收最久未用宿主。

在完成上述优化前，不建议对外承诺“8 个独立隧道 < 1.5 GB”。

---

## 3. 仍需手工验收（无法自动化）

- Windows 10 21H2/11 真机上的深色/浅色、高对比度、125%/150%/200% DPI；
- 无边框窗口拖拽/双击最大化/系统菜单/Snap Layouts；
- 托盘/任务栏显示行为（当前为最小化到任务栏）；
- 真实多显示器窗口位置与缩放；
- 真实用户网络下的长时间稳定性与断网恢复。

---

## 4. 版本与回滚

- 版本：v0.9.8；
- 本地 tag：`v0.9.8-m25-acceptance`；
- 回滚基线：v0.9.7 / M23；
- 浏览器数据目录：`data/webview2-browser/hosts/<tunnel-hash>`；会话文件 `data/browser-session.dpapi`。
