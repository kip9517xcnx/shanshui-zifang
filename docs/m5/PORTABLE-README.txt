山水 v0.5.0 绿色版（Windows 10/11 x64）

启动
  双击 shanshui.exe。首次启动会在 exe 同级创建 data/ 目录。

数据
  data/profiles.dpapi     DPAPI 加密的隧道/站点/凭据/known_hosts
  data/webview2/          管理窗口 WebView2 数据
  data/webview2-browser/  独立浏览器宿主 WebView2 数据
  data/logs/              日志目录

绿色版说明
  - 不写注册表，不写系统目录；删除整个目录即可卸载。
  - 加密数据绑定当前 Windows 用户；换机器/换用户需要重新输入密钥/凭据。
  - 需要 WebView2 Evergreen Runtime 157 或更新版本。

校验
  SHA-256: 9b5b6d42a31e38cd44649c92395fdc442bb93c06181c19de3f01c00c727da4e9
  版本清单: VERSION.json
