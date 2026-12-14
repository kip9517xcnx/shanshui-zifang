# M4-A：WebRTC/QUIC/后台网络隐私边界

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 阻断 WebRTC/媒体采集；禁用 QUIC/后台网络；真实页面和进程参数验证 |
| 结论 | **通过** |
| 证据 | [privacy-check.txt](privacy-check.txt) |

---

## 1. 实现

WebView2 启动参数（生产/测试共用）：

```text
--disable-quic
--disable-background-networking
--disable-component-update
--disable-domain-reliability
--disable-sync
--no-pings
--disable-features=msSmartScreenProtection,OptimizationHints,MediaRouter,CalculateNativeWinOcclusion
```

页面注入隐私脚本：

- `RTCPeerConnection` / `webkitRTCPeerConnection` 被替换为抛错的函数；
- `navigator.mediaDevices.getUserMedia` / `getDisplayMedia` 固定拒绝；
- 与文件选择守卫一起通过 `AddScriptToExecuteOnDocumentCreated` 注入。

## 2. 验证

真实 WebView2 页面：

```json
{"webrtcResult":"/webrtc?blocked=1&opened=0&gum=0","browserArgsMatching":3}
```

- `new RTCPeerConnection()` 被阻断；
- `getUserMedia` 被拒绝；
- WebView2 浏览器/网络进程命令行包含 `--disable-quic` 与 `--disable-background-networking`。

可重复脚本：[tools/check-browser-privacy.js](../tools/check-browser-privacy.js)。

## 3. 已知限制

- JS 覆盖只能阻止页面脚本路径；不覆盖浏览器内部网络栈的全部行为。
- 未验证 QUIC 对实际目标服务器是否完全不可用（只验证参数存在）。
- 没有 CSP/追踪器列表/第三方请求分类。
- WebRTC 阻断可能影响视频会议页面（产品取舍：隐私优先）。
- 页面内已有 `RTCPeerConnection` 引用在注入前不可拦截（注入在文档创建时执行）。

## 4. 下一步

- 追踪器/CSP 请求分类；
- 第三方资源默认拒绝已有 origin 策略，可扩展为可配置白名单；
- 隐私设置 UI。
