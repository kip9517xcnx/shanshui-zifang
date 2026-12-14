# M5-B：单实例锁、数据目录锁与运行日志

| 项 | 内容 |
|---|---|
| 日期 | 2026-11-23 |
| 版本 | v0.5.1 |
| 结论 | **通过** |
| 证据 | [single-instance-check.txt](single-instance-check.txt) · [log-check.txt](log-check.txt) |

---

## 1. 单实例/数据目录锁

- 启动时先用数据目录绝对路径 SHA-256 派生命名互斥量：
  - `Local\ShanShui-<16 hex>`；
- 第二个实例拿不到互斥量：
  - 非测试模式：弹出“山水已在运行”；
  - 测试模式：写日志后退出，不阻塞自动化；
- 互斥量随进程退出由 Windows 自动释放；
- 同数据目录不允许双开，避免两个进程同时写 DPAPI store。

## 2. 运行日志

新增 `internal/applog`：

- `data/logs/app.log`；
- 最大 5 MiB；
- 超出后轮转为 `app.log.1`；
- 标准库 `log` 同时输出 stderr 和滚动文件；
- 启动日志：

```text
山水 starting version=0.5.1 data=...
WebView2 Runtime 157.0.4341.60; data root ...
```

不新增密码/凭据日志。

## 3. 验证

- `TestWriterRotates` PASS；
- `TestSingleInstance` PASS；
- 真实 Wails test mode+CDP（.NET Process start）：

```text
first_alive=True
second_exited=True second_code=0
first_alive_after=True
app.log fatal: 山水已在运行: 同一个数据目录已经有一个山水实例在运行。
```

详见 [single-instance-check.txt](single-instance-check.txt)。

## 4. 已知限制

- 互斥量只防山水自身；不阻止其他程序写 `data/`。
- 不同数据目录可同时运行（设计允许）。
- 日志文件双进程时仍可能交错（单实例下不会发生）。
- 日志没有自动上传/查看 UI；日志页仍是演示数据。
- 没有崩溃转储（dump）。

## 5. 下一步

- 真实 SSH 端到端验收；
- 跨版本升级；
- 入口链/日志页真实化。
