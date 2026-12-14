# 内网浏览器测试页

只绑定 `127.0.0.1` 的轻量测试服务，用于山水隧道/浏览器身份/指纹/来源验证。没有第三方依赖，页面不使用外部资源。

## 端点

| 路径 | 用途 |
|---|---|
| `/` | 导航与当前 SSH peer |
| `/fingerprint` | 浏览器指纹（UA、屏幕、WebGL、Canvas、时区、WebView2 标记等） |
| `/ip` | HTTP peer、`X-Forwarded-For`、当前 SSH peer、请求头 |
| `/cookie` | 设置/清除/查看 Cookie |
| `/headers` | 展示请求头和 query |
| `/slow?ms=3000` | 慢页面 |
| `/redirect?to=/fingerprint` | 同源/外部跳转测试 |
| `/download` | 下载阻断测试 |
| `/health` | JSON 健康检查 |

## 本地启动

```bash
TESTWEB_PORT=18080 python3 server.py
```

## 远端部署示例

只在测试机本机启动，不监听公网：

```bash
mkdir -p "$HOME/shanshui-testweb"
# 将 server.py 上传到该目录
cd "$HOME/shanshui-testweb"
nohup python3 server.py > access.log 2>&1 & echo $! > server.pid
curl http://127.0.0.1:18080/health
ss -ltnp 'sport = :18080'
```

预期监听地址：

```text
127.0.0.1:18080
```

不要改成 `0.0.0.0`。

## 山水侧配置

测试隧道本地转发：

```text
127.0.0.1:19080 -> 127.0.0.1:18080
```

站点 URL：

```text
http://127.0.0.1:19080/
```

## 注意

- 经 SSH 本地转发访问时，HTTP 服务看到的客户端固定为 `127.0.0.1`；
- 真实链路来源看 `/ip` 中的“当前 SSH peer”；
- 指纹只在前端展示，不上传、不落盘；
- 该服务仅用于测试，不要暴露到公网。
