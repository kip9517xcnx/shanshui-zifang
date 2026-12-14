# M38 设计稿 · Route 链路编排（v2，已吸收审查修正）

| 项 | 内容 |
|---|---|
| 状态 | 后端内核已实现（M38-A~D）；M39 已切换 UI/运行时 |
| 日期 | 2026-11-25 |
| 目标 | 服务器 / 代理 / 链路 / 转发 / 浏览器解耦，Route 可自由组合 |
| 关联 | [架构设计](../03-架构设计.md)、[M34 数据兼容](../m34/README.md)、[M37 安全收尾](../m37/README.md) |

> v2 修正了两个会直接破坏运行的阻塞点：多跳重连后的 dialer 重建、浏览器 Profile 目录公式重复加前缀；同时补齐迁移标记、`__local__` 身份、主机密钥错误分类、纯代理出口状态、Session 生命周期和 M38/M39 过渡策略。
>
> 实现状态：M38-A~D 已完成，详见 [README.md](README.md)；主界面和运行时切换已在 M39 完成，见 [M39 报告](../m39/README.md)。

---

## 0. 最终模型

```text
服务器 Server：SSH 连接配置 + 可选入口链路
代理   Proxy ：SOCKS5 连接配置 + 可选入口链路
链路   Route ：有序的 Server/Proxy 节点列表；最后一跳就是出口
转发   Forward：绑定一个 Server，固定目标；天然使用该 Server 的入口链路
浏览器 Browser：绑定一条 Route；没有 Route 时只能访问本机
```

四条不可变语义：

1. **Route 方向**：`本机 → 第 1 跳 → 第 2 跳 → … → 最后一跳 → 目标`。
2. **入口链路只对首跳/直接使用生效**：Route 中间节点自己的入口链路不参与，因为到达它的起点已经是上一跳。转发直接使用 Server，所以 Server 的入口链路对转发天然生效。
3. **没有“出口链”字段**：Route 的最后一跳就是出口。最后一跳可以是 Server（SSH `direct-tcpip`）或 Proxy（SOCKS5 CONNECT）；这是“末端出口”，不是独立的出口链配置。想把服务器流量从代理出去，就把代理放在服务器后面。
4. **浏览器没有 Route 就不出外网**：空 Route = 本地浏览器；Route 不可用 = fail-closed，绝不回退直连。

### v2 审查修正摘要

| 修正 | 结论 |
|---|---|
| 多跳重连 | 不再一次性固化 `session.dialer`；每个 Server 跳是**稳定动态 dialer**，内部持有当前 `*ssh.Client`；整条链只构建一次，重连只替换跳内 client |
| Profile 目录 | `browserHostDirKey(Browser.ID)`；该函数已自带 `browserhost:` 前缀，禁止再手工加 |
| 迁移触发 | 不再依赖 `Version`；新增 `RouteSchema` 标记，旧版本会丢弃它，降级再升级仍能迁移；`Open`/`OpenPortable` 共用 |
| 本地浏览器 | `__local__` 使用显式身份映射：hostKey 为空、目录 `default`、identity 为空、任务栏为空、AllowExternal=false |
| 主机密钥 | 新增 Pending / Mismatch / Rejected 三类 typed error；pending 按地址去重，可多 Session 等待 |
| 纯代理出口 | 不再一构建就显示 ready；启动时做 SOCKS5 握手探测，增加 `exit-unverified`/`degraded` 状态 |
| Session 生命周期 | `Acquire/Release` 引用计数 + `Retry/Stop`；failed/waiting 不阻止编辑 |
| 旧 UI 过渡 | M38 只做内核并测试，不切换主运行时；M39 统一切换页面/消费者并移除旧 tunnel |
| 秘密 | 新 View 全部剥离密码；旧 `tunnel:list` 的 Chain 密码也要在 M38 修掉 |

---

## 1. 术语与不变量

| 术语 | 职责 | 不负责 |
|---|---|---|
| Server | SSH 连接、认证、known_hosts、可作为中间跳或出口 | 不保存转发规则、不保存浏览器身份 |
| Proxy | SOCKS5 连接、认证、可作为中间跳或出口 | 不保存转发规则、不保存浏览器身份 |
| Route | 有序组合 Server/Proxy，描述“怎么走” | 不拥有连接、不拥有浏览器 |
| Forward | 本机监听 + 固定远端目标；绑定 Server | 不是 Route 的一跳；没有独立出口链 |
| Browser | 独立 WebView2 身份 + 站点/白名单/窗口/会话；绑定 Route | 不拥有服务器连接；不按站点拆分进程 |

不变量：

- **I1 浏览器隔离**：一个 Browser = 一个 browserhost 进程 + 一个 WebView2 Environment/Profile + 一个任务栏身份。A/B 浏览器互不共享进程、Cookie、代理、缓存。
- **I2 fail-closed**：浏览器外部 HTTP(S)/WebSocket 只能走自己的 Route；Route 未就绪、无 Route、代理未启动都直接失败。转发同理，不回退直连。**例外**：站点显式开启 WebRTC 时，非代理 UDP 可能绕过 Route；这是现有 opt-in 行为，是否强制收紧见 §14。
- **I3 Route 非空**：Route 实体至少有 1 跳；浏览器 Route 为空表示本地-only。
- **I4 首跳入口**：只有 Route 首跳的 `UpstreamRouteID` 会被展开；中间跳的入口链不参与，UI 必须提示。
- **I5 转发不是跳**：Forward 绑定 Server，目标固定；它不参与 Route 组合。
- **I6 秘密不外泄**：Server 密码/私钥口令、Proxy 密码只存在于加密 store；View、事件、日志、诊断结果都不包含秘密。
- **I7 数据兼容**：不删除/不改名旧持久化字段；v2 数据可读；迁移前有 `.pre-route.bak`；旧版本降级后仍能读取旧字段。
- **I8 引用完整性**：所有引用图（包括中间跳休眠的入口链）无循环、无悬空、显式 hop ≤ 8、展开 hop ≤ 12。
- **I9 身份键**：浏览器 Profile 目录、AUMID、会话、窗口位置、白名单统一由 `BrowserIdentity` 派生；迁移后的 Browser.ID 等于旧隧道 ID，从而保留原身份。`Browser.ID` 是逻辑键；hostKey/WebView identity 对本地浏览器允许不同。
- **I10 本地转发旁路**：转发监听在 `127.0.0.1`，不属于 Route 出口；浏览器只允许访问其 Route 中 Server 的**正在运行**的转发端口。

---

## 2. 数据模型（schema v3）

### 2.1 新实体

```go
type Server struct {
    ID              string `json:"id"`
    Name            string `json:"name"`
    Host            string `json:"host"`
    Port            int    `json:"port"`
    User            string `json:"user"`
    AuthType        string `json:"authType"` // password | key
    Password        string `json:"password,omitempty"`
    KeyPath         string `json:"keyPath,omitempty"`
    KeyPassphrase   string `json:"keyPassphrase,omitempty"`
    UpstreamRouteID string `json:"upstreamRouteId,omitempty"`
    LegacyTunnelID  string `json:"legacyTunnelId,omitempty"`
}

type Proxy struct {
    ID              string `json:"id"`
    Name            string `json:"name"`
    Type            string `json:"type"` // socks5（本期只支持 socks5）
    Host            string `json:"host"`
    Port            int    `json:"port"`
    Username        string `json:"username,omitempty"`
    Password        string `json:"password,omitempty"`
    UpstreamRouteID string `json:"upstreamRouteId,omitempty"`
    LegacySavedID   string `json:"legacySavedProxyId,omitempty"`
}

type RouteHop struct {
    Kind string `json:"kind"` // server | proxy
    ID   string `json:"id"`
}

type Route struct {
    ID             string     `json:"id"`
    Name           string     `json:"name"`
    Hops           []RouteHop `json:"hops"`
    LegacyTunnelID string     `json:"legacyTunnelId,omitempty"`
}

type ForwardRule struct {
    ID             string `json:"id"`
    Name           string `json:"name,omitempty"`
    ServerID       string `json:"serverId"`
    LocalPort      int    `json:"localPort"`
    RemoteHost     string `json:"remoteHost"`
    RemotePort     int    `json:"remotePort"`
    AutoStart      bool   `json:"autoStart,omitempty"`
    LegacyTunnelID string `json:"legacyTunnelId,omitempty"`
}

type Browser struct {
    ID             string `json:"id"`
    Name           string `json:"name"`
    RouteID        string `json:"routeId,omitempty"` // 空 = 本地-only
    LegacyTunnelID string `json:"legacyTunnelId,omitempty"`
}
```

### 2.2 State 增量

```go
type State struct {
    Version int `json:"version"` // 3

    // 旧字段全部保留，不删不改名。
    Profiles         []Profile                `json:"profiles"`
    Sites            []Site                   `json:"sites,omitempty"`
    Credentials      []Credential             `json:"credentials,omitempty"`
    SavedProxies     []SavedProxy             `json:"savedProxies,omitempty"`
    Vault            VaultSecurity            `json:"vault,omitempty"`
    Settings         Settings                 `json:"settings,omitempty"`
    KnownHosts       map[string]string        `json:"knownHosts,omitempty"`
    TunnelWhitelists map[string][]string      `json:"tunnelWhitelists,omitempty"` // 键改为 Browser.ID
    TunnelWindows    map[string]WindowPlacement `json:"tunnelWindows,omitempty"`  // 键改为 Browser.ID

    // v3 增量
    Servers      []Server      `json:"servers,omitempty"`
    Proxies      []Proxy       `json:"proxies,omitempty"`
    Routes       []Route       `json:"routes,omitempty"`
    ForwardRules []ForwardRule `json:"forwardRules,omitempty"`
    Browsers     []Browser     `json:"browsers,omitempty"`

    // RouteSchema 是迁移标记：0/缺失 = 尚未迁移，1 = 已迁移。
    // 旧版本 struct 不含此字段，降级保存会丢弃它，因此再次升级仍能触发迁移。
    RouteSchema int `json:"routeSchema,omitempty"`
}
```

说明：

- `TunnelWhitelists` / `TunnelWindows` 的 JSON 名称保持不变；语义改为“以 Browser.ID 为键”。迁移后的 Browser.ID = 旧隧道 ID，旧键继续有效。
- `Site` 增加可选字段：

```go
type Site struct {
    // ...原有字段保持不变...
    TunnelID  string `json:"tunnelId"`            // 旧字段；迁移浏览器继续写这个值
    BrowserID string `json:"browserId,omitempty"` // 新字段；有效归属 = BrowserID || TunnelID
}

func SiteBrowserID(site Site) string {
    if site.BrowserID != "" { return site.BrowserID }
    return site.TunnelID
}
```

- 新站点写值策略：迁移浏览器（`Browser.ID == 旧隧道 ID`）继续写 `TunnelID = Browser.ID`，保证旧版本仍能看到；全新 `brw_` 浏览器写 `TunnelID = ""`、`BrowserID = brw_...`。旧版本会把它当作未绑定站点，这是新功能降级的已知边界。
- `Profile`、`SavedProxy`、`Credential` 原样保留；它们是降级兼容和迁移来源，不作为新运行时的事实来源。
- `RouteSchema` 必须被 `cloneState` 复制；迁移触发条件只看它，不看 `Version`。

### 2.3 浏览器身份映射

```go
type BrowserIdentity struct {
    ID              string // 逻辑键：白名单/窗口/会话/站点归属
    HostKey         string // browserhost 槽位键 / TaskbarID
    DataDirKey      string // data/webview2-browser/hosts/<key>
    WebViewIdentity string // profileKey 的 identity
    AllowExternal   bool
}

func IdentityFor(b Browser) BrowserIdentity {
    if b.ID == LocalBrowserID { // "__local__"
        return BrowserIdentity{
            ID: b.ID, HostKey: "", DataDirKey: "default",
            WebViewIdentity: "", AllowExternal: false,
        }
    }
    return BrowserIdentity{
        ID: b.ID, HostKey: b.ID, DataDirKey: browserHostDirKey(b.ID),
        WebViewIdentity: b.ID, AllowExternal: b.RouteID != "",
    }
}
```

- `browserHostDirKey` 已自带 `browserhost:` 前缀，调用时只传 hostKey，禁止再拼前缀。
- `browserpasswords` 的 `hostDirKey` 必须与上表一致：hostKey 为空 → `default`；非空 → `browserHostDirKey(hostKey)`。
- 迁移隧道浏览器：`Browser.ID = 旧隧道 ID`，HostKey/WebViewIdentity/TaskbarID 全部与 M37 相同。
- 本地浏览器：保留 `hosts/default`、空 identity、按站点 profile、无任务栏身份；`AllowExternal` 按 `RouteID == ""` 判断，而不是 hostKey。
- 逻辑键统一用 `Browser.ID`；本地为 `__local__`，旧数据中若存在空键白名单/窗口，迁移时复制到 `__local__`。

### 2.4 ID 规则

| 实体 | 新 ID | 迁移 ID |
|---|---|---|
| Server | `srv_<uuid>` | `srv-<tunnelID>` |
| Proxy | `pxy_<uuid>` | `pxy-<tunnelID>-<hopIndex>`；SavedProxy → `pxy-saved-<savedID>` |
| Route | `rte_<uuid>` | `rte-<tunnelID>-entry`、`rte-<tunnelID>-browser` |
| ForwardRule | `fwd_<uuid>` | `fwd-<tunnelID>-<forwardIndex>` |
| Browser | `brw_<uuid>` | `<tunnelID>`（保留身份） |
| 本地浏览器 | `__local__` | 旧空 TunnelID 站点归入 `__local__` |

ID 一旦生成不可修改；实体改名不影响 ID。

### 2.5 Store API（v3 需要新增的签名）

```go
func (s *Store) Servers() []Server
func (s *Store) PutServer(Server) error
func (s *Store) DeleteServer(id string) error

func (s *Store) Proxies() []Proxy
func (s *Store) PutProxy(Proxy) error
func (s *Store) DeleteProxy(id string) error

func (s *Store) Routes() []Route
func (s *Store) PutRoute(Route) error
func (s *Store) DeleteRoute(id string) error

func (s *Store) ForwardRules() []ForwardRule
func (s *Store) PutForwardRule(ForwardRule) error
func (s *Store) DeleteForwardRule(id string) error

func (s *Store) Browsers() []Browser
func (s *Store) PutBrowser(Browser) error
func (s *Store) DeleteBrowser(id string) error

func (s *Store) BrowserWhitelist(browserID string) []string
func (s *Store) SetBrowserWhitelist(browserID string, hosts []string) error
func (s *Store) BrowserWindowPlacement(browserID string) (WindowPlacement, bool)
func (s *Store) SetBrowserWindowPlacement(browserID string, p WindowPlacement) error

func (s *Store) MigrateRoutes() (RouteMigrationReport, error)
func (s *Store) Flush() error
```

- 所有 getter 返回深拷贝；`Put*` 也复制输入，避免调用方与 store 共享底层数组。
- `cloneState` 必须深拷贝：`Profiles[].Forwards/Chain`、`Sites[].AllowHosts/AllowedPermissions`、`Routes[].Hops`、所有新切片、`RouteSchema`。
- `MigrateRoutes` 只做内存迁移和校验报告；`Flush` 负责落盘。
- 旧 `TunnelWhitelist/SetTunnelWhitelist` 保留为兼容包装，内部改用 `SiteBrowserID`。

---

## 3. Route 展开规则

### 3.1 方向与示例

```text
Route [S]      : 本机 → S.入口链… → S → 目标
Route [P]      : 本机 → P.入口链… → P → 目标
Route [P, S]   : 本机 → P.入口链… → P → S → 目标
Route [S, P]   : 本机 → S.入口链… → S → P → 目标（P 是出口）
Route [S1, S2] : 本机 → S1.入口链… → S1 → S2 → 目标（S2 的入口链不参与）
```

入口链路描述“从本机怎么到达这个节点”。节点一旦在 Route 中间，到达它的起点就是上一跳，不再使用它面向本机的入口链路。这样 Route 的显式顺序就是唯一事实。

### 3.2 展开 API 与伪代码

```go
const (
    MaxExplicitHops = 8
    MaxExpandedHops = 12 // 兼容旧数据里多层入口链；新建 Route 仍按 8 跳引导
)

type Resolver interface {
    Route(id string) (Route, bool)
    Server(id string) (Server, bool)
    Proxy(id string) (Proxy, bool)
}

type ExpandedHop struct {
    Kind          string // server | proxy
    ID            string
    OriginRouteID string // 当前正在展开的 Route ID
    Depth         int    // 0 = 顶层，1+ = 首跳入口链
    Inserted      bool   // Depth > 0
    Index         int    // 展开后的序号
}

func ExpandRoute(route Route, r Resolver) ([]ExpandedHop, []Warning, error)
func ExpandRouteID(routeID string, r Resolver) ([]ExpandedHop, []Warning, error)
func ExpandServer(serverID string, r Resolver) ([]ExpandedHop, []Warning, error) // 合成 [Server]
```

伪代码：

```go
func ExpandRoute(route Route, r Resolver) (out []ExpandedHop, warnings []Warning, err error) {
    if len(route.Hops) == 0 { return nil, nil, ErrEmptyRoute{ID: route.ID} }
    // 显式 8 跳是保存规则，不是展开规则；迁移来源允许 >8 但必须 ≤ MaxExpandedHops。
    stack := []string{}

    var walk func(cur Route, depth int) error
    walk = func(cur Route, depth int) error {
        if contains(stack, cur.ID) { return ErrCycle{Path: append(stack, cur.ID)} }
        stack = append(stack, cur.ID)
        defer func() { stack = stack[:len(stack)-1] }()

        for i, hop := range cur.Hops {
            entity, ok := resolve(r, hop) // kind 必须匹配，引用必须存在
            if !ok { return ErrMissingEntity{RouteID: cur.ID, Hop: hop} }

            // 只有当前 Route 的首跳展开它自己的入口链。
            if i == 0 && entity.UpstreamRouteID != "" {
                upstream, ok := r.Route(entity.UpstreamRouteID)
                if !ok { return ErrMissingRoute{ID: entity.UpstreamRouteID} }
                if err := walk(upstream, depth+1); err != nil { return err }
            }

            // 中间跳有入口链：警告，不展开。
            if i > 0 && entity.UpstreamRouteID != "" {
                warnings = append(warnings, Warning{
                    Kind: "ignored-entry", RouteID: cur.ID, HopIndex: i, EntityID: entity.ID,
                    Message: "该节点的入口链在本 Route 中未使用；如需使用，请把入口链节点显式加入 Route。",
                })
            }

            out = append(out, ExpandedHop{
                Kind: hop.Kind, ID: hop.ID, OriginRouteID: cur.ID,
                Depth: depth, Inserted: depth > 0, Index: len(out),
            })
            if len(out) > MaxExpandedHops {
                return ErrTooDeep{Limit: MaxExpandedHops, Path: append([]string(nil), stack...)}
            }
        }
        return nil
    }

    if err := walk(route, 0); err != nil { return nil, warnings, err }
    return out, warnings, nil
}
```

- **循环检测**：栈里是 Route ID；`UpstreamRouteID` 最终都通过 `walk` 展开，A→B→A 一定被发现。
- **悬空引用**：Route hop 实体不存在、`UpstreamRouteID` 指向不存在的 Route，都是错误。
- **休眠循环**：保存 Server/Proxy/Route 时，除展开校验外，还要对**全量引用图**做一次 DFS（Route→hop 实体→UpstreamRouteID），把中间跳的休眠入口链也纳入循环/悬空检查。
- **重复节点**：允许同一实体出现多次（会产生多段连接），返回 warning；编辑器标黄。
- **深度**：显式 hop ≤ 8；展开 hop ≤ 12。迁移来源的 Route 允许超过 8 个显式 hop 但 ≤ 12 个展开 hop；超过 12 标记 `legacy-over-limit`，运行时拒绝启动并在编辑器提示修复。
- **纯代理定义**：按**展开后的 hop** 是否包含 Server 判断；`[P]` 若 P 的入口链里有 Server，则不是纯代理。

### 3.3 校验规则

| 对象 | 规则 |
|---|---|
| Server | host 非空且为裸主机/IP（不许 scheme/userinfo）；port 1–65535；user 非空；authType ∈ {password,key}；password/key 有效；UpstreamRouteID 存在且不形成循环 |
| Proxy | type=socks5；host 裸主机/IP；port 1–65535；UpstreamRouteID 存在且不形成循环 |
| Route | 非空；新建/编辑显式 hop ≤ 8；展开 ≤ 12（迁移来源可豁免显式 8 跳，但仍需 ≤12 展开）；每个 hop kind 合法、引用存在；无循环、无悬空 |
| ForwardRule | Server 存在；localPort 1–65535；remoteHost 非空；remotePort 1–65535；全局 localPort 不重复（迁移遗留冲突除外，启动时报错） |
| Browser | ID 不可变；RouteID 为空或存在且可展开；打开时不允许改 Route |
| Site | `SiteBrowserID` 必须指向存在的 Browser（或空 → `__local__`）；loopback URL 必须属于该 Browser 的本地源 |

**保存 Server/Proxy/Route/Forward 时，必须展开所有引用它的 Route/Browser**，防止“修改 Server 入口链导致已有 Route 超深/循环”绕过校验。

错误分类：

- 配置/引用/循环/深度：`domain.ErrConfig`，不重试。
- 网络/代理拨号：`domain.ErrNetwork`，按策略重试。
- SSH 认证：`domain.ErrAuth`，不重试。
- 主机密钥：`domain.ErrHostKey` + typed 子错误；首次未知等待确认，不匹配/拒绝失败。
- 本地端口占用：`domain.ErrPortInUse`，该转发启动失败，不影响其他转发。

---

## 4. 运行时编排

### 4.1 所有权与会话键

| 消费者 | Session Key | 使用的 Route | 启动时机 | 停止时机 |
|---|---|---|---|---|
| Browser | `brw:<browserID>` | `Browser.RouteID` | 浏览器宿主启动 / 第一个标签打开 | 浏览器关闭、空闲回收、删除、改 Route |
| ForwardGroup | `fwd:<serverID>` | 合成 `[Server]` | 第一条转发启动（含 AutoStart） | 最后一条转发停止 |

- **v1 不做跨消费者共享**：浏览器和转发各自建 Session；同一 ForwardGroup 内共享。
- 同一 Browser 内所有标签共享一条 Session。
- Session 由 `route.Manager.Acquire/Release` 管理引用计数；消费者不直接 new/stop。

### 4.2 稳定 HopRuntime（修正阻塞点 1）

关键设计：**整条链只构建一次，每个 Server 跳是一个稳定 dialer；重连只替换跳内部的 `*ssh.Client`，不重建下游 wrapper，也不替换 `session.dialer`。**

```go
type hopRuntime struct {
    cfg  HopConfig
    base chain.Dialer // 上一跳的稳定 dialer；首跳为 Direct

    mu        sync.RWMutex
    client    *ssh.Client // 仅 server 跳
    clientGen uint64
    state     HopState
    lastErr   error
    retryAt   time.Time
    socks     *chain.SOCKS5 // 仅 proxy 跳；Base 指向上一跳稳定 dialer
}

func (h *hopRuntime) DialContext(ctx context.Context, network, addr string) (net.Conn, error) {
    switch h.cfg.Kind {
    case "server":
        h.mu.RLock()
        client, gen, state := h.client, h.clientGen, h.state
        h.mu.RUnlock()
        if client == nil || state != HopReady {
            return nil, ErrRouteNotReady{Hop: h.cfg}
        }
        conn, err := cancellableDial(ctx, func() (net.Conn, error) {
            return client.Dial(network, addr)
        })
        if err != nil {
            return nil, &HopError{Index: h.cfg.Index, Kind: h.cfg.Kind, ID: h.cfg.ID, Name: h.cfg.Name, Err: err}
        }
        h.mu.RLock()
        changed := h.clientGen != gen
        h.mu.RUnlock()
        if changed {
            _ = conn.Close()
            return nil, ErrRouteNotReady{Hop: h.cfg}
        }
        return conn, nil
    case "proxy":
        return h.socks.DialContext(ctx, network, addr)
    }
    return nil, ErrConfig
}
```

构建：

```text
base := chain.Direct{}
for each hop in expanded:
    switch hop.Kind:
    case "server":
        h := newHopRuntime(hop, base)
        h.ensure(ctx)                 // SSH 握手/认证；失败按状态机处理
        base = h                      // 稳定 dialer
    case "proxy":
        h := newHopRuntime(hop, base)
        h.socks = &chain.SOCKS5{Base: base, ProxyAddr: hop.Address, ...}
        base = h                      // 稳定 dialer
session.dialer = base
```

为什么这能解决重连：

- `[S1, S2]`：S2 的 `base` 指向 S1 的稳定 dialer。S1 断开重连后，S1 内部的 `client` 被替换；S2 的 `base` 仍然指向 S1 的同一个 hopRuntime，下一次 `ensure`/拨号自动使用新 client。S2 自己的旧 client 必须被关闭并重新 `ensure`，但它不需要重建 wrapper。
- `[S1, P, S2]`：P 的 `SOCKS5.Base` 指向 S1 的稳定 dialer；S2 的 base 指向 P 的稳定 dialer。S1 重连后，S2 重新 `ensure` 时会通过 P 重新走 S1 的新 client。
- `[S1, P]`：P 是最后一跳，每次目标拨号都通过 S1 的稳定 dialer 重新建流；S1 重连后自然使用新 client。
- `[P1, P2]`：没有常驻连接；每次拨号都从 Direct 重新走完整 SOCKS5 链。

重连顺序：

1. 某个 Server 跳的 `client.Wait()` 返回；
2. 标记该跳及所有下游 Server 跳为 down；
3. 逆序关闭下游 client（最后一跳 → 失败跳）；
4. 上游仍然健康的跳保留；
5. 从失败跳开始 `ensure`；Proxy 跳不需要重建；
6. 全部成功后 Session 回到 ready；`session.dialer` 始终是同一个稳定对象。

### 4.3 状态机

Session：

```text
idle → connecting → ready
connecting → waiting-hostkey → connecting（确认后）
connecting → retrying → connecting（网络退避）
connecting → failed（认证/配置/指纹不匹配/用户拒绝）
ready → retrying（常驻 SSH 断开）
ready → degraded（最后一跳 Proxy 探测/拨号失败；非认证错误）
degraded → ready（下一次拨号/探测成功）
any → stopped
```

Hop：

```text
Server: pending → connecting → ready
                         → waiting-hostkey
                         → retrying
                         → failed
Proxy : pending → connecting → ready（配置有效）
                         → exit-unverified（握手探测成功，但尚无真实目标 CONNECT）
                         → degraded（网络失败）
                         → failed（认证/配置错误）
```

规则：

- 纯代理（展开后无 Server）在启动时对**最后一跳**做一次 SOCKS5 握手探测（TCP + greeting/auth，不 CONNECT）：
  - 成功 → ready，出口标记 `exit-unverified`；
  - 网络失败 → degraded，5s/10s/30s/60s 退避重探；
  - 认证/配置失败 → failed，不重试；
  - 第一次真实目标 CONNECT 成功后清除 `exit-unverified`。
- 最后一跳是 Proxy 且前面有 Server：Server 链建立后，对最后一跳做同样的握手探测；失败按上面的规则处理。中间 Proxy 不单独探测，由下一跳 Server 的 `ensure` 实际验证。
- 最后一跳是 Server：SSH 握手/认证成功即 ready；出口能力由 `direct-tcpip` 提供。
- 目标拨号遇到 `ErrAuth`/`ErrConfig` 且发生在最后一跳 Proxy：Session 升为 failed，状态栏显示错误。
- 重试：初始 1s，×2，上限 60s，±20% 抖动；连接稳定 60s 后才重置（FR-A8，M45 对齐）。
- 超时：单跳 SSH 连接 15s；单次完整连接预算 `min(180s, 15s × 展开跳数)`；`waiting-hostkey` 暂停预算和退避，确认后继续。
- 认证失败、配置错误、指纹不匹配、用户拒绝：failed，不自动重试。
- 纯代理 Route 的 degraded 不影响已有成功连接；新连接失败时浏览器显示断线页。

### 4.4 主机密钥（修正）

新增 `internal/sshauth`，定义可区分错误：

```go
var (
    ErrHostKeyPending  = errors.New("host key pending")
    ErrHostKeyRejected = errors.New("host key rejected")
    ErrHostKeyMismatch = errors.New("host key mismatch")
)

type HostKeyPendingError struct {
    Address     string
    Fingerprint string
    ServerID    string
}
func (e *HostKeyPendingError) Error() string { ... }
func (e *HostKeyPendingError) Unwrap() error { return ErrHostKeyPending }
```

- `sshclient.Connect` 把 callback 错误包成 `domain.ErrHostKey`，但保留 `%w`；Session 用 `errors.Is(err, ErrHostKeyPending)` 区分，先于 `domain.Fatal` 判断。
- `sshauth.Service`：
  - known_hosts 读写接口 `KnownHostStore`（`KnownHost(host) ([]byte,bool)`、`SetKnownHost(host, []byte) error`），由 `profile.Store` 实现。
  - pending 按 `address` 去重，保存**第一把 key**、fingerprint、引用它的 Server/Session。
  - 确认：用 pending 中的 key 重新计算指纹，常量时间比较提交值；写入 known_hosts；解锁后通知所有等待该地址的 Session `Retry()`。
  - 拒绝：通知所有等待者失败。
  - pending 期间收到**不同 key**：返回 `HostKeyMismatch`，不覆盖 pending、不弹第二个提示。
  - pending TTL 10 分钟；无等待者时清理。
  - 锁是叶子锁：Confirm/Reject 在锁内只快照，解锁后再通知。
- 服务器页提供“重置已知指纹”动作（二次确认），用于服务器正常换钥后的恢复；重置后下次连接重新走首次确认。
- 事件 `server:hostkey` 载荷：`{serverIds, address, fingerprint, refs}`；前端用队列/列表展示，不再用单个全局弹窗互相覆盖。
- 诊断/测试复用同一 `sshauth`，禁止 `InsecureIgnoreHostKey`；首次未知返回“等待确认”的测试结果，不写 known_hosts。

### 4.5 Session 注册表与生命周期（修正）

```go
func (m *route.Manager) Acquire(key string, cfg SessionConfig) (*Session, error)
func (m *route.Manager) Release(key string)
func (s *Session) Retry()
func (s *Session) Stop()
func (s *Session) Status() Status
```

- `Acquire` 在同一把锁内：查找 → refs++ → 必要时创建；创建后解锁再启动，避免网络 I/O 持锁。
- Session 内部用 `startOnce` 保证只启动一次；创建后、启动前就放入注册表，其他 `Acquire` 复用同一实例。
- `Release`：refs--；为 0 时从注册表移除，解锁后 `Stop()`。
- 消费者崩溃/关闭必须 `Release`；空闲回收是兜底，不是唯一释放路径。
- `Retry` 用于 failed/waiting 状态的手动重试；`Stop` 立即释放所有连接。
- **编辑保护只阻止有 `connecting/ready/retrying/degraded` Session 的实体**；`failed/waiting-hostkey` 不阻止编辑，用户可以先改配置再 Retry。
- 浏览器关闭、删除、改 Route 时立即 `Release`/`Stop` 对应 Session 和代理，不等 60s 空闲计时器。

### 4.6 目标拨号与错误归因

- `Session.DialContext` 只在 `ready` / `degraded` 时允许调用最后一跳的稳定 dialer；`connecting/retrying/waiting-hostkey/failed/stopped` 返回 `ErrRouteNotReady`。degraded 仍允许拨号，让一次真实目标连接有机会把出口恢复为 ready。
- 每一跳的 dialer 包装 `HopError{Index, Kind, ID, Name, Err}`，保留 `Unwrap`；诊断能区分“本跳失败”和“下游失败”。
- `cancellableDial(ctx, fn)`：ctx 取消时继续在后台等待 `fn` 返回，若 conn 非 nil 立即 Close；避免 SSH channel 泄漏。SOCKS5 握手期间监听 ctx.Done 并关闭 conn。
- 任何情况下都不调用 `chain.Direct` 作为回退；首跳才允许 Direct 作为 base，后续 hop 的 base 必须非 nil，否则 `ErrConfig`。
- `browserhost.StartWithOptions` 在非显式 offline 模式下拒绝空 `ProxyAddr`，返回错误而不是直连。

### 4.7 并发与锁

- 锁顺序：`browserMu` → `route.Manager.mu` → `Session.mu` → `hopRuntime.mu`；禁止反向。
- `profile.Store` 锁只做内存拷贝/落盘，不持锁做网络 I/O。
- `sshauth` 锁是叶子锁；确认/拒绝通知在解锁后发出。
- 状态回调在解锁后调用，不得重入同一 Session。
- 配置快照：启动 Session 时复制实体字段和秘密；运行中编辑实体不会热切换。

### 4.8 停止顺序

1. 消费者先停：浏览器宿主关闭 / 转发监听关闭。
2. `Release` Session；refs=0 时标记 stopped，取消 supervisor。
3. 逆序关闭 Server 客户端（最后一跳 → 第一跳）。
4. 等待 goroutine 退出。
5. 关闭 loopback 代理监听。

应用退出：

```text
释放所有服务器会话（srv:<id>）
→ 停止所有 ForwardGroup（关监听 + Release）
→ 停止所有 Browser Session（关宿主 + Release）
→ 停止剩余 Session
→ store.Close()
```

---

## 5. 转发编排

### 5.1 ForwardGroup

```text
ForwardGroup(serverID)
  ├─ session: route.Session（key = fwd:<serverID>，Acquire/Release）
  ├─ forwarders: map[forwardRuleID]*forward.Forwarder
  └─ traffic: 每个 ForwardRule 独立计数，Server 汇总
```

启动：

1. `Acquire` Session（后台连接，不阻塞监听）。
2. 为每条 ForwardRule 启动 `forward.Forwarder`，Dialer 使用 `group.sessionDialer`（稳定 facade，内部解析当前 Session）。
3. 监听失败（端口占用）只让该条规则失败，其他规则继续；错误包含端口和冲突规则名。
4. 所有规则都启动失败时 `Release` Session。

停止：

1. 关闭该条 Forwarder 的监听和活动连接。
2. 若该 Server 已无运行中的 Forwarder，`Release` Session。

### 5.2 AutoStart

- `ForwardRule.AutoStart` 为 true 的规则在应用启动时自动启动。
- 迁移映射：`Profile.AutoConnectOnNextStart` → 该隧道所有转发的 `AutoStart`。
- 全局 `AutoConnectOnLaunch` 仍是总开关。
- 浏览器打开不会自动启动转发；转发也不会因为浏览器打开而启动。
- 退出时不写回运行状态（M45 起）：`AutoStart` 只由转发配置维护，手动启动/停止不改变它。设置页「启动后自动连接」是总开关，关闭时服务器与转发都不自动启动。
- 运行中的 ForwardRule 不允许编辑端口/目标/Server；先停止再改。
- 服务器停止闸门（M45.1）：`route.Manager` 维护被停止服务器集合；会话连接 Server hop 前检查，停止时关闭经过该服务器的 hop 并进入重试，启动时唤醒重连。未显式停止过的服务器不设闸。

### 5.3 本地端口冲突

- 保存时全局检查 `LocalPort` 重复，重复则拒绝。
- 迁移可能带来历史重复；迁移不阻止，UI 标红，启动时 `ErrPortInUse` 明确报错。
- 转发监听跨 Session 重连保持；`forward.Forwarder` 的 Accept 错误要区分临时/永久：临时退避重试，永久关闭 listener、标记该转发失败并上报 `forward:status`，避免忙循环。

### 5.4 转发路径

```text
本机 127.0.0.1:<localPort>
  → ExpandServer(serverID)
  → Server 的入口链（如有）
  → Server
  → RemoteHost:RemotePort（由 Server 侧解析/访问）
```

- 转发没有独立出口链；出口固定为绑定 Server。若未来需要“服务器 → 代理 → 固定目标”，另立转发类型。
- Session 未就绪时监听保持打开，连接直接失败（fail-closed），不直连。

---

## 6. 浏览器编排

### 6.1 身份与目录

- 使用 §2.3 的 `IdentityFor(Browser)`，禁止各处自行拼公式。
- 迁移隧道浏览器：`Browser.ID = 旧隧道 ID`，HostKey/DataDirKey/WebViewIdentity/TaskbarID 与 M37 完全一致。
- 本地浏览器：`Browser.ID="__local__"`，HostKey=""，DataDirKey="default"，WebViewIdentity=""，TaskbarID=""。
- 逻辑键（白名单/窗口/会话/站点）统一 `Browser.ID`；本地为 `__local__`。
- `AllowExternal` 按 `Browser.RouteID != ""` 判断。
- 黄金值测试：对固定隧道 ID，DataDirKey 与 profileKey 必须与 M37 相等；旧 `hosts/<hash>` 目录升级后仍能读出登录态和密码。

### 6.2 启动流程

```text
打开浏览器
  → 校验 Browser；RouteID 为空则 local-only
  → 启动/复用该浏览器的 loopback HTTP CONNECT 代理
  → 代理 Dialer 指向该浏览器的 RouteSession（Acquire）
  → 启动 Session（后台）
  → 启动 browserhost（proxy = 该浏览器代理；无 Route 用 127.0.0.1:1 死代理）
  → 打开起始页 / 指定站点标签
```

- 浏览器窗口先出现，Route 在后台连接；未就绪时页面失败并显示断线/重试页，ready 后自动重试。
- 每个 Browser 一个 loopback 代理；监听在 Session 重连期间保持稳定地址。
- 代理 fail-closed：白名单拒绝、Session 未就绪、代理未启动都不直连。
- 浏览器代理监听是随机端口；本机进程可信模型见 §14。

### 6.3 白名单与本地转发

- 浏览器代理白名单 = `BrowserWhitelist(Browser.ID)` + 该浏览器书签中的非 loopback 主机。
- `BrowserWhitelist` 合并 `TunnelWhitelists[Browser.ID]` 和有效归属为该浏览器的 `Site.AllowHosts`（旧字段兼容）。
- 浏览器允许的本地源 = **其展开 Route 中所有 Server 节点上正在运行的 ForwardRule 的实际监听端口**：
  - 只包含 `http://127.0.0.1:<port>` 与 `https://127.0.0.1:<port>`，不接受 `localhost`/`::1`；
  - 未运行的转发不允许；端口冲突失败的转发不允许；
  - 去重、排序；
  - 转发启动/停止/改端口时发事件，刷新已打开浏览器页面的 `LocalOrigins`；本地站点 URL 保存/打开时都校验。
- 起始页“本地转发”列出这些运行中的转发；“书签”列出该浏览器的站点。
- 本地转发不属于 Route 出口，只是本机监听；loopback 走代理旁路，由浏览器导航策略执行本地源 allowlist，`httpproxy` 不需要改造成 origin 代理。

**`SiteBrowserID` 必须贯穿所有消费者**（M39 切换时逐项改）：

```text
profile.Store: TunnelWhitelist / SetTunnelWhitelist（按有效归属合并/清空 AllowHosts）、Site 查询
main: tunnelAllowedHosts → browserAllowedHosts、homeDataForTunnel → homeDataForBrowser、
      siteForRequest、restoredTabOptions、sessionTabAllowed、siteViews、onSiteSave、onOpenBrowser
browser_hosts.go: 所有 tunnelID 参数 → browserID；browserTunnelHost/browserSites 映射
browser_session.go: 会话恢复/快照的键与站点匹配
tray.go / StatusBar: 活动浏览器统计
SitesPage / BrowsersPage: 站点归属、密码查看、白名单
```

任何读取站点归属的地方都不得直接比较 `site.TunnelID`，统一走 `SiteBrowserID`。

### 6.4 生命周期

- 打开：第一个标签/窗口打开时 `Acquire` Session。
- 关闭：浏览器窗口正常关闭后立即 `Release` Session 和代理，再启动 60s 空闲计时器关闭 browserhost；空闲回收只作为兜底。
- 崩溃恢复：browserhost 退出后自动重启（现有 3 次退避）；重启预算耗尽时，走同一回收路径停止代理和 Session，不留泄漏；空闲计时器要能处理 `host == nil`。
- 浏览器 Route 修改：打开时拒绝；关闭后修改时立即停止旧 Session/代理/计时器，下次打开新建 Session，避免 60s 内走旧链路。
- 浏览器删除：要求已关闭；立即停止 Session/代理；确认后删除站点/白名单/窗口/会话记录；Profile 文件默认保留，删除文件需要单独勾选。

### 6.5 状态与安全

- Session 状态映射到浏览器状态栏，协议向后兼容扩展：

| 内部状态 | wire 状态 | 浏览器显示 | 行为 |
|---|---|---|---|
| ready | connected | 已连接 | 自动重试断线页 |
| ready + exit-unverified | connected + message | 已连接（出口未验证） | 自动重试断线页；首次真实 CONNECT 成功后清除提示 |
| connecting | connecting | 连接中 | 显示连接中 |
| retrying | retrying | 重连中 | 显示断线页 |
| waiting-hostkey | waiting | 等待确认 | 显示等待卡片，不自动重试 |
| failed | failed | 连接失败 | 显示错误 + 手动重试 |
| stopped | stopped | 未连接 | 显示断线页 |
| degraded | retrying + message | 出口异常 | 显示断线页 + 错误 |

- `UpdateTunnelStatus` 保持字符串兼容；新增可选 `message/hopIndex/hopName/canRetry` 字段。`setStatus` 增加 waiting/failed 分支和标签。
- 错误包含跳序号和节点名称，例如“第 2 跳 代理 A：认证失败”。
- 主机密钥确认在主窗口服务器页完成；浏览器状态栏显示“等待确认服务器指纹”，fail-closed。
- 域名授权仍在浏览器窗口内完成；代理白名单是第二道门；WebSocket 仍由 fail-closed 代理兜底。
- 密码查看器按 `BrowserIdentity.HostKey` 定位 Profile；本地浏览器使用 `default` 目录/按站点 profile 的兼容路径。

### 6.6 本地-only 浏览器

- `Browser.RouteID == ""`：只允许 loopback，外部地址由导航策略和死代理双重阻断。
- 迁移时，旧数据中 `TunnelID == ""` 的站点归入 `Browser{ID:"__local__", Name:"本地浏览器"}`。
- 旧数据中 TunnelID 指向不存在的隧道：创建占位 `Browser{ID:<tunnelID>, Name:"未迁移浏览器 <id>", RouteID:""}`，保留原 Profile 目录，迁移报告列出；用户可后续绑定 Route，而不是静默并入本地。

---

## 7. 诊断、事件与秘密

### 7.1 测试

| 测试 | 行为 |
|---|---|
| 测试 Server | `ExpandServer(serverID)`，逐跳探测，最后 SSH 握手/认证；不建立本地监听 |
| 测试 Proxy | TCP + SOCKS5 握手探测；有探测目标时再 CONNECT |
| 测试 Route | 展开 Route，逐跳探测；每跳显示来源、地址、耗时、错误 |

- 每跳结果：

```go
type HopResult struct {
    Step          int
    Kind          string
    EntityID      string
    Name          string
    Address       string
    OriginRouteID string
    Inserted      bool
    OK            bool
    Error         string
    DurationMS    int64
}
```

- 最后一跳 Proxy 无探测目标：只验证 TCP + SOCKS5 握手/认证，标记“出口未验证”；不凭空访问外部站点。
- 主机密钥严格走 `sshauth`；首次未知返回“等待确认”，不写 known_hosts；禁止测试跳过校验。
- 结果不含密码、私钥、口令。

### 7.2 事件契约

所有 CRUD 用 requestId + ack，沿用 `requestWithAck`。核心事件：

| 请求 | 成功 | 失败 | 说明 |
|---|---|---|---|
| `server:list-request` | `server:list` | — | 不含秘密 |
| `server:save` | `server:saved` | `server:save-error` | 空密码 = 保留原密码 |
| `server:delete` | `server:deleted` | `server:delete-error` | 引用检查在后端 |
| `server:test` | `server:test-result` | 同左带 error | 60s 超时 |
| `server:hostkey-confirm` / `reject` | `server:hostkey-resolved` | `server:hostkey-error` | 载荷含 address/fingerprint/serverIds |
| `proxy:list/save/delete/test` | 对应 | 对应 | 不含密码 |
| `route:list-request` | `route:list` | — | 含展开摘要/警告 |
| `route:preview` | `route:preview-result` | `route:preview-error` | 编辑器唯一展开来源 |
| `route:save/delete/test` | 对应 | 对应 | 保存后广播 `route:list` |
| `forward:list-request` | `forward:list` | — | 含运行状态/流量 |
| `forward:save/delete/start/stop` | 对应 | 对应 | 运行中编辑拒绝 |
| `browser:list-request` | `browser:list` | — | 含路由/站点摘要 |
| `browser:save/delete/open` | 对应 | 对应 | 改 Route 需关闭 |
| `browser:route-status` | — | — | 每浏览器链路状态（避免复用 `browser:status` 聚合事件） |
| `site:save/delete` | 对应 | 对应 | 载荷改用 BrowserID |
| `browser:whitelist-save` | 对应 | 对应 | 清空 legacy AllowHosts |
| `ui:stop-all` | `ui:stop-all-done` | — | 停止所有 ForwardGroup + 关闭所有浏览器链路 |

- 长操作（测试、探测）超时 ≥ 60s；普通 CRUD 10s。
- `route:preview` 返回 `{expanded, warnings, error, hopIndex, hopID, kind}`；前端不复制展开算法。
- 日志来源前缀：`server[...]`、`proxy[...]`、`route[...]`、`forward[...]`、`browser[...]`；日志页增加对应筛选。

### 7.3 秘密剥离（修正）

- `ServerView`/`ProxyView`/`HopView` 不含 `Password`/`KeyPassphrase`；提供 `HasPassword`/`HasKey` 布尔。
- 旧 `tunnelmanager.View.Chain` 目前带 SOCKS5 密码：M38 改为 `ChainHopView`（无密码），后端 `Save` 对空密码按位置/主机匹配保留旧密码；加序列化测试断言所有下发事件 JSON 不出现 `password`/`keyPassphrase`。
- 日志写入统一走 redactor：不打印完整 URL（去 query 或只留 host）、不打印 userinfo、不打印密码/私钥；测试覆盖。
- `SessionConfig`/`HopConfig` 标记为禁止序列化，仅内存使用。

---

## 8. 持久化与迁移

### 8.1 迁移触发（修正）

- `schemaVersion = 3`。
- **触发条件是 `RouteSchema < 1`，不是 `Version < 3`**。旧版本 struct 不认识 `RouteSchema`，降级保存会丢弃它；再次升级时仍会触发迁移。
- `Open` 与 `OpenPortable` 共用 `bootstrapStore`：
  1. 打开 store（DPAPI 或便携解锁）；
  2. 若 `RouteSchema < 1`：写 `.pre-route.bak`（仅当不存在；原子写），执行 `MigrateRoutes`，设置 `RouteSchema=1`；
  3. `Flush()` 落盘；
  4. 初始化 route/forward/browser 运行时；
  5. 触发 Forward AutoStart。
- 迁移是增量的：不删除旧字段；即使 Flush 失败，旧数据仍在。
- `.pre-route.bak` 是迁移前的原始加密信封。DPAPI 模式直接可恢复；便携模式恢复它需要原主密码或恢复密钥，恢复后仍走便携解锁流程。
- `knownHosts` 不做结构迁移，键继续是 `host:port`；新 Server 复用同一地址的已知密钥。
- `.pre-route.bak` 加入 `profileBackupSuffixes` 和设置页备份列表。

### 8.2 迁移映射

对每个旧 `Profile P`（`RouteSchema==0` 时）：

| 新实体 | 映射 |
|---|---|
| Server | `srv-<P.ID>`；`Name=P.Name`；复制 host/port/user/auth/password/keyPath/passphrase；`LegacyTunnelID=P.ID` |
| Server 入口链 | 仅当至少映射出 1 个非 direct/空 hop 时创建 `rte-<P.ID>-entry`；`Name=P.Name+" 入口链"`；`Server.UpstreamRouteID` 指向它 |
| 入口链 hop：`tunnel` | `RouteHop{kind:"server", id:"srv-"+hop.TunnelID}`；TunnelID 为空则跳过并报告 |
| 入口链 hop：`socks5` | `Proxy{ID:"pxy-<P.ID>-<i>", Name:host:port, Type:"socks5", ...}`；`RouteHop{kind:"proxy", id:...}` |
| 入口链 hop：`direct/空` | 跳过 |
| 未知 hop 类型 | 跳过并记录迁移报告 |
| 浏览器 Route | `rte-<P.ID>-browser`，`Name=P.Name+" 浏览器链路"`，hops = `[{server, srv-<P.ID>}]` |
| Browser | `ID=P.ID`；`Name=P.Name`；`RouteID=rte-<P.ID>-browser`；`LegacyTunnelID=P.ID` |
| ForwardRule | 每条 `P.Forwards[j]` → `fwd-<P.ID>-<j>`；`Name="127.0.0.1:<local> → <remote>"`；`ServerID=srv-<P.ID>`；`AutoStart=P.AutoConnectOnNextStart` |
| Site | `TunnelID==P.ID` 且 `BrowserID==""` → `BrowserID=P.ID`；`TunnelID` 保留 |
| White list / Window | 键 `P.ID` 继续有效（Browser.ID 相同） |
| SavedProxy | 额外创建 `Proxy{ID:"pxy-saved-<sp.ID>", Name:sp.Name, LegacySavedID:sp.ID, ...}`；旧 `SavedProxies` 保留；迁移入口链不引用它 |
| 空 TunnelID 站点 | `Browser{ID:"__local__", Name:"本地浏览器", RouteID:""}`；`BrowserID="__local__"` |
| 悬空 TunnelID 站点 | 创建占位 `Browser{ID:<tunnelID>, Name:"未迁移浏览器 <id>", RouteID:""}`；`BrowserID=<tunnelID>`；报告 |
| 旧空键白名单/窗口 | 复制到 `__local__`（如存在） |

迁移顺序（纯内存构建，不经过保存校验）：

```text
Servers（先不带 UpstreamRouteID）
→ Proxies
→ Routes（entry + browser）
→ 回填 Server.UpstreamRouteID
→ Browsers
→ ForwardRules
→ Sites
→ 报告/校验
→ Flush
```

报告阶段允许 legacy 悬空/超深/端口冲突，只记录并在 UI 标红；不让迁移失败。

### 8.3 幂等与边界

- 每个实体按确定性 ID `Ensure`：存在则跳过，不覆盖用户编辑。
- `RouteSchema=1` 后不再自动迁移；用户删除的实体不会在普通重启后复活。
- 降级后旧版本保存会丢新字段和 `RouteSchema`；再次升级会按旧字段重新迁移。**已知边界**：降级期间在旧版本里删除/新增的隧道决定迁移结果；降级前在新版本里删除的实体，若旧版本仍保留其 Profile，重新升级会按旧数据重建。文档明确，不做墓碑双写。
- 迁移来源的 Route 若展开超过 12 跳，标记 `legacy-over-limit`，运行时拒绝启动，编辑器提示修复；不静默截断。
- 旧 `Chain` 全为 direct/空：不创建入口 Route，`UpstreamRouteID` 为空。

### 8.4 降级兼容

- 旧版本读取 `profiles / sites(tunnelId) / savedProxies / tunnelWhitelists / tunnelWindows / knownHosts`，行为不变。
- 新字段对旧版本是未知 JSON 字段，会被忽略；不会解析错误。
- 旧字段是迁移时的快照：升级后在新的 Server/Route/Forward 中的编辑不会自动回写旧字段；降级后看到迁移前配置，但完整可用。
- 旧版本保存会丢新字段；再次升级按旧字段重新迁移。这是双向兼容的边界，写入文档。
- 如果后续要求“降级也看到新编辑”，单独立项做旧字段镜像双写。

### 8.5 恢复备份

- `.pre-route.bak` 恢复后回到 v2 数据；下次启动 `RouteSchema` 缺失 → 重新迁移，结果确定。
- 恢复 v3 备份直接使用新实体。
- `applyPendingProfileRestore` 不变；恢复前写 `.pre-restore.bak`。
- `.pre-route.bak` 只在首次迁移时生成一次，避免降级回写时覆盖原始 v2 备份。

### 8.6 迁移测试数据

完整 v2 fixture：

- 隧道：无链、SOCKS5 入口链、已有隧道入口链、全 direct 入口链、嵌套入口链、未知 hop 类型；
- 转发：每隧道 1–2 条，含重复本地端口；
- 站点：普通、`allowHosts`、权限、WebRTC、空 TunnelID、悬空 TunnelID；
- 白名单、窗口、known_hosts、savedProxies、settings、credentials；
- 断言：旧字段语义不变；新实体数量和 ID 正确；Browser.ID=旧隧道 ID；ForwardRule.AutoStart 正确；幂等；`RouteSchema=1`；`.pre-route.bak` 只生成一次；v1→v3、便携 v2→v3、降级回写后再升级均覆盖。

---

## 9. 包与文件边界

### 9.1 新增

| 包/文件 | 职责 | 依赖 |
|---|---|---|
| `internal/route/model.go` | 实体、Kind、校验、`ExpandRoute`、`ExpandedHop`、warning | 仅标准库 |
| `internal/route/session.go` | `Session`、`hopRuntime`、稳定 dialer、状态机、重连、`DialContext` | `chain`、`sshclient`、`domain` |
| `internal/route/manager.go` | 实体快照、`Acquire/Release`、引用检查、诊断 | `route/model`、`profile` 小接口 |
| `internal/route/retry.go` | 重试策略（从 tunnel 抽出） | 标准库 |
| `internal/sshauth/service.go` | known_hosts、pending、typed host-key 错误、确认/拒绝广播 | `sshclient`、`KnownHostStore` |
| `internal/forwardgroup/group.go` | ForwardGroup、AutoStart、监听、流量、运行端口 | `route`、`forward` |
| `internal/browserproxy/proxy.go` | 每浏览器 loopback HTTP CONNECT 代理、白名单、allow-once | `httpproxy`、`browserpolicy` |
| `internal/profile/route_migration.go` | v2/v1 → v3 纯迁移 + 报告 | `profile`、`route` 类型 |
| `server_admin.go` / `route_admin.go` / `forward_admin.go` / `browser_admin.go` | 主进程事件/编排 | 上述包、Wails |
| `browser_identity.go` | `BrowserIdentity` 单一派生 + 黄金值测试 | `browserhost` 公式 |

### 9.2 复用

- `internal/chain`：`Dialer`、`Direct`、`SOCKS5` 不变；新增 `ProbeSOCKS5` 握手探测。
- `internal/sshclient`：`Connect`、`ClientDialer`、keepalive 不变；`ClientDialer` 改为 cancellable dial，避免取消泄漏。
- `internal/forward`：监听/双向复制/流量不变；由 ForwardGroup 管理。
- `internal/httpproxy`：loopback 代理不变；本地源 allowlist 在浏览器导航策略，不在代理。
- `internal/browserhost` / `browserclient` / `browserprotocol`：子进程和 WebView2 不变；`tunnelId` 继续作为浏览器 ID 的不透明传输字段；状态协议向后兼容扩展。
- `internal/browsersession`：文件结构不变；键改为 Browser.ID，字段名保留。
- `internal/profile`：扩展 CRUD、`RouteSchema`、`MigrateRoutes`、`Flush`、`SiteBrowserID`。
- `internal/tunnelmanager`/`internal/tunnel`：M38 保留并继续服务旧 UI；M39 切换后移除。

### 9.3 退役

- M39 移除 `tunnelmanager`/`tunnel` 运行路径、`tunnel_proxy.go`、`TunnelsPage`/`ChainsPage`/`SitesPage` 及旧向导组件。
- 旧包先保留一个里程碑用于对照测试，M39 收尾删除。

### 9.4 main.go

- 继续作为组合根；新 admin 文件遵循现有 `proxy_admin.go` / `tunnel_events.go` 拆分方式。
- M38 不切换主运行时；新包只被测试和内部诊断使用。
- M39 切换：`tunnels *tunnelmanager.Manager` → `routes *route.Manager`、`forwards *forwardgroup.Manager`、`sshauth *sshauth.Service`。
- 启动顺序：store → 迁移/Flush → sshauth → route manager → forward group → 浏览器会话恢复 → auto-start forwards。

---

## 10. UI、桌面壳与保留功能

### 10.1 导航

```text
服务器 | 代理 | 链路 | 转发 | 浏览器 | 日志 | 设置
```

- “隧道”字样从 UI 移除；内部旧字段名保留。
- 主窗口标题改为“山水”；副标题“安全链路与隐私浏览器”。

### 10.2 页面

| 页面 | 内容 |
|---|---|
| 服务器 | 列表/卡片；名称、host:port、认证方式、入口链路、活动会话、独立会话状态（无则回退聚合）、连接/停止；新建/编辑/测试/重置指纹/删除；引用提示（M45 起服务器可自动连接并手动启停） |
| 代理 | SOCKS5 列表；host:port、用户名、入口链路；新建/编辑/测试/删除；引用提示 |
| 链路 | Route 列表；展开预览；新建/编辑（Route 编辑器）；测试；引用提示；删除 |
| 转发 | 按 Server 分组；本地端口 → 远端、AutoStart、运行状态、流量；启动/停止；端口冲突提示 |
| 浏览器 | 浏览器卡片；绑定链路、打开、站点/书签、白名单、密码查看、删除；窗口位置只读提示 |
| 日志 | 新增 server/proxy/route/forward 来源；保留 tunnel 旧日志兼容 |
| 设置 | 保留现有功能：可移植密码库/恢复密钥、开机自启、关闭到托盘、默认登录态、自动连接、主题、Keepalive、备份列表（含 `.pre-route.bak`）、恢复、数据目录 |

### 10.3 保留功能清单（M39 重写页面必须保留）

- 设置：可移植主密码启用/关闭/改密/恢复密钥；开机自启；关闭到托盘；默认保持登录；自动连接；主题；Keepalive；日志导出；备份/恢复；打开数据目录。
- 浏览器：站点权限（摄像头/麦克风/定位/通知/剪贴板）、WebRTC 开关、登录态（inherit/persist/ephemeral）、宿主 PID/阻断统计、密码查看、书签/起始页、窗口位置恢复、会话恢复。
- 站点：名称、URL、所属浏览器、白名单、允许一次、删除确认。
- 桌面壳：托盘显示/隐藏/退出、关闭主窗口到托盘、退出确认、停止全部转发、状态栏计数（活动链路/转发/浏览器）、日志来源筛选。
- 文案：TitleBar/Sidebar/主窗口标题/browserhost 起始页与恢复提示中的“隧道”全部替换为“链路/转发/浏览器”；只改文案，不改 browserhost 协议字段。

### 10.4 迁移摘要

- 首次升级后显示一次性摘要（可关闭）：创建数量、警告、悬空站点、超深链路、重复端口、入口链警告。
- 提供跳转到对应页面的修复入口；不创建示例数据。
- 迁移报告 JSON 存内存/日志，不落明文敏感信息。

### 10.5 Route 编辑器

- **先交付有序列表**（上移/下移/删除/键盘），再加画布；画布不是唯一入口。
- 画布：底部节点池，拖入水平轨道；拖拽排序/拖出删除/插入指示；节点显示类型、名称、host:port、状态点、警告。
- 首跳显示“入口链”嵌套标签；点击编辑该节点的上游 Route。
- 中间节点有入口链：黄色徽标“入口链未使用”，提供“展开到本链路”按钮（显式复制，用户可见、可撤销）。
- 展开预览由后端 `route:preview` 返回；最后一跳标记“出口”；插入的入口 hop 用括号/浅色区分。
- 校验面板：空 Route、悬空引用、循环、超过 8 显式/12 展开、重复节点；错误阻止保存，警告允许保存。端口冲突不属于 Route 校验，放在转发页。
- 动画只做反馈（插入/排序/连线），尊重 `prefers-reduced-motion`；不持久化 x/y，只存有序 hop。
- 保存走 requestId + ack；后端重新校验，错误定位到具体 hop。

### 10.6 删除与引用

- 删除前展示引用列表；后端强制。
- 删除迁移来源的 Server 时，默认**不删除**旧 Profile（降级仍可用），需要单独确认才删除；删除 Browser/Forward 同理。
- 删除 Browser：确认后清理站点/白名单/窗口/会话记录；Profile 文件默认保留，删除文件需单独勾选。
- `ui:stop-all`：停止所有 ForwardGroup、关闭所有浏览器链路；不删除配置。

---

## 11. 测试计划

### 11.1 单元测试

- `internal/route`：
  - 单 Server / 单 Proxy / 纯代理 / 代理链；
  - 首跳入口链展开；
  - 中间跳入口链被忽略并 warning；
  - 循环（含休眠循环）、悬空、超过 8/12；
  - 重复节点 warning；
  - 合成 `ExpandServer`；
  - 全量引用图 DFS。
- `internal/profile`：
  - v2/v1 完整 fixture 迁移；
  - 便携 v2 迁移、锁定启动→解锁→迁移→Flush；
  - 降级回写（旧结构保存 Version=3、丢失 RouteSchema）→ 再升级迁移；
  - `RouteSchema` 幂等、`.pre-route.bak` 只生成一次；
  - `cloneState` 深拷贝（尤其 Route.Hops、Profile.Forwards/Chain、Site 切片）；
  - getter 返回值修改不影响 store；
  - 旧字段语义不变；降级解析 v3。
- `internal/sshauth`：
  - 首次未知 → pending → 确认 → known；
  - 拒绝/不匹配/写 known_hosts 失败；
  - 多 Session 同地址同 key；不同 key 竞态；
  - pending TTL/清理；锁不重入。

### 11.2 集成测试

复用现有本地 SSH/SOCKS5 测试服务器：

- Route `[S]`、`[P]`、`[P,S]`、`[S,P]`、`[S1,S2]`；
- 多跳级联重连：S2 单独断开、S1 断开导致 S2 级联、S1 恢复后 `[S1,S2]`/`[S1,P,S2]` 可拨号；杀 S1/S2 的不同顺序；
- 纯代理认证失败 → failed；代理网络失败 → degraded → 恢复；
- 目标拨号取消不泄漏 SSH channel；
- Session `Acquire/Release` 并发、空闲关闭/重开竞争；
- 转发：同 Server 多转发共享 Session；端口冲突；AutoStart；Accept 永久错误关闭 listener；
- 浏览器：A/B Profile/代理/任务栏/Cookie 隔离；路由关闭 60s 内修改再打开走新链路；崩溃 3 次后 Session/代理回收；
- 浏览器本地源只允许运行中的转发；转发启停刷新页面策略；
- 浏览器 Route 修改打开时拒绝；
- 主机密钥等待/确认/拒绝/换钥重置；
- 状态协议 waiting/failed/degraded 在 browserhost 的显示与重试。

### 11.3 回归

- 现有 M0–M37 测试全部通过（M38 不切换主运行时，旧测试必须保持通过）。
- 浏览器自绘 UI、域名授权、WebSocket fail-closed、密码查看、备份恢复不回归。
- `go test . ./internal/...`、前端构建、Wails 生产构建。
- 序列化测试：所有下发事件不出现 `password`/`keyPassphrase`；日志 redactor 覆盖 URL userinfo/query。

### 11.4 真机验收

- 复制真实 `<DATA_DIR>` 到临时目录做迁移演练（只读源，不打印秘密）。
- A/B 浏览器同时打开：任务栏两个入口、图标/首字正确。
- 125%/150% DPI、多显示器、窗口位置恢复。
- 托盘关闭/退出、停止全部、后台运行。
- 代理链、服务器链、转发入口链实际连通。
- 旧 `.pre-route.bak` 恢复 → 再迁移结果确定。
- 降级旧版本读取迁移后文件，不报错（旧测试构建，不覆盖真实数据）。

---

## 12. 批次拆分

按“批次连续做完再统一构建/测试/tag”的方式推进。

### M38 · Route 后端内核（v0.10.0，不切换主运行时）

- **M38-A 数据层**：schema v3、实体 CRUD、`cloneState` 深拷贝、`RouteSchema`、`MigrateRoutes`、`Flush`、`.pre-route.bak`、v1/v2/便携 fixture 测试。
- **M38-B 链路内核**：`internal/route` 展开/校验、稳定 `hopRuntime`、Session 状态机、`sshauth` typed 错误与 pending 队列、`ProbeSOCKS5`、诊断、单元/集成测试。
- **M38-C 消费者内核**：`forwardgroup`、`browserproxy`、`BrowserIdentity`、浏览器 Session 适配、fail-closed/A-B 隔离/重连测试；**只被测试使用，不接入 main**。
- **M38-D 安全修补**：旧 `tunnel:list`/View 剥离密码；日志 redactor；序列化测试。
- 结束：全量测试、前端/生产构建、提交、annotated tag `v0.10.0-m38-route-core`。

### M39 · 新 UI、切换与旧模型退场（v0.10.1）

- **M39-A 页面与事件**：服务器/代理/链路/转发/浏览器页面、requestId + ack、状态事件、迁移摘要、桌面壳文案/状态栏/托盘/日志来源。
- **M39-B Route 编辑器**：先有序列表，再画布 + 校验 + 入口链嵌套展示；`route:preview` 后端契约。
- **M39-C 切换与收尾**：main 切换到新运行时；移除旧 Tunnels/Chains/Sites 页面和 tunnelmanager/tunnel 运行路径；真机验收。
- 结束：全量测试、前端/生产构建、提交、annotated tag `v0.10.1-m39-route-ui`。

每个批次只做本批次范围；不顺手加未沟通功能。M38 结束旧应用仍可正常使用，M39 一次性切换。

---

## 13. 风险与对策

| 风险 | 对策 |
|---|---|
| 迁移破坏真实数据 | 增量字段、`.pre-route.bak`、`RouteSchema`、确定性 ID、完整 fixture、真实数据副本演练、先迁移后 Flush |
| 降级后新编辑丢失 | 文档明确旧字段是迁移快照；如需双向同步，单独立项做镜像 |
| 降级前删除的实体重新升级后复活 | 已知边界：以旧版本数据为准；文档说明，不做墓碑双写 |
| 路由语义歧义 | 首跳入口链规则 + 后端 `route:preview` + 中间入口链 warning |
| 多跳重连失效 | 稳定 hopRuntime + 下游 client 关闭重连；级联重连测试 |
| Session 生命周期竞争 | Acquire/Release 引用计数 + 即时 Release + 空闲回收兜底 |
| 主机密钥多 Session 冲突 | 按地址 pending、第一把 key 生效、typed 错误、确认队列 |
| 纯代理出口误报 ready | 启动握手探测 + `exit-unverified`/`degraded` + 最后一次真实 CONNECT 清除 |
| 浏览器身份错位 | `BrowserIdentity` 单一派生 + 黄金值测试 + `__local__` 特例 |
| 本地端口冲突 | 保存全局检查；迁移遗留冲突运行时明确报错 |
| 秘密泄露 | View 剥离、日志 redactor、序列化断言；旧 `tunnel:list` 密码在 M38 修掉 |
| WebSocket 绕过 | 继续 fail-closed loopback 代理；本次不改拦截机制 |
| WebRTC 绕过 | 现有 opt-in 例外；是否强制 `disable_non_proxied_udp` 见 §14 |
| 本机进程借道代理 | 127.0.0.1 随机端口；威胁模型默认本机可信；代理鉴权后续单独立项 |
| allow-once 跨标签抢占 | 现有 host 级一次令牌；已知边界，后续可绑定导航 |
| 旧 UI 与内核双轨 | M38 不切换主运行时；M39 一次性切换并移除旧路径 |

---

## 14. 需要你确认的默认值

以下是设计稿采用的默认决策；如果不反对，实现按这些执行：

1. **首跳入口链规则**：只有 Route 首跳展开 `UpstreamRouteID`；中间跳的入口链不参与，UI 警告。
2. **深度上限**：新建 Route 显式 ≤ 8 跳；展开 ≤ 12 跳（兼容旧嵌套入口链）。
3. **不跨消费者共享 SSH**：浏览器和转发各自建 Session；同一 ForwardGroup 内共享。
4. **转发 AutoStart**：由旧隧道 `AutoConnectOnNextStart` 迁移；浏览器不自动打开。
5. **编辑保护**：有 connecting/ready/retrying/degraded Session 或打开的浏览器时不允许改 Route/Server/Proxy；failed/waiting 允许改。
6. **降级冻结**：旧字段只做迁移快照，不做新→旧双写；降级前的删除/新增以旧版本为准。
7. **Route 编辑器**：先有序列表，再自绘画布；不引入重型图编辑依赖。
8. **转发没有出口链**：本期转发出口固定为绑定 Server；服务器→代理→固定目标不在本期。
9. **浏览器 Route 允许以 Proxy 结尾**：这是 Route 末端出口，不是独立出口链字段；纯代理浏览保留。
10. **WebRTC**：保留现有站点级 opt-in；是否强制收紧到 `disable_non_proxied_udp` 需要你确认（收紧会改变现有视频/语音行为）。
11. **本机代理威胁模型**：loopback 代理默认本机进程可信，不做每浏览器代理鉴权；如需要再单独立项。
12. **UI 导航**：服务器 / 代理 / 链路 / 转发 / 浏览器 / 日志 / 设置；“隧道”从界面移除。
13. **M38/M39 切换**：M38 只做内核和测试，不切换主运行时；M39 一次性切换 UI 和消费者并移除旧 tunnel。

确认这些后，下一步按 M38-A → M38-B → M38-C → M38-D 连续推进；需要你暂停的只有真实数据迁移验收和产品取舍。
