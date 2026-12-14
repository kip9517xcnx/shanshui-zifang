# M34 · 数据向下兼容（v0.9.43）

## 目标

新版本必须能直接读取旧版本的数据和配置，不因升级报错或静默丢字段。回退到旧版本时，旧版本也应能继续读取新版本写出的加密文件。

## 策略

1. **不删除、不改名已持久化字段**
   - 已移除功能的字段保留为 legacy 字段（例如 `Site.AllowAutofill`），当前代码不读不改，但写回时保留原值。
   - 新增字段必须带 `omitempty` 或有明确默认值。
2. **版本号 + 一次性升级备份**
   - `profiles.dpapi` schema 从 1 升到 2；
   - 新版本首次打开旧 schema 时，把原加密文件复制为 `profiles.dpapi.pre-upgrade.bak`，不覆盖已有备份；
   - 备份失败不阻塞打开，后续写入仍是原子的临时文件 + rename。
3. **解析容错**
   - `profile.Open` / `OpenPortable` 对缺失的新字段使用默认值；
   - `browser-session.dpapi` 继续支持 v1 → v2 迁移；
   - WebView2 密码读取对旧 DPAPI/v10 格式兼容，对不支持的 v20 只降级该条密码显示，不报整页错误。
4. **兼容测试**
   - `TestOpenLegacyStoreKeepsFieldsAndCreatesUpgradeBackup` 用完整旧版 JSON fixture 验证：
     - 旧隧道、站点、权限、凭据、已保存代理、设置、known_hosts、白名单、窗口位置都能读取；
     - `allowAutofill` legacy 字段保留；
     - 修改站点后凭据/代理等无关数据不丢失；
     - `.pre-upgrade.bak` 只生成一次且保存原始加密文件。
5. **WebView2 数据的边界**
   - M30.2 之后浏览器 Profile 从“按站点”改为“按隧道”；更早的按站点 Profile 不会被自动合并到隧道 Profile，旧 Cookie/会话可能不可见。这是历史架构变更，不产生解析错误。
   - 旧山水密码库的 `credentials` 仍在 `profiles.dpapi` 中，但新 UI 不再展示；文件本身不会被删除。
6. **回退兼容**
   - 新版本写出的 `Version: 2` 文件仍保留旧字段结构；旧版本忽略未知/更高 Version，不拒绝打开。
   - 回退前建议保留 `profiles.dpapi.pre-upgrade.bak`。

## 后续规则

- 任何持久化结构变更都必须同时提交：legacy 字段或迁移函数、旧数据 fixture、升级备份、回退说明。
- 涉及 WebView2 Profile 布局的变更，必须说明旧 Cookie/密码是否可迁移；不能默默让旧数据“消失”。
- 不允许为了清理代码而删除仍在加密文件里出现的 JSON 字段。
