# M3-A：DPAPI 加密凭据库基础

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 目标 | 凭据加密存储、真实列表/新增/编辑/删除；列表不回显密码 |
| 结论 | **通过** |
| 证据 | [go-test.txt](go-test.txt) · [vault-check.txt](vault-check.txt) |

---

## 1. 实现

`internal/profile` 新增：

- `Credential{id, site, username, password, lastUsed}`；
- `Credentials/PutCredential/DeleteCredential`；
- 与 profile/site/known_hosts 一起写入 `<data>/profiles.dpapi`，整文件 DPAPI 加密。

Wails 事件：

| 事件 | 方向 |
|---|---|
| `vault:list-request` | 前端 → 后端 |
| `vault:list` | 后端 → 前端（不含密码） |
| `vault:save` | 前端 → 后端 |
| `vault:delete` | 前端 → 后端 |
| `vault:error` | 后端 → 前端 |

后端校验：

- 站点/用户名必填；
- 新建必须提供密码；
- 编辑密码留空则保留原密码；
- 列表只返回 id/site/username/lastUsed，不返回密码。

## 2. 前端

密码库页：

- 解锁/锁定 UI（当前为界面门禁，DPAPI 仍由 Windows 用户保护）；
- 真实凭据列表；
- 新建/编辑弹窗：
  - 站点、用户名、密码；
  - 编辑时密码留空保留原值；
- 删除；
- 复制用户名；
- 不提供密码回显。

## 3. 验证

`TestStoreRoundTripEncrypted`：

- 写入带密码凭据；
- 加密文件不含明文站点/密码；
- 重新打开后可读回凭据。

Wails test mode + CDP：

1. 解锁 → 新建 `M3 测试站点 / vault-user / super-secret-vault-password`；
2. 列表显示站点/用户名，`PASSWORD_VISIBLE=false`；
3. 重启应用后 `RESTORED=true`；
4. `profiles.dpapi` 无明文密码/站点。

详见 [vault-check.txt](vault-check.txt)。

## 4. 已知限制

- 解锁是界面门禁，没有主密码派生密钥；DPAPI 绑定当前 Windows 用户。
- 没有密码查看/复制（刻意保留），也没有自动填充。
- 没有空闲锁定计时/主密码设置。
- 没有导入导出、搜索、重复站点处理。
- 最后使用时间未更新。

## 5. 下一步

M3-B：自动填充基础（安全设计优先）：

- 同源顶层文档 + 用户触发；
- 不自动提交；
- 主密码/空闲锁定；
- iframe 默认不填。
