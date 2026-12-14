# M5-E：跨版本升级与数据保留验证

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 版本 | v0.5.3 |
| 结论 | **通过（v0.5.2 → v0.5.3 真实二进制）** |
| 证据 | [upgrade-check.txt](upgrade-check.txt) |

---

## 1. 方法

新增 [tools/check-upgrade.js](../tools/check-upgrade.js)：

1. 用 **v0.5.2 发布 exe** 在临时目录启动（test mode + CDP）；
2. 通过真实 Wails 事件：
   - `vault:unlock`；
   - `vault:save` 写入 `升级保留站点 / upgrade-user / upgrade-password`；
3. 杀掉旧进程；
4. 换用 **v0.5.3 发布 exe**，同一 `data/` 启动；
5. 打开密码库并解锁，读取页面内容；
6. 比较升级前后 `profiles.dpapi` SHA-256。

## 2. 结果

```json
{
  "storedSiteVisible": true,
  "storedUserVisible": true,
  "passwordVisible": false,
  "storeHashEqual": true,
  "beforeHash": "ffd2cd0145a55254f26cb59a28ab57f21a5c0c0f45bfb86631e765029cab56b6",
  "afterHash": "ffd2cd0145a55254f26cb59a28ab57f21a5c0c0f45bfb86631e765029cab56b6"
}
```

- 旧版本写入的凭据在新版本可见；
- 密码未在列表回显；
- 新版本仅读取、未改写 store，hash 保持一致。

详见 [upgrade-check.txt](upgrade-check.txt)。

## 3. 已知限制

- 只覆盖 `v0.5.2 → v0.5.3`，两者 profile schema 均为 v1；不是 schema 迁移测试。
- 没有回滚测试（v0.5.3 → v0.5.2）。
- 通过 CDP/后端事件写入，不是人工完整 UI 操作。
- 只验证凭据；没有逐项验证隧道/站点/known_hosts 的跨版本行为（store 同文件，风险较低但未单列）。
- 测试使用本地发布二进制，不影响当前 `release/` 目录。

## 4. 下一步

- 主密码真正加密方案评估（安全取舍，需要产品决定）；
- 逐跳链路探测；
- 可选反向/回滚测试。
