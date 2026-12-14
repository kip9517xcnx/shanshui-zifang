# M23：反指纹基础（v0.9.7）

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-24 |
| 版本 | v0.9.7 |
| 结论 | **WebView2/webdriver 标记隐藏、稳定 WebGL/Canvas/Audio 噪声、语言与 UA 稳定性已通过真实 WebView2 自检** |
| 证据 | [fingerprint-check.json](fingerprint-check.json) · [all-tests-green.txt](all-tests-green.txt) |

---

## 1. 本版完成

### 标记隐藏

文档级注入（页面脚本执行前）：

- `navigator.webdriver` 固定为 `false`；
- 删除/隐藏 `window.chrome.webview`；
- 不注入 Wails 运行时；UA 无 `wails` 标记。

### 稳定人设

- 每个隧道一个稳定种子：`FNV-1a(identity)`，同隧道多站点/多次访问一致；
- 不同隧道种子不同，指纹噪声不同：
  - WebGL `UNMASKED_VENDOR/RENDERER` 从常见值中选择；
  - Canvas `getImageData` 单像素确定性扰动；
  - Audio `AudioBuffer.getChannelData` 单点微小确定性扰动（每个 buffer 只扰动一次）；
  - `hardwareConcurrency` / `deviceMemory` 从常见值中选择。

### 请求与语言

- browserhost 启动参数统一：
  - `--lang=zh-CN`
  - `--accept-lang=zh-CN,zh;q=0.9,en;q=0.8`
- UA 保持 WebView2 原生 Edge UA（Chrome/Edge 157），与 Client Hints 自洽，不伪装成不存在的主版本；
- WebRTC 默认仍禁用，按站点开启已在 M21 完成；
- QUIC/后台网络/Tracking Prevention 沿用 M4-A/M4-B。

---

## 2. 真实 WebView2 自检

`cmd/browserhost-spike` 自测新增：

```text
profile A has no Wails/WebView2 runtime object  PASS  undefined,undefined,undefined
profile A is not webdriver                       PASS  false
profile A has no chrome.webview                  PASS  undefined
profile A language is stable zh-CN               PASS  zh-CN
same tunnel shares fingerprint noise             PASS  2021878815/2021878815
different tunnels have different fingerprint     PASS  2021878815/2536038559
```

完整结果：[fingerprint-check.json](fingerprint-check.json)。

单元测试：

- `TestFingerprintGuardScript`：同种子脚本稳定、不同种子不同、关键覆盖存在；
- `TestFingerprintGuardScript` 与 `TestFilePickerGuardScript` 校验注入内容。

---

## 3. 边界（必须如实说明）

- **字体枚举**、**TLS/JA3/JA4**、**GPU/硬件细节**、**WebView2/Edge 内核特征**无法完全伪装；
- Client Hints 保持原生 Edge 值，未做伪造，避免与 UA 冲突；
- 时区、屏幕、系统语言来自宿主 Windows，保持稳定但不做随机化；
- Referer 使用浏览器默认策略，未强制裁剪；
- Canvas/Audio 噪声是确定性微扰，不是专业反检测；
- 不承诺“无法追踪/完全匿名”；定位是隐私增强。

---

## 4. 验收

- 同一隧道：刷新、重启、多站点，WebGL/Canvas 噪声一致；
- 不同隧道：WebGL/Canvas 至少一项不同；
- 页面无法通过 `chrome.webview` / `navigator.webdriver` 识别为 WebView2 自动化环境；
- `navigator.language` 与 Accept-Language 稳定为中文；
- 站点权限/WebRTC 策略不受本版影响。
