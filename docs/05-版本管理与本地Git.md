# Git 与版本管理

本项目按职责拆分模块，每项独立改动验证后提交。管理端、浏览器、链路和钱包通过明确接口协作，功能调整保持对应模块的职责边界。

## 统一版本

开发、编译和发行共用 `VERSION` 中的三段式版本号。从已发布的 `1.0.0` 接续，本地开发从 `1.0.1` 开始。

本地每次有暂存改动的提交都递增最后一位，例如 `1.0.1 → 1.0.2 → 1.0.3`。版本调整与实际修改放进同一提交。编译、重复打包和导出发布源码沿用所选提交的版本。

需要发布时，选择验收通过的提交，使用相同版本命名 GitHub Release、annotated tag 和发行包，例如 `v1.0.8` 与 `shanshui-1.0.8-windows-amd64.zip`。中间版本可以用于本地迭代。重大升级时明确设置下一主版本，例如 `2.0.0`。

## 本地提交

首次克隆或新建工作区后，在仓库根目录启用提交钩子。

```powershell
git config --local core.hooksPath .githooks
```

照常暂存并提交改动。

```powershell
git add <本次改动的文件>
git commit -m "fix: 说明实际改动目的"
```

提交钩子读取暂存区中的 `VERSION`，递增末位，并同步 `build/config.yml` 与 `build/windows/info.json`。这些版本文件一起进入本次提交。手动设置了更高的版本时，钩子采用该版本。提交失败后重试会复用已准备的版本。

版本文件存在尚未暂存的修改时，钩子会提示处理这些修改，以保留原有暂存范围。版本号须为 `major.minor.patch`，各段满足 Windows 版本资源的数值范围。钩子会检查版本回退、元数据缺失和末位溢出。

提交说明可使用 `feat`、`fix`、`refactor`、`docs`、`test`、`chore`、`ui` 等常用前缀。每次提交前检查暂存区范围，独立修复与相应回归放在同一提交。

以下内容由忽略规则排除。

- 编译程序、打包产物、构建缓存与生成的 Windows 资源。
- `frontend/dist`、`frontend/node_modules`。
- 配置、真实服务器凭据、私钥、钱包、运行资料与测试秘密。
- 本地日志、Git bundle 和临时测试输出。

## 验证与构建

程序显示的应用版本来自嵌入的 `VERSION`。Windows EXE 的文件版本和产品版本、发行包 `VERSION.json`、包名与发行标签对应同一版本。构建信息额外记录 Git 提交，便于核验来源。

检查或同步 Windows 版本资源时可运行以下命令。

```powershell
& .\tools\stamp-winres-info.ps1 -Check
& .\tools\stamp-winres-info.ps1
```

功能改动至少执行对应回归。版本流程回归使用 `tools/test-versioning.ps1`，便携包回归使用 `tools/test-build-release.ps1`。发行前运行全仓 Go 测试、前端类型检查、相关页面回归及打包检查，并记录真实浏览器和公网环境的验收条件与覆盖范围。

提交完成后重新生成 Windows `.syso` 并编译到 `bin/`，核验 EXE 版本与 Git 构建信息。打包脚本从 `VERSION` 读取版本，检查显式传入的版本和 EXE 版本，并将提交及 SHA-256 写入包清单。

## 发布源码与开发历史

旧开发历史含真实 SSH 验收网络足迹和旧截图。开发仓库与完整备份留在本地，公开源码通过脱敏后的发布快照导出。后续版本在发布仓库延续已整理的历史。

发布快照沿用所选开发提交的应用版本，并记录来源 `Source-Commit`。发布记录保存统一版本、开发来源提交、发布快照提交和发行包摘要。导出时检查源码、构建配置、生成绑定、第三方许可及文档，排除真实连接信息、凭据、运行资料、钱包、缓存与本地日志。

GitHub 推送与 Release 发布按项目所有者授权执行，使用既定服务器连接。正式标签指向通过相应验收的发布提交，发布后核对仓库可见性、附件、版本和校验结果。

## 备份

整理引用或准备发行前，可以导出完整备份并核验。

```powershell
git bundle create ..\shanshui-development-backup.bundle --all
git bundle verify ..\shanshui-development-backup.bundle
```

新建工作区时先核对分支、工作区状态、版本和提交钩子配置。完整备份包含开发历史，应妥善保管。
