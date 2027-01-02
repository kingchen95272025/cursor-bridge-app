# Cursor Bridge Android 客户端（方案 A）设计方案

| 项 | 内容 |
|---|---|
| 文档版本 | v1.0（2026-12-31） |
| 状态 | 方案定稿，关键决策已确认（2026-12-31，见 §13），待实施（Phase 0 Spike 未开始） |
| 目标仓库 | `cursor-bridge-app`（与 `magpie-agent-cursor-bridge-enhanced` 同级的新 Git 仓库） |
| 依赖服务端 | `magpie-agent-cursor-bridge-enhanced` ≥ 0.3.77（执行服务 `control/execution-server.js`，默认端口 3590） |
| 方案 | **方案 A**：Mygo Go 原生壳 + WebView 直接加载各机器现有的远程控制网页（网页端保留、服务端 MVP 零改动） |

---

## 0. 摘要

- 远程控制网页端（`execution.html` / `execution-ui.js` / `execution.css`，由 `control/execution-server.js` 托管）**原样保留**。
- 新建 Android App（`cursor-bridge-app`，Mygo 实现）：**Go 原生壳**负责多机管理、扫码添加、凭据、状态与通知；每台机器进入后用一个 **WebView 窗口直接加载该机器的执行服务地址**，会话列表 / 详情 / 发消息 / 停止 / AskQuestion / 附件 / 语音 / git 等全部沿用现有网页，功能自动对齐。
- **一个 App 连接多台电脑**：每台电脑是一个独立 profile（地址 + 认证方式 + 凭据 + 自己的 Cookie jar / token / 状态机），壳层聚合展示各机状态。
- 语言：App 业务与原生 UI 用 **Go**；Kotlin 仅用于 Mygo 自动生成的 Android 宿主与（必要时的）插件/原生模块；网页端仍是 JS/HTML/CSS；服务端仍是 Node.js。
- 已确认决策（详见 §13）：应用名 / 包名 `Cursor Bridge / com.cursorbridge.app`；Release 仅支持 HTTPS（局域网 http 仅开发调试）；页面做 `?shell=1` 壳模式解决返回冲突（服务端网页脚本小改）；MVP 只做前台通知；接受仅动态密码设备重新输入动态码；minSdk 26、发布仅 arm64-v8a；代码分层兼顾未来 iOS 与桌面端。
- 后续可选服务端小改动（非 MVP、与网页端兼容）：`host.instanceId`（稳定机器身份）、FCM 推送注册与事件上报。

---

## 1. 背景与目标

### 1.1 背景

- 当前项目已提供「手机 / 浏览器远程控制（Beta）」：
  - 执行服务 `control/execution-server.js`（默认 `0.0.0.0:3590`）托管远程控制网页，并暴露 `/api/execution/*` 接口；
  - 鉴权：连接密钥（`X-MagpieBridge-Key`）/ TOTP 动态密码 / Cookie 会话 + 每进程页面令牌；
  - 公网：Cloudflare 快速隧道（地址重启即变）或固定域名（Token / 本地 `config.yml`）；局域网：`http://<局域网IP>:3590`；
  - 链接与二维码是**纯地址**（0.3.41 起不含密钥），页面显示登录遮罩由用户输入连接密钥 / 动态码。
- 本机控制台 `control/server.js` 仅监听 `127.0.0.1:3580`（Host/Origin 校验 + 每次启动随机口令），**不对外**，安卓端不接它。

### 1.2 目标

1. 保留现有远程控制网页端与服务端协议，不改网页 UI、不改执行服务数据流。
2. 用 Mygo 写一个 Android App，与远程控制网页端接**同一套**执行服务 API：
   - 一个 App 管理并连接**多台电脑**的桥接执行服务；
   - 每台机器在 Release 下支持 HTTPS 连接地址：固定域名 `https://<domain>`、Cloudflare 快速隧道 `https://<rand>.trycloudflare.com`、外部自建反代（`executionRemoteUrl`）；局域网 `http://IP:3590` 仅作为开发调试地址，不作为 Release 支持承诺（见 §7.6）；
   - 支持三种登录方式：连接密钥 / 动态密码（仅 TOTP）/ 连接密钥 + 动态密码；
   - 进入某台机器后复用现有网页完成全部会话操作；
   - 壳层展示每台机器在线状态 / 运行中 / 等待用户输入（AskQuestion / 审批）等概要信息。
3. 凭据安全：密钥与 Cookie 存 Mygo Secrets（Android Keystore 加密存储），不落明文、不进日志。
4. 支持离线/重启恢复：profile 持久化；App 被系统回收后重开仍在。

### 1.3 非目标（本期不做）

- 不做 3580 本机控制台的远程化 / 手机管理（启停服务、密钥管理、隧道管理等仍只在 PC 本机控制台操作）。
- 不在原生壳里重写会话列表 / 详情 / 输入 / 附件 / 语音 / git 等界面（由 WebView 复用网页，见 §1.4）。
- 不改执行服务的数据接口与鉴权模型（除已确认的页面 `?shell=1` 壳模式小改外，MVP 零服务端改动；其它可选改动见 §12）。
- 不支持 Release 下的局域网明文 `http://` 地址（仅开发调试；见 §7.6）。
- 不做多用户 / 机器共享 / 云端账号体系。
- 本期只交付 Android，不做 iOS / 桌面端的发布与验证；但代码按可兼顾 iOS 与桌面端分层（`bridgeclient` 纯 Go、平台能力抽象），后续用同一份 Mygo 代码适配（见 §8）。

### 1.4 方案选型：为什么是方案 A

| 方案 | 做法 | 结论 |
|---|---|---|
| **A（选定）** | Mygo Go 原生壳 + WebView 直接加载各机执行服务页面 | 功能 100% 对齐网页端（21k 行 `execution-ui.js` 不重写）；服务端零改动；多机壳层体验可控；风险集中在 WebView 宿主行为（见 §7.8，可 Spike 验证） |
| B | 纯原生 Mygo UI（Go `ui` 包）重写会话页 | 工作量大（移动端会话/附件/语音/git/文件预览等）、与网页端持续漂移；仅适合后续按需把「机器列表 / 通知」等做成原生（方案 A 的壳层就是这个思路） |
| C | 把 `execution.html/css/js` 打包进 App 本地前端，跨域调执行服务 | ❌ 不可行：执行服务无 CORS，且严格校验 `Origin`（原生 WebView 页面的 origin 是 `mygo://localhost` / `https://mygo.localhost` 之类，会被 403），需要改服务端放行并引入 CORS，破坏现有安全模型 |

方案 A 内部的分层原则：

- **壳层原生（Go）**：机器列表 / 添加（扫码、手填）/ 编辑 / 删除 / 认证 / 状态 / 通知 / 设置。
- **会话层 WebView（现有网页）**：登录遮罩（兜底）、会话列表与详情、消息与队列、AskQuestion/审批、附件、语音、工作区/git/文件预览、偏好同步、主题、退出。

---

## 2. 总体架构

### 2.1 架构图

```text
┌──────────────────────────── Android 手机 ────────────────────────────┐
│  cursor-bridge-app（Mygo，Go 为主）                                    │
│                                                                        │
│  ┌─ 原生壳 UI（Go ui / ui/mobile）────────────────────────────────┐   │
│  │  机器列表（状态/角标）· 添加机器（扫码/手填）· 编辑 · 设置 · 关于 │   │
│  └─────────────────────────────────────────────────────────────────┘   │
│  ┌─ profiles 存储 ────────────────────────────────────────────────┐   │
│  │  SQLite/preferences：非敏感字段（id、label、base_url、auth_mode、│   │
│  │  host 缓存、last_seen、排序…）                                   │   │
│  │  Mygo Secrets（Android Keystore）：key、bridge_exec_session Cookie│   │
│  └─────────────────────────────────────────────────────────────────┘   │
│  ┌─ bridgeclient（纯 Go 包）──────────────────────────────────────┐   │
│  │  auth（key/totp/key+totp）→ token + Cookie jar                  │   │
│  │  overview / state（ETag）· SSE stream · 错误分类（401/403/421/429）│   │
│  └───────────────┬─────────────────────────────────────────────────┘   │
│                  │ HTTP / SSE（Host 自动带；无 Origin）                 │
│  ┌─ monitor / notify（Phase 2）──────────────────────────────────┐   │
│  │  多机轮询 · waiting 检测 · 本地通知 / 前台服务 / FCM（可选）      │   │
│  └─────────────────────────────────────────────────────────────────┘   │
│  ┌─ WebView 宿主（每台机器一个 Web 窗口）──────────────────────────┐   │
│  │  LoadURL(base_url) → 加载该机器执行服务自己的网页                 │   │
│  │  SetPermissionHandler（麦克风）· OnWillDownload · OnWillNavigate │   │
│  │  SetWindowOpenHandler · Cookie 预置（mygo.Cookies.Set，可选）     │   │
│  └───────────────┬─────────────────────────────────────────────────┘   │
│                  │ 同源 HTTP/SSE（页面内 fetch，带 cookie + token）     │
└──────────────────┼─────────────────────────────────────────────────────┘
                   │ 局域网 http / 固定域名 https / 快速隧道 https
                   ▼
┌──────────────────────────── 每台 PC ──────────────────────────────────┐
│  control/execution-server.js（0.0.0.0:3590，监管器托管）               │
│   ├─ 静态网页：/ · /execution.html · /execution-ui.js · /execution.css │
│   ├─ /api/execution/*：auth · state · overview · trace · stream(SSE)   │
│   │                     message · interrupt · interactions/respond ·   │
│   │                     attachments · sessions · settings · git · voice│
│   ├─ 守卫：Host 白名单 → Origin →（required 时 Cookie / key）→ token    │
│   │         → 限流（401/429）                                          │
│   └─ 只读 bridge.db + 经 Cursor Agent Host daemon 下发控制动作          │
└────────────────────────────────────────────────────────────────────────┘
```

### 2.2 组件职责

| 组件 | 语言 | 职责 |
|---|---|---|
| 原生壳 UI | Go（Mygo `ui` / `ui/mobile`） | 机器列表与状态、添加/编辑/删除机器、扫码、设置、通知入口 |
| `internal/profiles` | Go | profile 模型、SQLite/preferences 持久化、Secrets 封装 |
| `internal/bridgeclient` | 纯 Go | 执行服务 HTTP/SSE 客户端：鉴权、token/Cookie 管理、ETag 轮询、错误分类 |
| `internal/host` | Go（Mygo） | 窗口与 WebView 宿主装配、宿主回调、Cookie 预置、返回处理 |
| `internal/monitor` / `notify` | Go（+ 插件） | 多机状态轮询、waiting 检测、通知（Phase 2） |
| WebView 窗口 | 现有网页（JS/HTML/CSS） | 某台机器的全部会话操作（登录兜底、列表、详情、发消息、停止、回答提问、附件、语音等） |
| 执行服务（不改） | Node.js | 数据读取（只读 `bridge.db`）、控制动作、鉴权、网页托管、隧道 |

### 2.3 关键设计决定

1. **WebView 直接加载服务端页面**，不打包网页、不跨域：页面与 API 同源，CSP `connect-src 'self'`、Cookie、SSE、Service Worker（安全上下文下）都按浏览器原样工作。
2. **壳层用 Go 直连执行服务**（不是从 WebView 里抠状态）：原生客户端不发 `Origin`，服务端跳过 Origin 校验；`Host` 由 URL 自动生成，符合白名单；鉴权链用 Go `net/http` + `cookiejar` 完整复刻。
3. **壳层与页面共享同一份凭据**：壳层登录成功后把 `bridge_exec_session` Cookie 存 Secrets，并（可选）预置进 WebView Cookie 存储，页面打开即免登录；页面本身仍保留登录遮罩作为兜底。
4. **每台机器一个 profile**：互不共享 Cookie / token；token 是每服务进程的（重启即失效），Cookie 30 天（换密钥 / 绑定 TOTP 变化 / 禁用 / 删除后下一请求失效）。
5. **快隧道换址 = 用户重配对**：保存的 `base_url` 失效后壳层给出「更新地址 / 重新扫码」；Cookie 属于旧 origin 需重新登录。
6. **MVP 只做前台通知**：与网页端现状对齐（应用在前台时提醒）；后台通知（前台服务保活 / 服务端 FCM）在 Phase 2 按 §5.6 再选型。
7. **敏感数据只在 Secrets**：连接密钥、Cookie 存 Android Keystore 加密存储；SQLite/preferences 只放非敏感字段；日志脱敏。
8. **返回行为用 `?shell=1` 壳模式**：WebView 加载 `base_url/?shell=1`；网页在该参数下跳过首页返回守卫与首页滑动退出，系统返回在首页直接交还壳层；默认（不带参数）行为不变（见 §7.4、§12.2）。
9. **Release 仅 HTTPS**：添加机器在 Release 构建只接受 `https://` 地址（固定域名 / 快速隧道 / 外部入口）；`http://` 局域网地址仅 Debug 构建允许（见 §7.6）。
10. **面向未来平台分层**：`internal/bridgeclient` 与 `internal/profiles` 不依赖 Mygo/Android；WebView、权限、Secrets、通知等平台能力收敛到接口后面，便于后续 Mygo iOS / 桌面端实现（见 §8）。

---

## 3. 服务端接口速查（对接契约）

> 依据当前仓库实现：`control/execution-server.js`（5204 行）、`control/execution.js`、`control/execution-uploads.js`、`lib/bridge-settings.js`、`docs/remote-control-design.md`。行号以当前版本（0.3.77 / 引擎 0.2.75）为准。

### 3.1 连接地址与 Host / Origin

- **基址**：执行服务根路径（无子路径），默认端口 `3590`（控制台可改 `executionPort`）：
  - 局域网：`http://<局域网IP>:3590/`（同网段；Host 为该网卡 IP）；
  - 固定域名：`https://<hostname>/`（Cloudflare 命名隧道，需控制台开启隧道并 `armed`）；
  - 快速隧道：`https://<random>.trycloudflare.com/`（重启换地址）；
  - 其它自建隧道/反代：控制台「外部入口」`executionRemoteUrl`（仅 `https://`，需 `armed`）。
- **Host 白名单**（`execution-server.js:149-188, 218-226`）：
  - 本地：`localhost` / `127.0.0.1` / `::1`、本机非内部网卡 IP（含 Tailscale 等虚拟网卡；排除 `169.254.*`、`fe80:*`）、`os.hostname()`（含 `.local` 互推）、显式 bind 地址；**必须带 `:<ownPort>`**；
  - 远程：仅 `armed` 且 `executionRemoteUrl` 为合法 https 时，放行其域名（端口 443 可省略端口）；其它公网域名 → **421** `misdirected request`。
  - 含义：App 里填的地址必须是上述之一（IP / 主机名 / 已配置的远程域名），自定义 hosts 域名会 421。
- **Origin**（`execution-server.js:228-244, 3346-3349`）：
  - 无 `Origin`（原生 Go 客户端）→ **跳过**（仍需 token + 密钥/Cookie）；
  - 有 `Origin`：必须精确匹配本地 `http://<白名单主机>:<ownPort>` 或远程 `https://<remote>` origin；`Origin: null` 拒绝（403）。
  - WebView 加载页面后是页面自己的同源请求，天然合法。
- **`GET /healthz`**（免鉴权，Host 校验后）：非回环只返回 `{ok:true}`；可用于壳层探测「地址是否可达」（不代表鉴权通过）。

### 3.2 鉴权与会话

- 请求头常量（`execution-server.js:86-88`）：
  - `X-MagpieBridge-Key: <连接密钥>`
  - `X-MagpieBridge-Token: <每进程页面令牌>`
  - Cookie：`bridge_exec_session`（`HttpOnly; SameSite=Lax; Path=/; Max-Age=2592000`，远程 HTTPS 时加 `Secure`）
- **`POST /api/execution/auth`**（`execution-server.js:3423-3521`）：
  - 请求：可选 `X-MagpieBridge-Key` 头 + JSON body `{totp?: "<6 位动态码或恢复码>"}`（body 上限 4096 字节）。
  - `executionAccessRequired=false`（未启用访问控制）：直接 200 `{ok:true, token, accessRequired:false}`，无需密钥。
  - 已带有效 Cookie（且无 key 头）：200 `{ok:true, token, accessRequired:true}`，不重发 Cookie。
  - `key` 模式（`authMode=key`）且 key 头有效：200 + `Set-Cookie` + `{ok:true, token, accessRequired:true}`。
  - `key+totp` / `totp` 模式：key 头有效但缺 `totp` → 401 `{code:'totp_required', mode}`；动态码正确 → 200 + `Set-Cookie`；错误 → 401 `{code:'totp_invalid'}`。
  - 无 key 头、body 带 `totp`（「仅动态密码」模式）：只匹配已启用且 `authMode=totp` 的设备；命中 → 200 + `Set-Cookie`；没有此类设备 → 401 `{code:'totp_not_configured'}`；未命中 → 401 `{code:'totp_invalid'}`。
  - 缺失/无效 → 401 `{code:'access_key_required'}`。
  - 失败限流：同来源 60 秒内 ≥10 次 → 429 `{ok:false, error:'尝试过于频繁，请稍后再试'}` + `Retry-After: 30`；错误尝试有约 100ms 延迟；全局限流 200 次。
  - `totp_unavailable`（503）：TOTP 存储损坏/未绑定，fail-closed。
  - `Set-Cookie` 值格式 `<keyId>.<hmac>`，HMAC 绑定连接密钥 + TOTP fingerprint；壳层**不需要解析**，原样保存即可。
- **其它 `/api/*` 守卫顺序**（`execution-server.js:3402-3546`）：
  1. Host → 2. Origin →（`required=true` 时）3. 有效 Cookie **或** 有效 key 头（仅 `authMode=key` 的 key 可直接授权；`totp` / `key+totp` 必须换到已验证的 Cookie）→ 4. `X-MagpieBridge-Token`（不匹配 403 `{ok:false, error:'控制口令无效'}`）→ 5. 路由。
  - 401 文案统一 `{ok:false, error:'需要连接密钥'}` / `{code:'access_key_required'}`，不区分原因。
  - 配置文件损坏 → 全部 `/api/*` 503 fail-closed。
- **`POST /api/execution/auth/logout`**：`Set-Cookie` 置 `Max-Age=0` 让会话 Cookie 过期；不要求有效会话。
- **令牌（token）是每服务进程的**：执行服务重启后旧 token 变 403（`控制口令无效`），需重新 `POST /api/execution/auth`（有有效 Cookie 或 key 即可静默换新 token；否则重新输密钥/动态码）。
- **撤销语义**：禁用 / 删除 / 轮换连接密钥、绑定/重绑/解绑 TOTP 后，旧 Cookie 在**下一个请求**即失效（401），无缓存窗口。

### 3.3 壳层使用的只读接口（`bridgeclient` MVP 范围）

| 接口 | 说明 |
|---|---|
| `GET /api/execution/overview?etag=<etag>` | 概览：`{ok, etag, now, mode, settingsVersion, host, exists, selected, projects[], active[]}`；`projects[].sessions[]` 含 `id/title/running/updatedAt` 等摘要；`active` = 运行中的会话（带 `projectKey/projectName`）。`etag` 命中返回 `{ok:true, unchanged:true, etag, now, mode, settingsVersion, host}`。**不含** `trace`/`interactions`。 |
| `GET /api/execution/state?conversation=<id>&etag=<etag>` | 完整状态：上表字段 + `trace` + `interactions[]`（当前会话待回答的 AskQuestion / 审批，含子代理冒泡）+ `queue`；ETag 语义同上；`host` 在 `unchanged` 响应里也会带回（主机改名可及时感知）。 |
| `GET /api/execution/stream?conversation=<id>`（SSE） | 实时流：首事件 `hello` 含 `{ok, conversationId, exists, pending, traceRevision, live, interactions, queue, mode, settingsVersion, host, now}`，后续增量事件；需头部鉴权（页面用 fetch stream，不用 EventSource）。限制（`execution-server.js:2177-2179, 2998-3003`）：单连接最长 12h；每 principal/客户端 6 条、全局 64 条，超限 429 `{code:'too_many_streams'}` + `Retry-After: 10`。**网页端自己会开，壳层 MVP 不主动开**（仅 Phase 2 通知需要时对当前关注会话开 1 条）。 |
| `GET /api/execution/live?conversation=<id>&etag=<etag>` | **壳层首选的轻量判定接口**（不读 trace）：`{ok, etag, now, mode, settingsVersion, host, conversationId, exists, pending, traceRevision, live, interactions, queue}`；`etag` 命中返回 `{ok:true, unchanged:true, etag, now, mode, settingsVersion, host, conversationId, traceRevision}`；`conversation` 省略时服务端取 `overview.selected`。`live.state ∈ {idle, model, tool, waiting}`；`interactions[]` 为当前会话待回答项。 |
| `GET /api/execution/trace?conversation=<id>&etag=` | 详细 trace（带 `live` / `steps` / 窗口分页），壳层 MVP 不直接使用。 |
| `GET /api/execution/options` | 选项（模型/模式等），壳层不用。 |
| `GET /api/execution/settings` · `PUT /api/execution/settings` | 跨设备 UI 偏好（`{key, value}` 单项写）；壳层一般不改，网页端自己读写。 |

`host` 对象（`lib/bridge-settings.js:177-181`）：`{name, system, custom}` —— `name` 为自定义主机名或系统主机名，`system` 为系统主机名，`custom` 表示是否自定义。用于多机列表显示与改名感知；**当前没有稳定机器 ID**（见 §4.2）。

### 3.4 网页端使用的写/其它接口（WebView 直接调用，壳层不代理）

- 会话：`POST /api/execution/sessions/new`、`/sessions/title`、`/sessions/delete`、`/sessions/fork`；`GET /api/execution/sessions`。
- 消息：`POST /api/execution/message`、`/message/edit`、`/interrupt`、`/interactions/respond`、`/queue/edit|cancel|send-now|reorder`。
- 附件：`POST /api/execution/attachments?kind=image|file&name=...&width=&height=`（**raw body**，非 multipart；图片 ≤8MB、文件 ≤50MB，`execution-uploads.js:36-37`）；`GET/DELETE /api/execution/attachments/<24hex>`；`GET /api/execution/message-image`。
- 文件/工作区/git：`/api/execution/file`、`/workspace-files`、`/workspace/tree`、`/git/*`。
- 语音：`/api/execution/voice/status`、`/voice/stt`、`/voice/stt/start|audio|stop`、`/voice/call/*`、`/voice/call/events`（SSE）。
- 其它：`/api/execution/settings/migrate`。

> 这些接口全部由现有网页在同源下调用，方案 A 不需要壳层重新实现；壳层也**不代理**它们。

### 3.5 错误码与限流速查

| 状态 | 含义 | App 处理 |
|---|---|---|
| 421 | Host 不在白名单（地址不对 / 远程未 armed / 自定义域名） | 提示地址无效或远程访问未开启；引导检查地址 / 重新扫码 |
| 403 | Origin 拒绝（原生不会出现）或 token 失效（`控制口令无效`） | 自动重新 auth 一次（有 Cookie/key 可静默）；仍失败转登录 |
| 401 | 需要连接密钥 / Cookie 失效 / TOTP 相关（`code`） | 提示输入密钥或动态码；`totp_required` 切到动态码输入；`totp_*` 按 code 提示 |
| 429 | 登录失败过多 / 流数量超限 | 按 `Retry-After` 退避；不要自动重试登录 |
| 503 | 访问控制配置损坏 / TOTP 不可用（fail-closed） | 提示到 PC 本机控制台检查 |
| 网络错误 | 不可达（服务未开、隧道换址、IP 变化） | 标记离线；提供编辑地址 / 重新扫码 |

### 3.6 与网页端的边界

- 网页端 = 同源完整客户端（登录遮罩、轮询 1.2s、SSE、写操作、语音、git、文件预览、设置同步）。
- 壳层 = 自己的一份轻量客户端（overview/state/stream 只读 + auth），**不解析页面 DOM、不注入脚本**（远程页面在 Mygo 里是 untrusted page，没有 Go 绑定，也不应依赖注入）。
- 共享的只有：服务端 API、`bridge_exec_session` Cookie（壳 ↔ WebView 可选互通）、显示的机器名 `host`。

---

## 4. 多机模型

### 4.1 本机数据模型

SQLite（或 Mygo `preferences`，MVP 用 preferences 足够；Phase 2 状态历史再上 SQLite）：

```text
machine
  id            TEXT PK     // App 生成的 UUID（稳定身份，不依赖地址）
  label         TEXT        // 用户给这台机器起的名字（可空；空时显示 host.name/system）
  base_url      TEXT        // 规范化后的根地址：http://ip:port 或 https://host[:port]（无尾路径）
  auth_mode     TEXT        // 'key' | 'totp' | 'key+totp'
  host_name     TEXT        // 最近一次 state/overview 返回的 host.name
  host_system   TEXT        // host.system
  host_custom   INTEGER     // host.custom
  last_seen_at  INTEGER     // 最近一次成功请求时间
  last_status   TEXT        // 'online' | 'needs_auth' | 'offline' | 'rate_limited' | 'unknown'
  last_error    TEXT        // 最近错误（脱敏、无密钥）
  sort_order    INTEGER
  created_at    INTEGER
  updated_at    INTEGER
```

Mygo Secrets（Android Keystore 加密存储，按 `machine.<id>.*` 命名）：

| 键 | 内容 |
|---|---|
| `machine.<id>.key` | 连接密钥（`key` / `key+totp` 模式） |
| `machine.<id>.cookie` | 原始 `bridge_exec_session` 值 + 过期时间 + 绑定的 origin（`totp` 模式没有 key，靠 Cookie 静默续期） |

约束：SQLite/preferences **不放**密钥与 Cookie；日志/错误/导出**不打印**密钥与 Cookie。

### 4.2 机器身份

- 服务端没有稳定机器 ID；`host` 只有 `{name, system, custom}`（可重复、可改名）。
- App 用本地生成的 UUID 做机器主键；`host` 仅用于显示与「主机改名了」提示。
- 建议后续在执行服务加持久化 `instanceId`（见 §12.1），换地址后 App 仍能认出同一台机器；MVP 不依赖。

### 4.3 认证凭据与 Cookie

- **连接密钥**：控制台「① 连接密钥」生成/展示（自动 32 字符 base64url；手填 16–64 位 `[A-Za-z0-9_-]`）。链接/二维码不含密钥（0.3.41+），需用户输入或粘贴。
- **TOTP**：控制台为密钥绑定动态密码后，可选 `仅连接密钥 / 仅动态密码 / 连接密钥 + 动态密码`。App 不持有 TOTP secret（服务端不回显），`totp` / `key+totp` 登录时由用户输入 6 位码或一次恢复码。**已确认**：仅动态密码设备的 Cookie 过期（30 天）或服务端重新绑定后，接受要求用户重新输入动态码/恢复码（不改服务端凭据模型）。
- **Cookie**：登录成功响应 `Set-Cookie` 拿到 `bridge_exec_session`（30 天）。App 保存原始值 + 过期时间 + origin；后续 `auth`/请求自动带上（Go `cookiejar` 或手动 `Cookie` 头）；`totp` 模式在没有有效 Cookie 时必须重新输入动态码。
- **换机/删除机器**：清 Secrets 中的 key/cookie、清该 origin 的 WebView Cookie（`mygo.Cookies.Delete` / `Clear`，注意 Android 上 `Clear` 只清 Cookie，按 URL 过滤）。

### 4.4 地址变化与重配对

| 场景 | 表现 | App 处理 |
|---|---|---|
| 局域网 IP 变化 / 换 Wi-Fi | 连接超时或 421 | 提示编辑地址；保留 profile 与凭据（Cookie 仍可能有效，因为同一 origin 才有效；IP 变了 origin 变了 → Cookie 无效需重新登录，key 模式重新 auth 即可） |
| 快速隧道重启换域名 | 旧地址 404/530 或超时；新 origin 下旧 Cookie 无效 | 提示「快速隧道地址已变化」；支持编辑地址 / 重新扫码；提示重新登录（key 模式输入 key 即可） |
| 固定域名 | 地址不变，Cookie 保留 | 无需处理 |
| 服务端重启（同 origin） | 旧 token 403 | 壳层自动用 Cookie/key 重新 `auth` 换 token（静默） |
| 密钥轮换 / 禁用 / 删除 / TOTP 重绑 | 下一请求 401 | 标记 `needs_auth`，提示重新输入密钥/动态码 |

UI 建议：机器卡片在「上次可用地址」与「最近错误」之间显示状态；对快速隧道地址标注「地址可能已变化」。

---

## 5. 原生壳（Go / Mygo）

### 5.1 页面与导航（实施版）

- 根窗口：单个原生 UI 窗口（`ui.View`），自绘 `mobile.TopBar` + 内容 + `mobile.BottomBar`（「设备」/「设置」两个 tab）。
- 首页「设备」：设备列表卡片（`ListRow` + `SwipeRow` 编辑/删除、`FloatingButton` 添加、下拉刷新、状态/运行中/等待输入角标、气泡提示）+ 底部摘要卡片（共 N 台设备 / N 在线 / 操作提示）。
- 添加/编辑设备：**Push** 一个原生页面窗口（Android 显示 Material 工具栏与返回箭头），含地址/认证方式/密钥/动态码表单与扫码相机预览（`plugins/camera`）；内容底部预留键盘空间，键盘弹起时表单可滚动到底部按钮。
- 设备页：**根窗口内全屏嵌入式 WebView**（`Window.NewWebView` + `ui.WebView`，无额外原生标题栏，页面自身顶部栏即页面头部）。不 Push 独立 Web 窗口：Android 系统返回（全面屏手势/返回键）交给壳层 `OverlayShortcut(KeyBack/Escape)` 处理（页面 `__bridgeShellBack()` → 首页则回设备列表）。
- 设置：原生页面（刷新状态、清除凭据、关于与说明）。
- 角色分工：`machinePageView` 全屏渲染 WebView 页；编辑器/bottom bar/列表均在根窗口内切换。

### 5.2 添加机器流程

```text
用户点「添加机器」
  ├─ 扫码：camera 插件 OnCode / ReadCodes 得到文本 → 必须是 http/https URL（二维码通常=控制台纯地址）
  └─ 手填：地址（http(s)://host[:port]，自动去尾斜杠）
        │
        ▼
  规范化 + 校验 URL（无用户名密码/根路径；端口默认 80/443 或显式）
      Release：仅接受 https://；Debug：允许 http://（局域网调试）
        │
        ▼
  GET /healthz（确认可达 + Host 白名单通过：能区分 421 / 网络错误）
        │
        ▼
  选择认证方式：
    key      → 输入连接密钥
    totp     → 输入 6 位动态码/恢复码
    key+totp → 连接密钥 + 动态码
        │
        ▼
  POST /api/execution/auth（带 X-MagpieBridge-Key 和/或 {totp}）
    成功 → 得到 token + Set-Cookie(bridge_exec_session)
           → 存 Secrets（key/cookie）
           → 拉一次 /api/execution/overview?etag= 确认鉴权 + 取 host{name,system,custom}
           → 保存 profile → 可立即进入机器页面
    失败 → 401/403/429/503/421 分类提示（不落盘）
```

- 动态码自动识别：若 key 模式提交后返回 `totp_required`（用户其实选错模式）→ 按返回的 `mode` 切到 `totp` / `key+totp` 表单并保留已填 key。
- 认证方式以服务端返回的 `mode` 与用户选择为准；App 可在编辑页允许修改认证方式并重新验证。
- **不在 UI/日志/崩溃报告里输出 key 或 cookie**。

### 5.3 机器列表与状态

每张卡片显示：

- 名称：`label`（用户自定义）→ 否则 `host.name` → 否则 URL host；
- 副标题：`host.system`（与 name 不同时）、base_url、连接方式标签（局域网 / 公网 / 隧道）；
- 状态：在线 / 离线 / 需重新验证（`needs_auth`）/ 限流（`rate_limited`）/ 未知；`activeCount`（运行中会话数）/ `waitingCount`（等待用户输入数，Phase 2）；
- 认证方式标签（密钥 / 动态密码 / 密钥+动态密码）；
- 操作：点击进入（WebView）、编辑（地址/名称/认证方式）、删除（确认后清 Secrets + WebView Cookie）、刷新。

刷新策略（前台首页）：

- 进入首页 / 回前台立即刷新一次；前台停留时每 10–15s 错峰刷新（避免 N 台 × 1.2s）；
- 每台机器：`GET /api/execution/overview?etag=<上次>`（返回 `unchanged` 则零解析成本）；
- 任何机器 429 → 该机退避；网络失败 → `offline`；401 → `needs_auth`；403 先自动重登一次；
- 加载中/错误空态与「重试」按钮。

### 5.4 设置

- 通知：总开关、是否允许后台保活（Phase 2）、每机独立开关（可选）；
- 凭据：清除某台机器的保存凭据（key/cookie）/ 全部清除；
- 关于：版本、服务端兼容说明、开源/第三方说明、日志查看（脱敏）；
- 可选：默认主屏（机器列表 / 上次会话）、主题跟随系统。

### 5.5 状态检测算法（壳层「谁在等你」）

- `overview.active` 只给出 `running=true` 的会话；**不区分**「模型正在跑」与「等你回答 AskQuestion/审批」。
- 精确判定首选 `GET /api/execution/live?conversation=<id>&etag=<etag>`（不读 trace，见 §3.3；`conversation` 省略时服务端取 `overview.selected`）：
  - `interactions.length > 0` → 等待用户回答（AskQuestion / exec_approval，含子代理冒泡）；
  - `live.state ∈ {model, tool, waiting, idle}`（`waiting` = 等待客户端响应）。
- 完整 `state`（含 `trace`）只在需要详情时用；壳层多机状态轮询用 `overview` + `live` 即可。
- Phase 2 的轮询策略草案：
  - 每台机器：`overview`（15s 或更长）→ 若 `active` 非空，最多对最近 1–2 个 active 会话查 `live?conversation=<id>&etag=`（`interactions` 与 `live.state` 都在响应里）；
  - 只对「当前正在看的机器」或用户已打开过的会话开 SSE（每机最多 1 条）；
  - 全部按机器做并发上限、ETag、退避（429/网络）；
  - 状态变化（出现/消失的 interactionId、running 计数变化、host 名变化）写入内存状态，不落敏感信息。

### 5.6 通知

**已确认：MVP / Phase 1 只做前台通知**（应用在前台时展示页内提示/角标，与网页端现状一致）；**不做后台通知**。后台通知方案在 Phase 2 按实际需要再评估选型：

| 方案 | 做法 | 优缺点 |
|---|---|---|
| 前台通知（MVP） | 壳层前台轮询发现等待/运行变化 → 应用内提示、卡片角标 | 简单；App 在前台才有效（与网页现状一致） |
| 前台服务保活（Phase 2 候选） | 常驻 `dataSync`/自定 service + 常驻通知；Go 轮询/SSE 多机；触发本地通知 | 无需改服务端；耗电；OEM 杀后台需用户白名单；Mygo 可用 `Power.KeepRunning`（短时）或自定义插件 service（长期） |
| FCM 推送（Phase 2 候选） | App 用 `plugins/push` 注册 FCM token；执行服务新增 token 注册与「waiting/新 interaction」事件推送 | 最可靠、省电；需 Firebase 项目 + **服务端改动**（见 §12.3）；多机=每台 PC 各自持有/上报 token |

`plugins/background`（WorkManager，最小 15 分钟周期、Android 约 10 分钟运行窗口）只能作为兜底定时拉取，不适合实时提醒。

---

## 6. `bridgeclient` 包设计（纯 Go）

### 6.1 职责与 API 草案

```go
package bridgeclient

type AuthMode string // "key" | "totp" | "key+totp"

type Machine struct {
    ID        string
    BaseURL   string // 规范化根地址
    AuthMode  AuthMode
    // 凭据不入结构体日志；由调用方注入
}

type AuthResult struct {
    Token           string
    AccessRequired  bool
    CookieValue     string    // 从 Set-Cookie 解析的 bridge_exec_session
    CookieExpires   time.Time
}

type Host struct {
    Name   string `json:"name"`
    System string `json:"system"`
    Custom bool   `json:"custom"`
}

type SessionSummary struct {
    ID        string `json:"id"`
    Title     string `json:"title"`
    Running   bool   `json:"running"`
    UpdatedAt int64  `json:"updatedAt"`
    // 其它字段按需保留 raw JSON
}

type Overview struct {
    ETag         string
    Unchanged    bool
    Host         Host
    Mode         string
    Exists       bool
    Selected     string
    Projects     []Project `json:"projects"`
    Active       []SessionSummary `json:"active"`
    SettingsVer  int64
}

type State struct {
    Overview
    Interactions []Interaction `json:"interactions"`
    Queue        json.RawMessage `json:"queue"`
    Trace        json.RawMessage `json:"trace"`
    // Live 可从 trace 或 /live 取
}

type Interaction struct {
    InteractionID string `json:"interactionId"`
    Kind          string `json:"kind"` // ask_question / exec_approval ...
    ToolCallID    string `json:"toolCallId,omitempty"`
    // 其它透传字段
}

type Client struct { /* baseURL, http.Client+cookiejar, token, auth mutex, ... */ }

func New(m Machine, creds Credentials) *Client
func (c *Client) Healthz(ctx context.Context) error
func (c *Client) Auth(ctx context.Context, key, totp string) (AuthResult, error)
func (c *Client) Logout(ctx context.Context) error
func (c *Client) Overview(ctx context.Context, etag string) (Overview, error)
func (c *Client) State(ctx context.Context, conversation, etag string) (State, error)
func (c *Client) Live(ctx context.Context, conversation string) (Live, error)
func (c *Client) Stream(ctx context.Context, conversation string, fn func(Event) error) error
func (c *Client) Do(ctx context.Context, method, path string, body any) (json.RawMessage, error) // 自动注入 token / 403 自动重登一次
```

要点：

- `http.Client` 超时：普通请求 10–15s；SSE 不设总超时（用 context + 心跳/读超时，如 60s 无事件重连）；`Transport` 保持默认（Go 自带根证书，公网 https 正常）。
- **不发 `Origin`**；`Host` 由 `net/http` 自动按 URL 生成；不要设置自定义 `Host`。
- 每个 profile 独立 `cookiejar.New`（或手动 Cookie 头）；Cookie 持久化到 Secrets（原始值 + 过期 + origin），启动时回填。
- `Auth` 串行化（同 profile 同一时刻只允许一个 auth 请求），避免 429；成功后更新内存 token 与 Cookie。
- 响应兼容性：未知字段忽略；`unchanged: true` 时保留上次解析结果；`host` 每次响应都更新。
- 不以任何形式打日志输出 `key` / `totp` / `token` / `Set-Cookie` / `Cookie`；错误信息只用状态码 + 服务端返回的脱敏 `error`/`code`。

### 6.2 鉴权状态机

```text
             ┌──────────────┐
 无凭据/首次  │  UNAUTH      │
 ───────────▶│              │
             └──────┬───────┘
                    │ Auth(key/totp) 成功 → 保存 token(+cookie)
                    ▼
             ┌──────────────┐     任意请求 403(控制口令无效)/401
             │  AUTHED      │ ──────────────────────────────┐
             │ (token 有效) │                               ▼
             └──────┬───────┘                         ┌───────────┐
                    │ 401(密钥/Cookie失效)             │ REAUTH    │
                    ▼                                  │ 用 cookie │
             ┌──────────────┐                          │ 或 key 重试│
             │ NEEDS_AUTH   │◀── 重试仍失败 ────────────┤ (一次)    │
             │ 需用户输入    │                          └───────────┘
             └──────────────┘
```

- 服务端重启后首个 403：自动 `Auth`（无 key 头、带 Cookie；有 key 也可带）→ 成功则重放原请求一次；失败标记 `NEEDS_AUTH`。
- 429：记录 `retryAfter`，暂停该机请求；不要自动重试 auth。
- 403 自动重登只做一次，避免死循环；`required=false` 时 auth 也返回 token（无需密钥）。

### 6.3 SSE 与 ETag

- 网页端自己维护页面的轮询/SSE；壳层 MVP 只在 overview/state 上做 ETag 轮询，不发 SSE 请求（避免占用每条 6 条的流配额）。
- Phase 2 若壳层使用 SSE：按 `event:` / `data:` / 空行解析；每个事件带有 `seq`（增量顺序）；断线按指数退避重连；收到 401/403 走 REAUTH；`hello` 携带完整快照（`interactions` / `queue` / `live` / `host`），可用于对齐状态；`streamLifeMs` 12h 到期服务端会结束流并发 `auth` 错误事件，需要重连。
- 流配额：每 principal/客户端 6 条；**一个 App 对同一台机器的壳层 SSE 最多 1 条**（当前关注的会话），其余用 ETag 轮询。

### 6.4 错误模型与重试

```go
type APIError struct {
    Status     int
    Code       string // 服务端 code 字段（access_key_required / totp_required / totp_invalid / totp_unavailable / totp_not_configured / too_many_streams ...）
    Message    string // 服务端中文 error
    RetryAfter int    // 秒，429 用
}
```

- 网络错误：区分超时 / DNS / 连接拒绝 / TLS；展示为「无法连接」并可重试。
- 421：不重试 → 引导检查地址（或远程访问未开启）。
- 401/403：按 §6.2；TOTP 相关 code 映射到 UI 提示。
- 429：尊重 `Retry-After`；该机器状态 `rate_limited`。
- 503：`读取访问控制配置失败` → 提示到 PC 控制台检查；不自动重试循环。
- 所有重试：指数退避 + 抖动，上限；前台手动下拉刷新可立即重试。

### 6.5 测试（`bridgeclient`）

- 用 `net/http/httptest` 搭建一个**行为对齐执行服务**的假服务端，覆盖：
  - Host/Origin 校验（无 Origin 通过；带非法 Origin 403；非法 Host 421）；
  - `required=false` / `key` / `totp` / `key+totp` 四种登录路径与 `Set-Cookie`；
  - 403 token 失效 → 自动重登一次；401 Cookie 失效 → NEEDS_AUTH；
  - 429 + `Retry-After`；503 fail-closed；
  - ETag `unchanged`，且 `host` 在 unchanged 响应里更新；
  - 状态码 401/403/421/429 的错误分类；
  - SSE 解析（`hello` + 增量 + 重连）；
  - 凭据/日志脱敏断言（错误字符串不含 key/cookie）。
- 真实执行服务集成测试：用临时 `CURSOR_BRIDGE_HOME` 启动 `control/execution-server.js`（参考服务端 `test/execution.test.js` 的启动方式），验证与当前版本一致。

---

## 7. WebView 宿主设计（Mygo Android）

### 7.1 加载与信任边界

- 设备页使用**根原生窗口内的全屏嵌入式 WebView**：`home.NewWebView(mygo.WebViewOptions{...})` + `ui.WebView(c, web).Fill()`，不额外绘制原生标题栏（真机反馈后移除），页面自身标题与安全区即全部头部；不 Push 独立 Web 窗口（原因见 §7.4）。
- 用 `Page.LoadURL(base_url + "/?shell=1")` 加载远程页面；在 Mygo 中它属于 **untrusted page**：
  - 不能调用 Go 方法（也不需要）；
  - 默认没有任何权限（麦克风/摄像头/定位/通知需 `SetPermissionHandler` 授权）；
  - 默认不下载任何东西（需 `OnWillDownload`）；
  - 默认不弹新窗口/不外开浏览器（需 `SetWindowOpenHandler`）；
  - 跨 origin 导航需要 `OnWillNavigate` 放行（默认不允许离开本 origin）。
- 页面与执行服务同源，所以页面自身所有 API 请求（相对路径）正常工作。
- 关闭设备页（系统返回/全面屏手势，或页面内提供的方式）时销毁 WebView；重新进入重新加载（Cookie 由预置脚本再次写入）。
- 加载失败兜底：`NewWebView`/`LoadURL` 出错时提示并回设备列表；页面级网络错误由 WebView 默认错误页处理，系统返回仍可回列表。

### 7.2 预置 Cookie 免登录（已实施：PreloadScript 注入）

- 壳层 `Auth` 成功后拿到 `bridge_exec_session`，存入 Secrets。
- 进入设备页前，根据已保存 Cookie 生成 `PageOptions.PreloadScript`（document-start 注入）：
  ```js
  document.cookie = 'bridge_exec_session=<value>; Path=/; SameSite=Lax; Max-Age=<剩余秒>; Secure'
  ```
  - 页面自己的首轮 `POST /api/execution/auth` 会自动带上该 Cookie → 直接进入，不再显示登录遮罩（真机已验证：清空 WebView Cookie 后刷新页面仍自动登录）；
  - 如果页面已经由自己拿到了 HttpOnly 会话 Cookie，`document.cookie` 无法覆盖同名 HttpOnly Cookie（浏览器规则），不会被旧壳层 Cookie 顶掉；
  - 若预置的 Cookie 已失效，页面显示自己的登录遮罩兜底；
  - Cookie 值只允许 `[A-Za-z0-9._~-]` 并用 JSON 编码嵌入，防止脚本注入。
- 为什么不用 `mygo.Cookies.Set`：核对 Mygo 0.11.1 Android 后端（`internal/mobile/services.go` 的 `appController` 只嵌入 `unsupported.App`，未实现 Cookie 方法）发现 **`mygo.Cookies.*` 在 Android 上返回 ErrUnsupported**（桌面可用）。因此 Android 上：
  - 预置改用 PreloadScript 的 `document.cookie`；
  - 页面自己登录后壳层无法回读 HttpOnly Cookie（`readWebViewCookie` 在 Android 返回空），该设备状态需通过编辑设备重新验证来同步；页面自身会话正常。
- 遗留优化：Android 上删除设备/清除凭据不会清除 WebView 内已有 Cookie（`mygo.Cookies.Delete` 同样不可用）；服务端吊销密钥或轮换后 Cookie 立即失效，可由页面登录遮罩兜底。

### 7.3 宿主回调

| 回调 | 用途 | 备注 |
|---|---|---|
| `SetPermissionHandler` | 麦克风（语音输入 / 语音通话浮层，https 下） | 只对本 App 配置的机器 origin 放行；拒绝其它来源 |
| `OnWillDownload` | 附件/文件预览「下载」 | 页面用 blob + `a.download`；WebView 对 blob 下载支持有限，MVP 可提示「请在电脑端下载」或后续实现保存到下载目录 |
| `OnWillNavigate` | 限制导航只在当前机器 origin 内；外部链接交给系统浏览器或拒绝 | 页面内无外链，防御性配置 |
| `SetWindowOpenHandler` | 页面没有 `window.open`；防御性配置 | 默认拒绝或交系统浏览器 |
| `PreloadScript`（可选） | 仅在确有必要时（如壳模式标记），不要依赖注入读状态 | 对 untrusted page 慎用 |

### 7.4 页面弹窗、返回键与首页守卫

**已核实的页面实现（`control/execution-ui.js`）**：

- 页面内弹窗/覆盖层（新建会话、消息操作、编辑消息、会话设置、显示设置、语音记录、项目组、确认、重命名、PWA 兜底、附件面板、全屏输入、图片查看器、工作区/git 面板、登录遮罩）全部是自绘 HTML/CSS 覆盖层，**没有** `alert/confirm/prompt`、没有 `window.open`、没有 `<dialog>`（`<dialog>` 仅在本机控制台 `ui.html` 中使用）。
- 覆盖层返回栈：`trackOverlayOpen/Closed`（`execution-ui.js:3361-3426`）在移动视图下 `history.pushState` 写 `cxOverlay/cxOverlayDepth`；`popstate`（`execution-ui.js:21150`）关闭顶层覆盖层。
- 首页守卫（`execution-ui.js:3428-3533`）：手机首页（无弹窗/侧栏关闭）额外压一条历史记录；**第一次系统返回打开网页侧栏**，第二次才离开；独立 PWA 下用 `window.close()`，否则 `history.back()`。
- `isStandaloneDisplay()`（`execution-ui.js:13690-13698`）在普通 WebView 中为 false → `window.close()` 分支不会走。
- 页面自有首页左右滑手势（`execution-ui.js:3437+`）会与 Android 边缘返回/预测性返回叠加。

**设计决定（结合 Mygo 0.11.1 Android 宿主的实际返回行为）**：

> 实施时核对 Mygo 0.11.1 Android 宿主源码发现：`HostImpl.back()` 先调用 `Navigation.back()`，只要栈上有 Push 的窗口就**直接 pop 掉该窗口**，不会先把返回交给 WebView 页面 history（`HostImpl.kt` `back()` / `Navigation.canPop()`）。因此「Push 一个独立 WebView 窗口」做不到「返回先关页内弹窗」——已改为嵌入式 WebView。

1. **设备页使用根窗口内全屏嵌入式 WebView**（`Window.NewWebView` + `ui.WebView`），不 Push 独立 Web 窗口，也不绘制原生标题栏：
   - 设备页视图根元素每帧调用 `OverlayShortcut(0, ui.KeyEscape)` / `OverlayShortcut(0, ui.KeyBack)`：Mygo 的 native UI 据此上报 surface `back available`，Android 全面屏返回手势/返回键交给 ui（`HostImpl.back()` → `surface.back()` 发送 Escape/KeyBack），而不是把 App 退到后台；
   - 回调里先用 `Page.EvalContext` 调页面壳辅助函数 `window.__bridgeShellBack()`：
     - 返回 `true`：页面已处理（关闭顶层弹窗/面板、关闭侧栏抽屉、或从会话详情回到页内列表），壳层不动；
     - 返回 `false`：页面已在首页且无浮层 → `closeMachine()` 销毁 WebView 回设备列表；
   - 旧版执行页没有 `__bridgeShellBack` 时：读取其 `history.state`（`cxHomeGuard` / `cxOverlayDepth` / `cxPane==='detail'`）判断是否有页内可返回内容；有则执行页面 `history.back()`（真机发现 Android WebView 的 `goBack()` 不遍历 same-document `pushState` 条目），否则回设备列表；
   - Android 预测性返回由 `handleOnBackPressed` 承接（未接 Router，不做跟手预览动画）；真机自动化用 `input key Escape` 走同一 `surface.back` 路径验证过：首页→列表、弹窗→关弹窗、详情→页内列表→设备列表。
2. **已确认：做 `?shell=1` 壳模式**。页面首页原本会压一条「首页守卫」历史条目（第一次返回打开网页侧栏），在嵌入式方案下也不该出现；约定如下：
   - WebView 加载 `base_url/?shell=1`；页面在该参数下**跳过首页守卫历史条目与首页左右滑退出逻辑**（`armHomeGuard` / `requestHomeExit` / `handleHomeBackGesture` 相关），不再执行 `window.close()` / 首页 `history.back()`；
   - 页面额外暴露 `window.__bridgeShellBack()`：按「顶层弹窗/覆盖层 → 侧栏抽屉 → 会话详情→列表 → 其余 false」的顺序处理返回；
   - 覆盖层返回栈（`trackOverlayOpen/Closed` + `popstate`）**保持不变**：返回先逐层关弹窗/面板；
   - 覆盖层全关且在首页时 `__bridgeShellBack()` 返回 false → 壳层关闭设备页回列表；
   - 页面内的 URL 同步（`paneUrlFor` / `syncUrl` / `history.replaceState/pushState`）保留 `shell=1` 查询参数，避免后退/刷新后丢失壳模式；页面显隐/主题/偏好/接口请求不受影响；
   - 不带 `shell=1` 时行为与现在完全一致（网页端/浏览器/PWA 零变化）；
   - 该改动位于桥接仓库 `control/execution-ui.js`（+ `test/`），属已确认的服务端小改（§12.2），**已随桥接层 v0.3.80 发布**（`?shell=1` 见 `daf1a9c`，`__bridgeShellBack` 见 `0301b97`，tag `v0.3.80`）；App 对未包含该参数的旧版服务端自动退化（首页返回先触发页面首页守卫打开侧栏，再按一次回列表），不报错。
3. 覆盖层在 WebView 中正常渲染；键盘/安全区问题见 §7.5；页面自建的「再返回一次退出页面」提示在壳模式下不再触发。
4. **侧栏「返回设备列表」入口**（0.2.4，§23）：壳模式下页面左侧栏头部在设置按钮左侧显示图标按钮（`#shellDeviceList`，`devicesBack` 图标，aria/title「返回设备列表」）。仅当宿主壳预置了 `window.__bridgeShellOpenDeviceList()` 时显示：App 在 PreloadScript 注入该函数，调用时导航到同源哨兵路径 `/__bridge_shell__/device-list`；`OnWillNavigate` 识别后取消导航并 `closeMachine()` 直接回设备列表（不经过页面返回栈）。浏览器 / PWA / 旧版 App 没有该函数，按钮隐藏，默认行为不变；旧版页面（< 0.3.84）无该按钮，新版 App 中自然不显示。

### 7.5 键盘与安全区

- 页面使用 `100dvh`、`env(safe-area-inset-top/bottom)`、`window.visualViewport`（`execution-ui.js:4693, 4856-4857`；`execution.css` 多处）适配手机键盘/刘海。
- Mygo Android 宿主源码：`WebWindow.kt` 的 `insetsChanged()` 按系统栏与键盘 inset 布局（`windowSoftInputMode="adjustResize"`），`HostWindow.covered()` 提供 inset；嵌入式 WebView 位于原生 UI 安全区内，需真机确认键盘弹起时底部弹层/输入框是否被遮挡、以及 `env(safe-area-inset-*)` 是否重复留白。
- 若真机出现遮挡/双重安全区：用小程序调整原生窗口布局（例如顶部栏高度、是否额外 padding）或向 Mygo 反馈；属于真机验证项 S4。

### 7.6 明文 HTTP（局域网）

**已确认：Release 仅支持 HTTPS**（固定域名 / 快速隧道 / 外部入口），不为 Release 做局域网明文放行；`http://` 地址仅 Debug 构建允许，用于开发调试。

- **Go 侧 `net/http`**：不受 Android「cleartext traffic」策略限制（该策略约束 Java/WebView 网络栈），Debug 构建下 `http://<LAN-IP>:3590` 的壳层请求可用。
- **WebView 侧**：Android 9+ 默认阻止明文 HTTP；Mygo 0.11.1 生成的 manifest 没有任何明文放行配置（也没有 network security config 入口；文档里提到的 `cleartextLocalhost` 在 0.11.1 代码中不存在），因此 Android 构建统一只接受 `https://` 地址：App 在 Android 上直接拒绝 `http://` 并提示「仅支持 HTTPS 地址（固定域名 / 快速隧道）」；桌面开发构建（`runtime.GOOS != "android"`）允许 `http://` 便于本机联调。
- 后续如确有局域网明文需求，再由 Mygo 插件/native module 注入 `networkSecurityConfig` 或 `usesCleartextTraffic`（插件可带 Android 源码、manifest 条目与 Gradle 依赖），不属于本期范围。

### 7.7 已核实的页面行为清单（实施依据）

| 项 | 现状 | 对方案 A 的影响 |
|---|---|---|
| 登录遮罩 | 页内覆盖层；三模式（密钥/动态码/两者）；`#k=` 旧链接兼容并清 hash | 可直接用；壳层预置 Cookie 可跳过 |
| 轮询 | 约 1.2s ETag 轮询；SSE 仅当前会话（fetch stream + headers） | 页面自己维护；壳层不复用页面轮询 |
| 弹窗 | 全部自绘覆盖层；无 `alert/confirm/prompt`、无 `window.open`、无 `<dialog>` | WebView 正常渲染，无需 JS 对话框回调 |
| 返回/弹窗关闭 | `history.pushState` 覆盖层栈 + 首页守卫 + 自建首页滑动 | 嵌入式 WebView + 壳层 `OverlayShortcut(KeyBack/Escape)` → `Page.GoBack()` / 首页回列表；`?shell=1` 去掉首页守卫（真机验证） |
| 文件选择 | `<input type=file>`；仅对「小米 UA + standalone」探测并弹兜底提示（`execution-ui.js:13684-13702, 13810-13826`） | 已核对 Mygo 0.11.1 Android `WebWindow.kt`：实现 `onShowFileChooser`（`FileChooserParams.createIntent()` + 系统选择器）与 `onPermissionRequest`（先问 `SetPermissionHandler`，再申请系统 `RECORD_AUDIO`/`CAMERA`）；真机验证（S5/S6） |
| 语音 | `getUserMedia` + AudioContext；`voiceSecureContext()` 要求 https 或 localhost（`execution-ui.js:6041-6049`） | 局域网 http 下语音不可用（页内会提示）；https + 麦克风权限可用 |
| 下载 | blob + `a.download`（`execution-ui.js:14245`） | WebView 需 `OnWillDownload`，blob 支持待验证 |
| 复制 | `navigator.clipboard` 不可用时回退 `execCommand('copy')`（`execution-ui.js:13777-13807`） | http 非安全上下文仍可用 |
| Service Worker | 仅在 `isSecureContext` 时注册（`execution-ui.js:21177`） | 非安全上下文跳过，不影响 |
| 退出 | `POST /auth/logout` 后 `location.reload()` | WebView 正常；壳层可清 Cookie/Secret |
| 主题/偏好 | 服务端 `execution-ui-settings.json` 跨设备同步 | WebView 自动共享 |

### 7.8 待真机验证清单（Phase 0 Spike）

见 §9.1；每一项都要给出「通过 / 不通过 / 规避方案」结论，并记录机型、Android 版本、WebView 版本。

---

## 8. 项目结构（拟）

```text
cursor-bridge-app/
├─ README.md
├─ docs/
│  └─ design.md              # 本文件
├─ .gitignore
├─ go.mod
├─ main.go                   # 入口：Mygo App 装配
├─ mygo.json                 # Mygo 工程配置（由 mygo 模板生成后填写）
├─ internal/
│  ├─ bridgeclient/          # 纯 Go：执行服务协议客户端（无 Mygo 依赖，可单测/复用）
│  │  ├─ client.go
│  │  ├─ auth.go
│  │  ├─ state.go
│  │  ├─ sse.go
│  │  ├─ errors.go
│  │  └─ *_test.go
│  ├─ profiles/              # 机器 profile 模型、存储、Secrets 封装
│  ├─ monitor/               # 多机状态轮询与 waiting 检测（Phase 2）
│  ├─ notify/                # 通知后端抽象（前台 / 前台服务 / FCM）（Phase 2）
│  ├─ host/                  # Mygo 窗口、WebView 宿主、宿主回调、Cookie 预置
│  └─ ui/                    # 原生壳界面（机器列表、添加/编辑、设置）
├─ plugins/                  # 仅当官方插件不足时的自写 native module / plugin（如文件选择器 / cleartext 配置）
└─ test/                     # 集成测试辅助（如启动真实 execution-server 的脚本）
```

### Mygo 工程配置（已确认标识与版本范围；其余字段以 `mygo` 模板为准）

```jsonc
// mygo.json（示意）
{
  "name": "Cursor Bridge",
  "identifier": "com.cursorbridge.app",
  "version": "0.1.0",
  "android": {
    "minSdk": 26,
    "abis": ["arm64", "amd64"],   // 发布构建用 -platform android/arm64，只保留 arm64-v8a
    "permissions": ["CAMERA", "RECORD_AUDIO", "POST_NOTIFICATIONS"],
    "cleartextLocalhost": true
  }
}
```

- 应用名 `Cursor Bridge`，包名 `com.cursorbridge.app`；`minSdk 26`；**发布只保留 `arm64-v8a`**（`mygo build -platform android/arm64`，或发布时把 `android.abis` 设为 `["arm64"]`）；开发/模拟器可带 `amd64`（x86_64）。
- 插件按需引入：`camera`（扫码）、`preferences`/`sqlite`（profile）、`permissionflow`（权限流程）、`push`（Phase 2 若选 FCM）、`background`/`backgroundaudio`（Phase 2 若选保活）。
- 构建：`mygo doctor`、`mygo dev -platform android`、`mygo build -platform android/arm64`（APK+AAB）、`mygo publish -platform android`。

### 面向未来平台（iOS / 桌面端）的分层约定

本期只交付并验证 Android，但代码按「同一份 Mygo 代码可兼顾 iOS 与桌面端」组织：

- `internal/bridgeclient`、`internal/profiles`（除 Secrets/存储实现）、`internal/monitor`：**纯 Go、不 import Mygo**，可单测、可跨平台复用；
- 平台能力收敛到接口后：`WebViewHost`（加载远程页面、权限/下载/导航回调、Cookie 预置）、`SecretStore`（Android Keystore / iOS Keychain / 桌面）、`Notifier`、`QRScanner`；各平台提供实现，业务层只依赖接口；
- UI 使用 Mygo `ui` + `ui/mobile`（桌面/平板自动走响应式），避免在业务层调用 Android-only API（如 `mygo.JavaVM`/`AndroidContext`）；
- 不引入仅在 Android 存在的第三方库到纯 Go 包；构建与签名脚本按平台分开。

---

## 9. 阶段计划与验收

### 9.1 Phase 0：Spike（1–3 天，真机）

目标：把方案 A 的所有 Android/Mygo 未知项一次验证掉，产出结论与调整。

| # | 验证项 | 通过标准 | 不通过时的应对 |
|---|---|---|---|
| S1 | Mygo 工程跑通 | `mygo doctor` 无阻塞项；`mygo dev -platform android` 真机启动；release `mygo build` 出 APK | 固定 Mygo 版本、修环境（SDK/NDK/JDK17） |
| S2 | WebView 加载远程执行页（https 固定域名/隧道） | 页面完整显示；登录遮罩可输入；会话列表/详情正常；SSE/轮询正常 | 记录 Mygo/WebView 限制，必要时用 `PreloadScript`/降级 |
| S3 | 局域网 http 加载（仅 Debug/开发记录） | 记录 Debug 与 Release 下 WebView 加载 `http://LAN-IP:3590` 的实际行为（Release 明确只支持 HTTPS，不作为阻塞项） | 文档写明支持范围；如需再做 networkSecurityConfig 插件 |
| S4 | 弹窗、返回与键盘 | 打开/关闭新建会话、消息操作、确认等弹窗正常；返回逐层关弹窗（首页返回交还壳层用 `?shell=1` 验证）；键盘不遮挡底部弹层输入 | 壳模式参数（§12.2）/ 原生 inset 调整 |
| S5 | 文件选择与上传 | 附件面板点「照片/拍照/文件」能调起系统选择器并上传成功 | 写 native module/plugin 桥接 `onShowFileChooser`；或原生入口替代 |
| S6 | 麦克风与语音 | https 下 `SetPermissionHandler` 放行后语音输入可用；http 局域网页内提示不可用（符合预期） | 权限回调调整；文档说明语音需 https |
| S7 | 下载 | 文件预览/附件下载行为明确（可保存或可接受提示） | `OnWillDownload` 实现保存到下载目录 |
| S8 | Cookie 预置 | `mygo.Cookies.Set` 写入 `bridge_exec_session` 后，WebView 打开页面直接进入；App 重启后 Cookie 仍在（或可重新预置） | 放弃预置，页面每次输 key/动态码；壳层单独存 cookie 轮询 |
| S9 | Go 客户端链路 | 对真实执行服务跑通 key / totp / key+totp、Overview/State ETag、403 自动重登、401 提示 | 修 bridgeclient 或确认服务端行为 |
| S10 | 扫码与 Secrets | camera 插件扫控制台二维码得到纯地址；Secrets 存取 key/cookie | 手填地址兜底；Secrets API 调整 |

产出：`docs/spike-notes.md`（验证记录与最终决定），并据此更新本方案。

### 9.2 Phase 1：MVP（1–2 周）

范围：

- Mygo 工程骨架、`internal/profiles`、`internal/bridgeclient`（auth / overview / state / live / errors / tests）。
- 原生壳：机器列表、添加机器（扫码/手填、三模式认证、`/healthz` 校验；Release 仅接受 `https://`）、编辑（名称/地址/认证方式）、删除（清 Secrets + WebView Cookie）、下拉刷新、状态展示（在线/离线/需验证/限流）。
- WebView 宿主：根窗口嵌入式 WebView，加载 `base_url/?shell=1`；`SetPermissionHandler`/`OnWillDownload`/`OnWillNavigate`/`SetWindowOpenHandler`、Cookie 预置/回读同步、`OverlayShortcut` 返回处理、顶部细原生栏（返回列表/刷新）。
- 桥接仓库配套小改：`execution-ui.js` 支持 `?shell=1` 壳模式（+ 测试；默认行为不变，见 §12.2）。
- 凭据持久化（Secrets）、App 重启恢复（机器列表 JSON + Secrets；WebView 会话 Cookie 回读同步）。
- 基础设置页（清除凭据、关于、隐私/使用边界说明）。
- release 构建脚本（仅 arm64）与 README 运行说明。

验收：

1. 能添加 2 台以上机器（均为 https 地址，如固定域名 / 隧道 / 外部入口；Debug 构建可加局域网 http），各自登录方式不同（key / key+totp / totp）。
2. 进入每台机器能完成网页端全套核心操作（看会话、发消息、停止、回答 AskQuestion、传图）；系统返回在页内先关弹窗/回会话列表，到页面首页再返回回机器列表（`?shell=1`），顶部「‹ 列表」随时直接回列表。
3. PC 执行服务重启后，回到 App 自动换 token 不要求重登；密钥轮换/禁用后进入 401 → 提示重登。
4. 快速隧道换址后：卡片显示离线/地址失效提示；编辑地址后可重新登录使用。
5. App 杀进程重开：机器列表与凭据仍在；进入页面免登录（或按降级方案输一次）。
6. 无密钥/ Cookie 出现在日志、崩溃信息、导出文件里。

### 9.3 Phase 2：多机状态与前台通知（2–4 周）

- `internal/monitor`：多机错峰轮询 + waiting 检测（§5.5）；机器卡片显示运行中/等待回答数/角标。
- 前台通知 + 应用内提示（MVP 已确认范围）；通知去重（interactionId）、点击通知打开对应机器/会话。
- 后台通知：本阶段按实际需要再评估选型——「保持连接」前台服务（常驻通知 + 轮询/SSE，明确耗电说明）或 FCM（见 §12.3）；未确认前不实现。
- 多机地址漂移处理：快速隧道失效提示、重新扫码/编辑地址流程、换 origin 后重登引导。
- 认证续期体验：TOTP 重新输码引导、恢复码入口、429 冷却提示。

### 9.4 Phase 3：打磨（按需）

- Deep link / appLinks（配对链接）、从系统分享/剪贴板粘贴地址、导入导出（不含密钥）。
- 可选服务端小改动落地：`instanceId`（`?shell=1` 已在 Phase 1 配套）。
- 可选：原生会话核心页（列表/详情/发送）作为 WebView 不可用时的降级。
- 可选：用同一份 Go 代码适配 iOS / 桌面端（见 §8 分层约定；不属于本期验收）。
- 发布：图标/启动屏/主题、加固误触与空态、性能（启动时间、WebView 内存）、隐私说明。

### 9.5 总体验收清单

> 完成状态（2026-12-31 收尾，详见 §16）：`[x]` 已完成并验证；`[ ]` 未完全完成（附缺口说明）。

- [x] 多机（≥2 台）并行管理与切换，互不串 Cookie/token。→ 每设备独立 `bridgeclient`（独立 Cookie jar / token / ETag），单测覆盖；真机验证真实桥接设备 + 隔离测试服务第二台（添加/编辑/删除/离线/在线）；两台同时在线并行刷新的长时间真机联测未做。
- [ ] 三认证模式全通过；恢复码可用；`totp_required` 自动切模式。→ 连接密钥模式真机全链路通过；仅动态密码 / 密钥+动态密码 / 恢复码在 `bridgeclient` 与假服务端单测通过，未用真实 TOTP 登录真机；`totp_required` 仅错误文案提示（未做表单自动切换）。
- [x] Host 421 / Origin 403 / token 403 / 401 / 429 / 503 / 网络错误均有明确 UI 文案与正确动作。→ `FriendlyError` + `classifyStatus` 单测覆盖；真机验证离线（502/网络）与 429 退避逻辑。
- [x] WebView 页面弹窗、返回（弹窗 → 详情 → 首页 → 设备列表）、复制、文件选择与上传符合 §7 结论。→ 返回与弹窗经自动化（`HostImpl.back` 同路径）验证；附件面板/系统照片选择器拉起、上传链路已验证；真实手选返回、键盘弹起细节、下载未完成（见下行）。
- [ ] 下载行为：`OnWillDownload` 目前是空回调，未实现保存到下载目录，blob 下载未验证。
- [x] Release 构建添加机器仅接受 `https://` 地址；拒绝 `http://` 并给出提示。→ 实际实现为 Android 构建（含 Debug）一律仅 HTTPS，比设计更严格（§7.6）。
- [x] 纯 Go 包（`bridgeclient`、`profiles`）不依赖 Mygo/Android。
- [x] 无密钥/Cookie 泄漏（日志、错误、导出、截图）。→ 密钥/Cookie 仅存 Android Keystore；不打印、不写日志；错误文案脱敏。
- [x] Release 构建可安装；局域网 http 与 https 的最终支持范围有明确结论。→ Release APK 已真机安装；Android 仅接受 HTTPS。

---

## 10. 测试计划

- **单元测试（Go）**：`bridgeclient` 用 `httptest` 假服务端（§6.5）；`profiles` 的持久化与 Secrets 抽象（用内存实现）。
- **集成测试**：临时 `CURSOR_BRIDGE_HOME` 启动真实 `control/execution-server.js`（参考 `test/execution.test.js`），覆盖 auth 模式/撤销/限流/ETag。
- **真机矩阵**：Android 10 / 12 / 14 / 15（含 Android 16 edge-to-edge 变化）；MIUI/HyperOS + 类原生；arm64 真机；模拟器 x86_64。
- **网络矩阵**：局域网 http（同网段）、公网 https 固定域名、快速隧道（含换址）、离线/弱网/切 Wi-Fi。
- **手工验收**：按 §9.5 清单执行并记录；Spike 结论写入 `docs/spike-notes.md`。

---

## 11. 风险与对策

| 风险 | 影响 | 对策 |
|---|---|---|
| Mygo 移动端较新、文档/API 变动 | 宿主能力不足或行为不符预期 | Phase 0 先 Spike，固定 Mygo 版本；保留插件/原生模块兜底；关注上游更新 |
| WebView 明文 HTTP（局域网） | 局域网 http 页面在 Release 可能被拦 | 已确认 Release 仅支持 HTTPS；Debug 仅作开发记录；后续确有需求再做 networkSecurityConfig 插件 |
| 远程 WebView 文件选择回调缺失 | 附件上传「点了没反应」 | 已核对 Mygo 0.11.1 Android `WebWindow.kt` 有 `onShowFileChooser`；真机 S5 验证；异常则写 native module 兜底 |
| 页面首页守卫与壳层返回冲突 | 返回需按两次 / 体验不一致 | 已改为嵌入式 WebView + `OverlayShortcut` 返回处理 + `?shell=1`（§7.4，已实现）；旧版服务端自动降级 |
| `?shell=1` 需改桥接仓库网页脚本 | App 与网页端版本需协调 | 参数向后兼容：旧版服务端自动退化；改动仅 `execution-ui.js` + 测试，默认行为不变 |
| 键盘/安全区/预测性返回手势 | 弹窗被遮挡、误触退出 | 真机矩阵验证；宿主 insets/softInputMode 调整；必要时壳模式 |
| Cookie 预置在 Android WebView 不可靠 | 每次进页面要登录 | 退化：页面登录兜底；壳层独立 Cookie + Secret 存储，仍可做状态轮询 |
| 快速隧道换址 | 旧 profile 失效、Cookie 失效 | 提示重新扫码/编辑地址；建议用户用固定域名；地址变化邮件通知（PC 端已有） |
| TOTP 设备 Cookie 过期/换绑 | 需再次输 6 位码 | `needs_auth` 状态 + 一键验证入口；支持恢复码；避免无意义自动重试触发 429 |
| 后台通知能力弱 | 多机等待提醒不及时 | 已确认 MVP 只做前台通知（不承诺后台提醒）；Phase 2 再评估前台服务或 FCM；README/设置页说明 |
| 网页端持续演进（21k 行 JS） | 宿主行为回归、弹窗/手势变化 | 页面复用自动获得新功能；每次桥接大版本回归 Spike 清单 S2–S7 |
| 安全：密钥/Cookie 泄漏 | 未授权控制会话 | Secrets（Keystore）；日志脱敏；不导出凭据；仅允许配置 origin 导航；页面 untrusted 不给 Go 绑定；删除机器清 Cookie；遵循服务端 fail-closed |
| 服务端协议变化 | 壳层轮询/登录失败 | 锁定兼容版本 ≥0.3.77；bridgeclient 宽松解析；集成测试对真实服务端 |

---

## 12. 服务端小改动（与网页端兼容）

> 改动都在 `magpie-agent-cursor-bridge-enhanced` 仓库，需另行评估/排期；其中 §12.2 `?shell=1` 已确认并在 Phase 1 配套实现，其余为可选项。

### 12.1 `host.instanceId`（稳定机器身份）

- `hostIdentity()` 返回 `{name, system, custom, instanceId}`；`instanceId` 为执行服务首次启动生成并持久化在 `<config>/bridge-settings.json`（或独立文件）的 UUID。
- 用途：App 换地址/换域名后仍能认出同一台机器（提示合并、保留用户备注）；`state`/`overview`/`stream hello` 都带上（`unchanged` 响应也带）。
- 兼容：新增字段，旧客户端忽略。

### 12.2 页面壳模式 `?shell=1`（**已确认，Phase 1 配套**）

- `execution-ui.js` 在 URL 查询参数 `shell=1` 时：
  - 跳过首页守卫条目与「首页左右滑退出页面」逻辑（不 `window.close()` / 首页 `history.back()`）；
  - 覆盖层返回栈保持不变（返回键先逐层关闭弹窗/面板）；
  - 覆盖层全关且在首页时，系统返回直接交还壳层（由 Mygo 关闭 WebView 窗口 / 回机器列表），不再需要「按两次」；
  - `history.replaceState/pushState` 的 URL 同步保留 `shell=1`，刷新/后退不丢；
  - `isStandaloneDisplay()` 逻辑不变；
  - 侧栏头部「返回设备列表」入口（0.3.84+）：仅在 `SHELL_MODE` 且宿主壳提供 `window.__bridgeShellOpenDeviceList()` 时显示并调用；无该函数时保持隐藏（`hidden`），设置按钮的靠右布局不变（`[hidden]` 相邻选择器兜底）。
- 只影响页面脚本，不影响 API 与安全模型；网页端 / 浏览器 / PWA 默认行为不变。
- App 侧：WebView 加载 `base_url/?shell=1`；对未包含该参数的旧版执行服务自动退化。

### 12.3 FCM 推送（仅当 Phase 2 选择 FCM）

- 执行服务新增：`POST /api/execution/push/register`（保存设备 FCM token，0600 文件或 SQLite；需鉴权与限流）、在 interaction 出现 / 会话等待输入 /（可选）完成时经 FCM HTTP v1 发送通知；
- App 侧用 `plugins/push`：`Configure(Firebase{ProjectID, AppID, APIKey, SenderID})` → `Register()` 取 token → `OnMessage`/`OnOpened` 处理点击进入对应机器/会话；
- 需要用户提供 Firebase 项目（`google-services.json` 对应参数）；多机时每台 PC 各自向自己的 token 列表发送（或由中继统一发，另行设计）。

---

## 13. 已确认决策与待定项

### 13.1 已确认（2026-12-31）

| 项 | 决定 |
|---|---|
| 应用名 / 包名 | `Cursor Bridge` / `com.cursorbridge.app` |
| Release 网络 | 仅支持 HTTPS（固定域名 / 快速隧道 / 外部入口）；局域网 `http://` 仅 Debug 调试，不作为 Release 承诺 |
| 返回键体验 | 做 `?shell=1` 壳模式：网页跳过首页守卫与首页滑动退出，系统返回在首页直接交还壳层（§7.4、§12.2，桥接仓库小改，默认行为不变） |
| 后台通知 | MVP / Phase 1 只做前台通知；后台通知在 Phase 2 再评估（前台服务 / FCM） |
| 仅动态密码设备 | 接受 Cookie 过期或重绑后重新输入 6 位动态码/恢复码（不改服务端凭据模型） |
| Android 版本 / ABI | `minSdk 26`；发布包仅 `arm64-v8a`；开发/模拟器可带 `x86_64` |
| 未来平台 | 兼顾 iOS 与桌面端：本期只交付 Android，但 `bridgeclient` 等纯 Go、平台能力抽象，后续可用同一份 Mygo 代码适配（§8） |
| 仓库 | 方案文档作为 `cursor-bridge-app` 初始提交写入 `main` 分支 |

### 13.2 待定（实施中确认）

1. 应用图标 / 启动屏 / 主题色；版本号策略（建议跟随 `v0.x.y`）。
2. 若 Phase 2 选择 FCM：Firebase 项目与 `google-services.json` 参数；服务端推送改动排期。
3. `?shell=1` 在桥接仓库的发布版本号（App 需兼容未包含该改动的旧版服务端）。
4. 应用内「日志导出」「关于」页的具体文案与隐私说明。
5. 是否提供外部入口（自建反代）地址的 UI 标签/提示细节。

---

## 14. 参考

### 服务端（`../magpie-agent-cursor-bridge-enhanced`）

- `README.md`「手机远程控制（Beta）」「2.4 网页端远程控制会话原理」「2.5 远程隧道控制原理」
- `docs/remote-control-design.md`：鉴权/密钥/TOTP/Host/Origin/隧道/二维码/接口清单/安全不变量
- `docs/remote-control.md`：用户操作、快速隧道/固定域名、手机端使用、排障
- `docs/remote-voice-design.md`：语音能力方案
- `control/execution-server.js`：`84-95`（常量）、`149-244`（Host/Origin 白名单）、`2177-2179`（流限制）、`2736-2781`（流鉴权）、`2983-3045`（SSE）、`3327-3546`（守卫与 `/auth`）、`3548-3640`（附件）、`3647-3670`（overview）、`3827-3889`（live）、`3891-3983`（state/settings）、`4449+`（sessions/message/interrupt/interactions 等）
- `control/execution.js`：`readExecutionState`（`2775-2824`）、`readExecutionOverview`（`570-590`）、`readExecutionLiveState`（`1965-2032`）、`executionEtag`（`2829-2841`）
- `control/execution-ui.js`：`3361-3426`（覆盖层返回栈）、`3428-3533`（首页守卫/退出）、`6041-6049`（语音安全上下文）、`13684-13702`/`13730-13826`（小米 PWA 文件选择兜底）、`14245`（下载）、`13777-13807`（复制兜底）、`21150/21177`（popstate / SW）
- `control/execution.html`：`5`（viewport）、`244-567`（各弹窗/覆盖层）
- `control/execution-uploads.js`：`36-37`（上传大小上限）、`270+`（raw body 保存）

### Mygo（<https://github.com/egoist/mygo>）

- `docs/mobile/README.md`：移动端运行模型、工具链、构建/发布、生命周期、返回键、键盘/安全区、存储与 Cookie
- `docs/mobile/interface.md`：移动端 UI/导航/手势/输入/phone widgets
- `docs/mobile/plugins.md`：native modules、JSON 插件、Kotlin 宿主与权限
- `docs/configuration.md`：`android.*` 配置（`minSdk`、`abis`、`permissions`、`identifier` 等；0.11.1 代码中无明文 HTTP 放行配置项）
- `docs/frontend.md`：远程页面 `LoadURL`、untrusted page、`SetPermissionHandler` / `OnWillDownload` / `SetWindowOpenHandler` / `OnWillNavigate`
- `docs/app.md`：`mygo.Cookies`（Set/List/Delete/Clear）、Cookie 字段、Sessions
- `plugins/camera`：CameraX + ZXing 扫码（`OnCode`、`ReadCodes`、`TakePhoto`）
- `plugins/push`：FCM（Android）`Configure`/`Register`/`OnMessage`/`OnOpened`
- `plugins/background`：WorkManager（Android）/ BGTaskScheduler（iOS），最小 15 分钟周期

---

## 15. 实施记录（2026-12-31）

### 15.1 开发环境（本机）

- Go 1.27.5（`D:\Tools\go`；系统原为 1.22.4）
- Mygo CLI 0.11.1（`go install github.com/egoist/mygo/cmd/mygo@latest`；go.mod 以 `tool` 固定同版本）
- JDK 17（`C:\Program Files\Java\jdk-17`）
- Android SDK（`D:\Android\Sdk`）：platform-tools 37.0.3、platforms;android-36、build-tools;36.0.0、ndk;29.0.14206865
- 环境变量：`ANDROID_HOME`/`ANDROID_SDK_ROOT=D:\Android\Sdk`、`JAVA_HOME=JDK 17`；`GOPATH=D:\Tools\gopath`、`GOPROXY=https://goproxy.cn,direct`
- 构建命令：`go tool mygo build -platform android/arm64`

### 15.2 已验证事项（无需真机）

| 项 | 结论 |
|---|---|
| 构建 | `go tool mygo build -platform android/arm64` 成功产出 `build/android/cursor-bridge-0.1.0.apk`（15.2 MB）与 `.aab`（8.5 MB），debug key 签名（未配置 release keystore） |
| Go 测试 | `go test ./...` 全通过：`bridgeclient`（三认证模式 / 403 自动重登 / 401/429/421/503 / ETag / Cookie）、`profiles`（CRUD / Secrets / 文件存储 / 损坏文件报错）、`app`（配对解析 / 状态分类 / 无头 UI：空态、tab 切换、机器卡片、删除弹窗、三种编辑器模式） |
| 桥接仓库改动 | `control/execution-ui.js` 增加 `SHELL_MODE`（`?shell=1` 跳过首页守卫/首页滑动退出等 7 处）；`test/execution.test.js` 增加断言；`node --test test/execution.test.js`：26 pass / 47 skip（缺 sqlite3 的 DB 用例）/ 0 fail |
| 真实桥接探测 | `bridgeclient` 直连本机真实桥接 `https://tunnel-2.example.com`（读取现有 key 模式密钥，仅用于登录，不打印/不落盘）：`/healthz`、`/auth`（key）、`/overview`（host=Windows / DESKTOP-525VKL7，4 个项目）、ETag `unchanged`、Cookie 30 天均通过 |
| 隔离测试服务 | 临时 home（`test/tmp/home`）+ 复制 `bridge.db` + 测试密钥 + `node control/execution-server.js --port 13591 --host 127.0.0.1`（sqlite3 用 Android platform-tools 的 `sqlite3.exe` 加入 PATH）；经 localhost.run HTTPS 隧道（`https://1dcda218d12acc.app.lhr.life`）探测 `/auth`/`overview`（host=测试机）通过；`/execution-ui.js` 含 `SHELL_MODE` |
| Mygo 0.11.1 源码核对 | Android `WebWindow.kt` 已实现 `onShowFileChooser`、`onPermissionRequest`、`insetsChanged`（insets/adjustResize）；生成的 manifest 无明文放行；Android `HostImpl.back()` 先 pop Push 窗口 ⇒ 机器页改为嵌入式 WebView + `OverlayShortcut`；`mygo.Cookies` 的 jar 不返回 Max-Age 过期时间 ⇒ `bridgeclient` 自行记录 Cookie 过期 |

### 15.3 已实现功能（Phase 1 MVP）

- `internal/bridgeclient`：`Auth`（key / totp / key+totp；`X-MagpieBridge-Key` 只在登录时对 key/key+totp 发送，普通请求只在 key 模式发送 key 头）、Cookie jar + 持久化记录（值/过期/Origin）、`Overview` / `Live`（ETag、`host`、`interactions`）、403 `控制口令无效` 自动重登一次、401/429/421/503 错误分类与中文提示、地址规范化/校验。
- `internal/profiles`：机器 profile（UUID、Label/BaseURL/AuthMode/Host 缓存/状态/时间）、文件存储（原子写；坏文件报错不覆盖）、Mygo Secrets 适配（Keystore）、CRUD、凭据清理、状态保存与主机改名同步。
- `internal/app`：
  - 机器列表（状态 / 运行中 / 等待输入、下拉刷新、左滑编辑/删除、空态、提示条、添加 FAB）；
  - 添加/编辑（Android 仅 HTTPS、桌面开发允许 http、`/healthz` + `Auth` + `Overview` 验证、三模式表单、二维码纯地址/旧 `#k=` 解析、camera 扫码预览；编辑留空沿用凭据、换 origin 清旧 Cookie、`totp_required` 提示切换模式）；
  - 删除（确认弹窗、清 Secrets + WebView Cookie）、清除全部凭据（确认弹窗）；
  - 嵌入式机器页（`?shell=1`、顶部「‹ 列表 / 机器名 / 刷新」、Cookie 预置、`SetPermissionHandler`（仅本机 origin 麦克风/相机）、下载默认保存、导航仅限本机 origin、拒绝 window.open、登录后 Cookie 回读同步）；
  - 返回键（`OverlayShortcut(KeyBack/Escape)` → `Page.CanGoBack ? GoBack : closeMachine`）；
  - 状态监控（启动 / 回前台 / 15s 定时 / 手动刷新；并发 4；ETag；`Live` 统计等待输入（最多 2 个运行中会话）；429 退避；`needs_auth` / `offline` 分类）；
  - 设置 / 关于页（刷新、清凭据、HTTPS 说明、后台通知未启用说明、Keystore 说明）。

### 15.4 尚未完成 / 明日真机验证

- **真机 E2E（USB 连接）**：S1–S10，重点验证 WebView 加载/登录、Cookie 预置、系统返回（弹窗 → 详情 → 首页 → 回机器列表）、键盘/安全区、文件选择、相机扫码、麦克风权限、下载；用真实桥接（key / key+totp 设备）与隔离测试服务（HTTPS 隧道 + `?shell=1`）各测一遍。详见 `docs/testing.md`。
- Phase 2：后台通知（前台服务 / FCM 未选型）、通知去重与点击直达、持久化等待状态；SSE 客户端未实现（当前 Overview + Live 轮询）。
- 可选服务端改动：`host.instanceId` 未做；`?shell=1` 已在桥接仓库工作区实现并通过测试，但按要求**未提交**。
- 图标/启动屏/版本策略、release keystore 签名、`mygo publish` 未配置。

### 15.5 真机实测记录（2026-12-31 下午，设备 REDMI K90 Pro Max / Android 17 SDK 37 / 1200×2608 / arm64）

环境与工具：
- USB 连接后 `adb devices` 识别为 `25102RKBEC`；MIUI 默认禁止 `adb shell input`（`INJECT_EVENTS` SecurityException），改用调试构建内置的 Mygo automation 插件（`automation.go` 引入 `plugins/automation`，`mygo build -debug -o build/android-debug`，`MYGO_AUTOMATION=@app` + `adb forward tcp:9000 localabstract:app`）驱动：元素树/按 label 或 id 触发 press/setValue、截图；页面内容用 Chrome DevTools（`webview_devtools_remote_<pid>` → `tcp:9333`）读取 DOM/cookie 与触发页面点击。

真机已验证：
- 安装（`adb install -r`）、启动、空态、底部 tab「设备/设置」切换、重装/强停后设备列表与 Keystore 凭据保留。
- 真实桥接 `https://tunnel-2.example.com` 添加设备（二维码扫码/手填 + 连接密钥；Auth/Overview 通过，卡片显示 host `Windows`/`DESKTOP-525VKL7` 在线）；隔离测试服务添加/编辑/删除设备流程、离线状态（旧隧道失效显示 `无法连接：服务端返回 502 Bad Gateway` / 离线红色）与在线状态（绿色）正常；`共 N 台设备` 底部摘要卡片与在线胶囊显示正常。
- **发现并修复**：Android 端 `mygo.Cookies.*` 实际不可用（`appController` 未实现 Cookie 方法，返回 ErrUnsupported）⇒ 添加设备后打开页面仍要再登录。改为 `PageOptions.PreloadScript` 在页面启动时写 `document.cookie`；真机用 CDP `Network.clearBrowserCookies` 清空 WebView Cookie 后刷新，页面自动登录（无登录遮罩、模型正常加载、Cookie 存在）✅。
- **全屏显示**：按反馈移除设备页顶部原生标题栏，WebView 全屏渲染（400×801 DIP 内容区，状态栏下方至手势条上方）✅。
- **返回（`surface.back` 同路径自动化）**：`?shell=1` 新版页面 `window.__bridgeShellBack` 存在、首页 history 无 `cxHomeGuard`；首页返回→设备列表；弹窗（显示设置）打开→返回关闭弹窗且页面保留→再返回→设备列表；详情→返回页内列表→返回设备列表 ✅。（真机全面屏手势与返回键走同一 `HostImpl.back → surface.back → OverlayShortcut` 路径；因 MIUI 输入注入限制未用 `adb shell input` 验证，需用户手势确认。）
- 旧版页面降级（未带 `__bridgeShellBack`）：按 `history.state` 判断，首页守卫→`history.back()` 打开侧栏，第二次返回回设备列表 ✅（Android `WebView.goBack()` 不遍历 same-origin pushState 条目，已改用页面 `history.back()`）。
- 键盘/安全区：添加设备页聚焦密钥输入框时键盘不遮挡输入框，但底部按钮可能被键盘部分遮挡 ⇒ 表单底部增加 140 内边距并支持滚动（已改，待复测）；WebView 全屏后页面自身顶部图标区在状态栏下方，无重复状态栏 ✅。
- UI 文案：全部「机器」改为「设备」；设备列表改为圆角卡片 + 底部摘要卡片；添加/编辑/删除/设置文案同步更新 ✅。

说明/遗留：
- 为在真机上验证 `?shell=1` + `__bridgeShellBack`，曾临时用工作区版本覆盖本机已安装 0.3.79 发布目录的 `control/execution-ui.js`（备份：`test/tmp/backup-execution-ui.js`）；随后桥接层发布 **v0.3.80**（`0301b97` + `5780f5b`），本机已更新为官方 `0.3.80-hrc3pO`（文件与 HEAD 一致），临时补丁不再需要。
- 隔离测试服务的公网隧道：Cloudflare 快速隧道 429 限流、localhost.run 不稳定（断线换域名）、localtunnel 有浏览器 511 提示页/偶发 408；因此 shell 模式改用「已安装真实桥接临时打补丁」方式在 `https://tunnel-2.example.com` 上验证。
- 待真机补测：全面屏手势返回、文件选择/拍照上传、扫码相机权限与识别、麦克风授权与语音、下载、`key+totp`/`totp` 登录表单（当前真实桥接两个密钥均为 key 模式，双因素以单测覆盖；真实 TOTP 绑定在 `execution-totp.json` 中存在，可临时切回 `key+totp` 验证）。

### 15.6 第二轮真机反馈与修改（2026-12-31 下午）

用户真机反馈后完成：
1. **文案**：界面「机器」全部改为「设备」。
2. **列表标题**：去掉 `mobile.TopBar`（它为返回按钮预留 48dp 左侧空白），改为自定义 52dp 标题行 `PaddingX(16)`，标题与卡片左边距对齐。
3. **底部导航**：去掉 Material 80dp 系统底栏（图标/指示器过大），改为紧凑自绘 54dp 标签栏（0.5dp 分隔线 + 20dp 图标 + 11sp 文字，激活项淡色胶囊 + Accent 色）。
4. **设备列表底部**：设备行包在 16dp 圆角卡片中（0.5dp 分隔线）；底部增加摘要卡片：`共 N 台设备`、`N 在线`（绿色胶囊，全离线为灰色 `全部离线`）、`下拉刷新状态 · 向左滑动设备可编辑或删除`；滚动内容底部留 110dp 避开 FAB。
5. **全屏设备页 + 去掉重复留白**：
   - 移除设备页顶部原生标题栏（返回/刷新栏），WebView 占满窗口可用区域。
   - 发现 Mygo Android 宿主会强制把嵌入式 WebView 置于系统栏内（`HostWindow.covered()` → `WebWindow.insetsChanged()` 给 WebView 加 48dp 顶/20dp 底 margin，`innerHeight=801`），但 WebView 仍向页面报告 `env(safe-area-inset-top)=48px / bottom=20px`，页面 CSS 再次叠加安全区 padding（页面顶栏 `padding-top=60px`、合成输入栏 `padding-bottom=31px`，出现上下各一条空白带）。
   - 解决：`PreloadScript` 注入 `safeAreaOverrideScript`——页面加载后 `fetch('/execution.css')`，把 `env(safe-area-inset-*)` 替换为 `0px` 生成同规则 `<style id="mygo-safe-override">` 追加到文档末尾（同优先级后者生效，不修改原 CSS）；设备页 WebView 元素放入 `ui.Overlay` 覆盖整个窗口框架。真机验证：`topbar padding-top 60→6.67px`、`composer padding-bottom 31→8.9px`、页面与输入框紧贴状态栏/手势条，无空白带、无重复状态栏。
6. **默认设备**：
   - `profiles` 新增 `DefaultStore`（`FileStore` 用 `machines.json.default` 文件持久化、`MemoryStore` 内存实现）、`Repo.DefaultID()/SetDefaultID()`（校验存在、删除默认设备自动清除、加载时忽略失效 ID）。
   - 编辑/添加设备页新增「设为默认设备」开关（首台设备自动默认）；设备卡片右侧显示「默认」标；`App.Start` 启动时若默认设备存在直接 `openMachine` 进入。
   - 真机验证：开关保存后 `machines.json.default` 写入机器 id、卡片显示「默认」、强杀重启 App 直接进入设备页，返回可回设备列表 ✅。
7. **应用图标**：`resources/icon.png` 替换为桥接仓库的 Cursor PWA 图标 `control/pwa/icon-512.png`（黑底圆角方块 + 白色立方体光标）；`mygo build` 生成各密度 `mipmap-*/ic_launcher.png`，已从 APK 解包确认图标正确。
8. **Cookie 免登录复核**：`PreloadScript` 预置 `document.cookie` 方案在清空 WebView Cookie 后刷新仍自动登录 ✅（见 §7.2）。
9. 添加/编辑表单底部增加 140dp 内边距，键盘弹起时可滚动到「验证并保存/保存修改」按钮。
10. 删除真机上的临时测试设备（隔离服务隧道已停用），设备列表仅保留真实桥接设备。
11. **状态栏沉浸感**：窗口背景统一为执行页背景色（浅色 `#F5F5F5` / 深色 `#101217`）——
    - 设备列表/设置页：`view` 中克隆主题并把 `Theme.Background` 设为该色（`c.SetTheme`），同时 `Window.SetBackgroundColor(bg)` 覆盖系统栏区域；系统栏图标明暗由 `mygo.SystemBars.SetStyle` 按背景亮度切换；
    - 设备页：页面加载后及每 3 秒通过 `EvalContext` 读取 `--bg` 计算色并同步窗口背景（页面切换自身主题时自动跟随）；旧页面无 shell 背景立即同步；
    - 真机像素采样：页面模式状态栏 `(300,20)=#f5f5f5` 与页面内容 `(600,300)=#f5f5f5` 一致；列表模式状态栏 `#f5f5f5` 与列表背景一致，无接缝 ✅。
12. **添加设备加号**：替换 Material 方形 FAB 为自绘圆形按钮（56dp 圆形、Accent 背景、主题色柔和投影、圆角线条加号）。
13. **免二次登录复核（全新安装）**：`adb uninstall` + 重新安装（清空 App 数据与 WebView Cookie）→ 通过界面添加真实桥接设备（连接密钥）→ 打开设备页：`gateVisible=false`、`document.cookie` 含 `bridge_exec_session`、页面内容正常加载；首台设备自动设为默认，强杀重开直接进入该设备页且仍无需登录 ✅。

### 15.7 第三轮真机反馈与修改（2026-12-31 傍晚）

用户真机反馈后完成：
1. **底部操作条去色差**：
   - 根因：移动端合成输入栏 `.cx-composer`（背景 `--bg`）内部的白色卡片 `.cx-composer-box`（`--cx-card` + 阴影 + 圆角）与页面背景 `#f5f5f5` 形成明显色差带。
   - 方案：在 `internal/app/webview.go` 的 `safeAreaOverrideScript` 覆盖 CSS 中追加 composer 透明规则——`.cx-composer` 背景 `var(--bg)`、去 `border-top`/圆角；`.cx-composer-box` 背景与边框透明、去阴影；`:focus-within` 保留淡反馈；`.cx-composer-unfold` 透明。随 `<style id="mygo-safe-override">` 注入，不改动网页源文件。
   - 真机验证（CDP 计算样式）：`composerBg=rgb(245,245,245)` 与 `bodyBg` 一致、`borderTopColor` 透明、`borderTopLeftRadius=0px`、`boxShadow=none`；截图确认输入栏与页面背景融为一体，无重复留白、无色差带 ✅。
2. **添加/编辑设备页样式改版**（`internal/app/editor.go`）：
   - 分区卡片布局：「设备信息」「认证」「启动」三组，`formCard` 圆角卡片 + 0.5dp 分隔线，`formField` 统一「标签 + 输入」；扫码按钮与说明行紧凑排布；双因素说明与编辑提示进卡片；错误红色 banner；全宽主按钮「验证并保存/保存修改」（48dp）+ 全宽「取消」（44dp）；页面可滚动（底部 140dp 内边距避免键盘遮挡）。
   - 窗口与主题背景设为执行页背景色（`#F5F5F5` / `#101217`）并同步系统栏，与列表/设备页沉浸风格一致。
   - 真机打开「编辑设备」截图确认新样式 ✅。
3. **语音输入打通**：
   - 根因：`RECORD_AUDIO` 已声明并授权，但 Chromium 报 `Unable to select communication device!`，页面提示「无法开始录音：Could not start audio source」。
   - 修复：`mygo.json` 的 Android permissions 增加 `MODIFY_AUDIO_SETTINGS`（普通权限，安装即授予）。
   - 真机验证：点击 `#composerVoiceInput` 进入录音态（`is-recording`，aria「正在聆听，点击结束并转写」）；再次点击停止 → toast「已转写并填入输入框」，`#composerInput` 得到转写文本 ✅（测试文本已清空）。
4. **图片/文件上传验证**：
   - 上传链路（CDP 注入真实 File）：canvas 生成 PNG 赋给 `#composerImageInput`、文本文件赋给 `#composerFileInput` 并派发 change → 页面压缩图片后上传至 `data/execution-uploads`，服务端落盘；`#composerAttachments` 渲染 `.cx-attachment[data-state=ready][data-kind=image|file]`（512B 图片 + cursor-test.txt 37B）✅。
   - 系统选择器：程序化 JS `.click()` 不弹选择器；CDP `Input.dispatchMouseEvent` 可信点击 `#composerPlus` 打开附件面板，再点「照片」成功拉起系统照片选择器 `com.android.photopicker/.hyper.HyperMainActivity` ✅（截图 63）；关闭选择器后 App 进程存活并回到页面。选择器回调由 Mygo Android `WebWindow.onShowFileChooser`/`onActivityResult` 实现；真实手选图片返回后的上传路径待用户最终确认。
   - 清理：通过页面移除按钮删除两个临时附件，`data/execution-uploads` 清空，composer 文本清空。
5. **Release 构建与真机安装**：
   - `go tool mygo build -platform android/arm64` → `build/android/cursor-bridge-0.1.0.apk`（15.2 MB）/ `.aab`（8.5 MB）；`aapt2 dump permissions` 确认含 `MODIFY_AUDIO_SETTINGS`、`RECORD_AUDIO`、`CAMERA`、`POST_NOTIFICATIONS`。
   - `adb install -r` 覆盖 debug 构建安装成功且数据保留；`am force-stop` 后冷启动直接进入默认设备页、Cookie 免登录、全屏、底部操作条透明 ✅。Release 构建不启用自动化插件与 WebView 调试端口（debug-only），符合预期。
   - 备注：覆盖安装后首次由系统恢复任务启动曾停在设备列表且一次刷新显示 5xx（隧道瞬时 5xx），冷启动与后续刷新正常。

### 15.8 第四轮真机反馈：输入区块卡片与屏幕圆角适配（2026-12-31 晚）

用户反馈：底部输入区两行需要独立背景色区块区分（全透明时不好看）；随后补充：底部圆角弧度要与手机屏幕圆角一致、左右边距收窄、底部外边距与顶部外边距一致。最终 `safeAreaOverrideScript` 的 `extra`：

```css
.cx-composer{background:var(--bg)!important;border-top-color:transparent!important;border-radius:0!important;padding-left:14px!important;padding-right:14px!important;padding-bottom:8px!important}
.cx-composer-box{border-bottom-left-radius:36px!important;border-bottom-right-radius:36px!important}
```

- 外层 `.cx-composer` 仍用页面背景（`#F5F5F5` / `#101217`），不产生色带；内边距上下各 8px、左右 14px（页面 `--cx-zoom=0.9` 时实际渲染约 12.6px）。
- 不再覆盖 `.cx-composer-box` 的背景/边框/阴影：恢复页面原生「白色浮卡」样式（`--cx-card` + `--line` 边框 + `--sh-dock` 阴影，暗色自动 `#191C24`），把「模式/模型工具栏」与「输入行」两行包成一个独立背景色区块；`focus-within` 原生高亮保留；折叠态 `.cx-composer-unfold` 也恢复为原生白色胶囊。
- 底部两角半径 36px：本机 `dumpsys window displays` 报告物理屏幕圆角半径 174px（密度 3 → 58 CSS px）、圆角圆心 `(174,2434)`；卡片左右 12.6 / 底部约 27 CSS px 处，圆角弧线与屏幕圆角近似同心嵌套（最近间隙约 12 CSS px），不再顶到/被屏幕圆角裁切；页面缩放 0.9 时实际渲染 32.4px。
- 底部外边距与顶部外边距一致：`.cx-composer` 的 padding-top 与 padding-bottom 均为 8px（此前为 2px，过小）。
- 真机验证（debug + CDP 计算样式）：`composer {padding: 8px 14px 8px, bg rgb(245,245,245)}`、`box {left 12.6, right 387.4, bottom 794.1, bg rgb(255,255,255), borderBottomLeftRadius 36px}`；折叠/展开正常；截图确认。Release 构建安装后冷启动截图复核最终效果 ✅。

---

## 16. 完成情况对照（2026-12-31，v0.1.0 发布前）

图例：✅ 已完成并验证（真机/自动化/单测）；🟡 已实现但仅部分验证或存在缺口；⬜ 未做（后续阶段）。

### 16.1 目标与范围（§1.2 / §1.3 / §4）

| 设计项 | 状态 | 说明 |
|---|---|---|
| 保留网页端与服务端协议，App 以 WebView 复用网页全部会话能力 | ✅ | 方案 A 落地；会话页加载 `base_url/?shell=1` |
| 一个 App 管理多台电脑（独立 profile：地址/认证方式/凭据/Cookie/token/状态） | ✅ | `internal/profiles` 持久化 + 每设备独立 `bridgeclient`；单测 + 隔离服务第二台验证 |
| 每机三种登录方式（key / totp / key+totp） | 🟡 | key 真机通过；totp / key+totp / 恢复码仅单测与假服务端；真实 TOTP 真机登录未做 |
| 凭据安全（Android Keystore，不落明文/不进日志） | ✅ | `mygo.Secrets`；错误脱敏；界面不显示明文 |
| 离线/重启恢复（profile + 凭据 + 默认设备） | ✅ | 强杀/重装（保留数据）后设备列表与凭据仍在；默认设备冷启动直进 |
| Release HTTPS-only | ✅ | Android 构建（含 Debug）统一仅接受 `https://`；`http://` 直接拒绝并提示 |
| 兼顾 iOS / 桌面端分层 | 🟡 | `bridgeclient` / `profiles` 纯 Go 无 Mygo 依赖；`app` 层及 WebView 仅 Android 验证，iOS/桌面未适配 |

### 16.2 原生壳（§5）

| 设计项 | 状态 | 说明 |
|---|---|---|
| 页面与导航（设备/设置、列表、添加/编辑、设备页、设置） | ✅ | 实施偏差：按真机反馈移除顶部原生标题栏与 Material 底栏，改为自定义标题 + 紧凑标签栏 + 圆形 FAB；设备页根窗口全屏嵌入 WebView |
| 添加设备：手填 URL、规范化、`/healthz`、`Auth`、`Overview` 验证、错误分类 | ✅ | 真机真实桥接（key 模式）通过；错误码单测覆盖 |
| 添加设备：扫码（camera 插件） | 🟡 | 代码已接入（`plugins/camera` + `ParsePairingText` 纯地址/旧 `#k=` 解析单测）；真机相机扫码未验证 |
| `totp_required` 自动切换认证模式表单 | ✅ | 401 `totp_required`（带服务端 mode）时自动切到对应模式并保留已填凭据 + 提示；`totp_not_configured` 从「仅动态密码」切到「连接密钥 + 动态密码」；单测 + 模拟器实测（§18） |
| 设备列表：名称/主机/地址、状态（在线/离线/需验证/限流）、运行中/等待输入、默认标记、下拉刷新、左滑编辑/删除、空态、摘要卡片 | ✅ | 真机验证（含隔离服务离线 502、在线、删除） |
| 刷新策略：前台 15s、并发 4、ETag、429 退避、401/403 分类 | ✅ | `internal/app/status.go` 实现；单测 + 真机状态刷新 |
| 设置页：刷新全部状态 / 清除全部凭据 / 关于 / 使用边界说明 | ✅ | 已实现并验证；2026-12-31 重设计（Hero 卡 + 分组卡片 + SVG 图标）并新增「更新」区块：检查更新 / 下载安装（GitHub Releases，§19）；通知类型开关与后台保活见 §20.1 / §22.1；无日志查看/导出 |
| 前台提醒（§5.6 MVP 范围） | ✅ | 列表卡片显示运行中/等待输入数量 + 轻提示；**等待输入时系统通知**（每设备一条，同 ID 更新；点击通知进入对应设备 / 冷启动待办）；设置页「发送测试通知」；Android 13+ 权限请求流程实测（§18）。后台保活见 §22.1（0.2.3） |
| 默认设备（用户追加需求） | ✅ | 编辑页开关、列表「默认」标记、冷启动直进 |

### 16.3 `bridgeclient`（§6）

| 设计项 | 状态 | 说明 |
|---|---|---|
| Auth 状态机、token、Cookie jar + 过期记录、自动重登、401/403/421/429/503/网络错误映射 | ✅ | 单测 + 真实桥接 key 模式验证；模拟器实测仅动态密码 / key+totp / 恢复码（隔离服务）、真实桥接 key+totp 登录、服务重启自动换 token（§17） |
| Overview / Live / ETag / Healthz | ✅ | 单测 + 真机状态轮询 |
| SSE 客户端（§6.3，可选） | ⬜ | 未实现；当前 Overview + Live 轮询 |
| 假服务端测试（§6.5） | ✅ | `client_test.go` 覆盖三模式、Cookie、错误码、ETag、重登等 |

### 16.4 WebView 宿主（§7）

| 设计项 | 状态 | 说明 |
|---|---|---|
| 根窗口全屏嵌入式 WebView + `?shell=1` | ✅ | 真机验证；无原生标题栏，状态栏/背景同色沉浸 |
| 预置 Cookie 免登录（PreloadScript `document.cookie`） | ✅ | 全新安装（uninstall + 重装）+ 添加设备后直接进入页面、无登录遮罩 |
| 回读/清除 WebView Cookie | 🟡 | Mygo Android 不支持 `mygo.Cookies.*` 且 Cookie 为 HttpOnly，Android 无法回读/删除；页面自登录的会话不落 Secret（设计已记录遗留），删除设备/清凭据无法清 WebView 内已有 Cookie |
| `SetPermissionHandler`（仅本机 origin 麦克风/相机） | ✅ | 仅本机 origin 放行；语音麦克风真机验证（需 `RECORD_AUDIO` + `MODIFY_AUDIO_SETTINGS`）；页面内摄像头未单独验证 |
| `OnWillNavigate` 限制 origin、`SetWindowOpenHandler` 拒绝 | ✅ | 防御性配置 |
| `OnWillDownload` | ⬜ | **Android 平台 Mygo 未实现下载**：WebView 无 `DownloadListener`，`DownloadStarted` 只有 darwin/linux 后端；`OnWillDownload` 空回调不会被调用（blob/data/https 下载均不落盘，实测 §18）。需给 Mygo 增加 Android 下载支持或 App 侧另建通道 |
| 返回键/全面屏手势（`__bridgeShellBack` → 旧页 `history.state` 降级） | ✅ | 自动化走同一 `HostImpl.back` 路径验证弹窗→详情→首页→列表；模拟器手势导航（边缘滑动）实测弹窗→会话→首页→设备列表通过（§17） |
| 键盘与安全区（中和 `env(safe-area-inset-*)`、底部输入卡片、编辑页滚动） | ✅ | 去双重留白、输入卡片与屏幕圆角贴合、编辑页可滚动；键盘弹起在 WebView 内的细节未专项复测 |
| 页面弹窗/附件面板/语音/上传 | ✅ | 自绘覆盖层正常；语音录音→停止→转写填入输入框通过；图片/文件上传链路、系统照片选择器拉起通过；模拟器实测系统照片选择器 / 文件选择器真实手选返回 → 压缩上传 → 附件 ready（需 Mygo #4670 本地补丁，§17） |
| 明文 HTTP（§7.6） | ✅ | 结论：Android 构建统一仅 HTTPS（未做局域网 http 调试支持） |

### 16.5 服务端小改（§12）

| 设计项 | 状态 | 说明 |
|---|---|---|
| §12.2 `?shell=1` 壳模式 | ✅ | 桥接仓库已提交 `daf1a9c`（含测试）；默认行为不变；旧版服务端自动降级 |
| §12.2 `window.__bridgeShellBack` | ✅ | 已随桥接层 **v0.3.80** 发布（`0301b97`，tag `v0.3.80`）；本机桥接已更新为 `0.3.80-hrc3pO` |
| §12.1 `host.instanceId` | ⬜ | 未做 |
| §12.3 FCM 推送 | ⬜ | 未做 |

### 16.6 阶段计划（§9）

**Phase 0 Spike（§9.1）**

| # | 验证项 | 状态 | 结论 |
|---|---|---|---|
| S1 | Mygo 工程跑通 | ✅ | 构建 debug/release APK；真机安装启动 |
| S2 | WebView 加载远程执行页（HTTPS） | ✅ | 真实桥接固定域名；登录（预置 Cookie）/页面/轮询正常 |
| S3 | 局域网 http | ✅ | 结论：Android 构建统一仅 HTTPS（比设计更严格，不做 Debug http） |
| S4 | 弹窗、返回与键盘 | ✅ | 覆盖层/返回链路真机验证；编辑页键盘可滚动；WebView 内键盘细节待复测 |
| S5 | 文件选择与上传 | ✅ | 模拟器真实手选返回已验证（§17，需 Mygo #4670 本地补丁：读 clipData）；系统照片选择器拉起、上传与附件渲染此前已验证 |
| S6 | 麦克风与语音 | ✅ | 增加 `MODIFY_AUDIO_SETTINGS` 后录音→转写→填入输入框通过 |
| S7 | 下载 | 🟡 | `OnWillDownload` 空回调；未实现保存到下载目录 |
| S8 | Cookie 预置 | ✅ | 全新安装 + 清 WebView Cookie 后仍免登录 |
| S9 | Go 客户端链路 | 🟡 | key 模式真机通过；totp/key+totp/错误码单测通过；真机服务重启自动换 token / 密钥轮换未实测 |
| S10 | 扫码与 Secrets | 🟡 | Secrets（Keystore）真机通过；camera 扫码未真机验证 |

**Phase 1 MVP 验收（§9.2）**

| # | 验收项 | 状态 | 说明 |
|---|---|---|---|
| 1 | 添加 ≥2 台机器、三种认证方式 | ✅ | 真机：真实桥接（key）；模拟器（§17）：隔离服务 key / 仅动态密码 / key+totp + 恢复码 + 错误动态码提示，真实桥接 key+totp 登录 |
| 2 | 进入每台机器完成网页端全套核心操作；返回逐层处理 | 🟡 | 页面复用完整功能；返回/弹窗/上传/语音已验证；发消息/停止/回答等写操作未在真实桥接执行（避免影响真实会话） |
| 3 | 服务重启自动换 token、密钥轮换/禁用后提示重登 | ✅ | 单测覆盖；模拟器实测：重启隔离执行服务后 4 台自动恢复在线（无需重登），禁用密钥 →「登录已失效，请重新验证」→ 重新启用自动回在线（§17） |
| 4 | 隧道换址后离线提示、编辑地址重新登录 | ✅ | 隔离服务离线（502）展示与编辑流程验证；模拟器实测：隧道失效（502 文案）→ 编辑设备地址 → 重新验证保存 → 在线（§17） |
| 5 | 杀进程重开凭据仍在、进入页面免登录 | ✅ | 强杀/重装保留数据验证 |
| 6 | 无密钥/Cookie 出现在日志/崩溃/导出 | ✅ | 代码不打印；界面/错误脱敏；未发现日志泄漏 |

**Phase 2（§9.3）**

| 子项 | 状态 | 说明 |
|---|---|---|
| 多机错峰轮询 + waiting 检测 + 卡片运行中/等待数 | ✅ | `internal/app/status.go`，15s、并发 4、ETag；**等待数自 0.2.2 起改由通知 feed 的 pending 不同会话数统计**（全量活跃会话，不再只查前 2 个 `/live`） |
| 前台通知 + 应用内提示、去重、点击打开对应机器/会话 | ✅ | 0.2.2：任务完成 / 任务失败 / 工具授权 / 等待回答四类系统通知、设置页类型开关、点击直达对应会话（含冷启动）、回前台补发（见 §20.1） |
| 后台通知（前台服务或 FCM） | ✅ | 0.2.3：应用内前台服务（`specialUse`）+ 设置页「后台保活」开关 + 常驻通知 + 电池优化引导（§22.1）；FCM 未做 |
| 多机地址漂移处理 | 🟡 | 离线状态与错误文案已有；重新扫码/编辑地址流程可用（扫码未真机验证） |
| 认证续期体验（TOTP 重输、恢复码入口、429 冷却提示） | 🟡 | `needs_auth` 状态 + 编辑页重新验证 + 429 退避/提示；无专门恢复码引导与冷却倒计时 |

**Phase 3（§9.4）**

| 子项 | 状态 | 说明 |
|---|---|---|
| Deep link / appLinks、系统分享、剪贴板粘贴、导入导出 | ⬜ | 未做 |
| `host.instanceId` / FCM 等服务端改动 | ⬜ | 未做 |
| 原生会话核心页降级 | ⬜ | 未做 |
| iOS / 桌面端适配 | ⬜ | 未做（仅保持纯 Go 分层） |
| 图标 / 主题 / 空态 / 沉浸式界面 | ✅ | Cursor 图标、主题背景与状态栏同色、空态、圆形 FAB、输入卡片圆角等已做；启动屏未定制 |
| 性能（启动/WebView 内存） | ⬜ | 未测量 |
| 隐私说明 | ✅ | 设置页「关于」含使用边界与凭据存储说明；无独立隐私政策文档 |
| 发布签名 / 商店上架 | 🟡 | GitHub Release v0.1.0 已发布 APK/AAB，但使用 **debug key 签名**；`android.keystore` 与 `mygo publish` 未配置 |

### 16.7 结论

- **Phase 1 MVP 范围内、方案 A 设计的核心功能均已完成并可在真机使用**：设备管理（增删改/默认/图标/沉浸式 UI）、多形态添加与验证、状态监控（在线/离线/需验证/限流/运行中/等待输入）、全屏 WebView 复用网页（免登录、语音、图片/文件上传、返回逐层处理）、凭据安全与重启恢复。
- **已发布 v0.1.0**（GitHub Release，附 `cursor-bridge-app-0.1.0.apk` / `.aab`）。
- **未完成 / 缺口**按优先级：
  1. ~~服务端 `__bridgeShellBack` 尚未提交/发版~~ → 已随桥接层 **v0.3.80** 发布（`0301b97` / tag `v0.3.80`），本机桥接已更新为 `0.3.80-hrc3pO`；旧版（<0.3.80）执行服务自动降级。
  2. 发布签名使用 debug key；上架/长期分发前需配置 `android.keystore` 并重新构建。
  3. 尚未实测项：相机扫码、写操作（发消息/停止/回答，避免影响真实会话）、WebView 内键盘弹起的极端场景。真实 TOTP/key+totp/恢复码登录、真实手选附件返回、全面屏手势返回、服务重启自动换 token、密钥禁用提示已由模拟器验收覆盖（§17）。
  4. 下载保存：Android 平台 Mygo 未实现下载（无 `DownloadListener`）；`totp_required` 自动切换与**前台等待输入系统通知**已在 §18 完成；后台保活通知仍为后续增强。
  5. Phase 2 后台通知 / Phase 3 打磨项（Deep link、instanceId、原生降级、iOS/桌面）未开始。

---

## 17. 模拟器验收记录（2026-12-31，macOS 本机）

环境与链路：

- AVD `cursor-bridge-api36`（Pixel 7，Android 16 / API 36，arm64-v8a，手势导航 `navigation_mode=2`），headless 运行；debug 构建（`mygo build -debug`，含 Mygo automation 与 WebView 调试端口）。
- 驱动：`adb input` / `uiautomator dump` + Mygo automation（`am start ... --es mygo.env 'MYGO_AUTOMATION=@app'` + `adb forward tcp:9000 localabstract:app`）+ WebView CDP（`webview_devtools_remote_<pid>` → `tcp:9333`；页面内拉起文件选择器须用 `Input.dispatchTouchEvent` 真实触摸，`Runtime.evaluate` 的 JS click 无 user activation 会被拒绝）。
- 测试后端：
  - 隔离执行服务：`CURSOR_BRIDGE_HOME=<cursor-bridge-app>/test/tmp/home`（真实 `bridge.db` `.backup` 副本 + 测试密钥 `ek_testkey01` key / `ek_testtotp1` totp / `ek_testboth1` key+totp + 恢复码；密钥与 fixtures 在 `test/tmp/home/test-fixtures.json`，不入库），`node control/execution-server.js --port 13591 --host 127.0.0.1`。
  - 固定测试隧道：Cloudflare 命名隧道 **`tunnel-test`**（ID `6b43b10b-b1e1-4a62-afc5-c0ff81ad129a`）→ 已发布应用程序 `tunnel-test.example.com` → `http://127.0.0.1:13591`；令牌 `~/.cloudflared/tunnel-test.token`；运行 `cloudflared tunnel --no-autoupdate run --token "$(cat ~/.cloudflared/tunnel-test.token)"`。比 localhost.run 快且域名固定（隔离 `bridge-settings.json` 的 `executionRemoteUrl` 需设为该域名）。Cloudflare Zero Trust → Tunnels 后台操作用 ego 浏览器走通。
  - 真实桥接：`https://tunnel-1.example.com`（本机 0.3.81，key+totp），只读登录、未触碰会话。

通过项：

- 添加设备（key 模式）与状态展示：卡片主机名/地址/「默认」/「在线」、摘要卡片「共 N 台设备 / N 在线」、左滑编辑/删除、删除确认弹窗与「已删除「…」」提示。
- 三认证 + 恢复码：仅动态密码（真实 TOTP 码）、连接密钥+动态密码、恢复码（`XXXX-XXXX`）登录全部通过；错误动态码提示「动态码不正确或已过期」。
- 真实桥接 key+totp 登录成功（真实执行服务 0.3.81，只读）。
- 服务重启换 token：重启隔离执行服务后 15s 内列表自动回到「4 在线」（无需重登）。
- 密钥禁用：卡片变「测试机TOTP, 登录已失效，请重新验证（输入连接密钥或动态密码）」、摘要「3 在线」；重新启用后自动回在线。
- 隧道换址：旧隧道失效时卡片显示「无法连接：服务端返回 502 Bad Gateway」/「全部离线」→ 编辑地址 → 重新验证保存 → 在线。
- 设备页：`?shell=1` 加载、Cookie 预置免登录、页面标题带设备名（测试机）、会话列表/详情（真实 db 副本）正常渲染。
- 返回：系统 BACK 与全面屏手势（左边缘滑入）逐层「弹窗 → 会话详情 → 首页 → 设备列表」；列表页返回退到桌面不闪退、重进状态保留；BACK 在键盘显示时先收键盘、不触发页面返回。
- 键盘：弹起时输入卡片未被遮挡（截图确认）。观察项：模拟器上软键盘在跨页面（表单→列表→设备页）切换后可能残留，不自动收起。
- 附件（修复后）：系统照片选择器 → 选图 → Done → 返回后页面压缩上传，附件区显示缩略图「压缩 36KB」（`.cx-attachment[data-state=ready][data-kind=image]`）；DocumentsUI 选文件同样成功。
- 设置页：刷新全部状态、关于（使用边界 5 条）；删除设备后「共 4 台设备 / 4 在线」。
- 多机：隔离 4 台 + 真实桥接 1 台共 5 台同时在线、各自独立凭据（key / totp / key+totp / 恢复码 / 真实 key+totp）。

发现与修复：

- **Mygo v0.11.1 文件选择回传丢 clipData**：`WebWindow.activityResult` 用 `WebChromeClient.FileChooserParams.parseResult(resultCode, data)`，只读 `Intent.data`；`MODE_OPEN_MULTIPLE` 下 Photo Picker / DocumentsUI 把结果放在 `clipData` 时被丢弃 → 页面 `input.files` 为空、附件不上传（上游 #4670，commit `a434f550`，2026-12-26 修复，v1.0.0-beta.16 起包含）。v1.0.0-beta 线 UI API 已重构（`mygo migrate-ui` 后仍需手改 35 处 TODO），不能直接升级。
  处理：项目内 `third_party/mygo`（v0.11.1 副本，仅移植 #4670 的 `fileChooserResult`：优先读 `clipData`，回退 `parseResult`）+ `go.mod replace github.com/egoist/mygo => ./third_party/mygo`；升级到含该修复的 Mygo 版本后移除。验证：干净补丁版（无其它实验改动）照片/文件两路手选上传均成功。
- 调试注记：页面 `change` 处理会立即 `input.value = ''` 清空（正常行为），因此「返回后读 `input.files`」恒为 0 不能作为失败判据，应以附件 DOM/上传结果为准。
- 模拟器操作注记：Photo Picker 首次渲染约需 2–4 秒，过早点击会落空（用 `uiautomator dump` 等到节点出现再点，或按 bounds 动态取坐标）。

未验证/遗留：

- 相机扫码（模拟器无真实摄像头画面）；写操作（发消息/停止/回答，避免触碰真实 Agent Host）；下载保存（`OnWillDownload` 空回调，属实现缺口）；WebView 内键盘弹起的极端场景。

---

## 18. 第二批增强与性能实测（2026-12-31 晚）

### 18.1 totp_required 自动切换

- 行为：添加/编辑设备选择「连接密钥」提交时，若该密钥是 totp / key+totp（服务端 401 `totp_required` + `mode`），表单自动切到该模式（「仅动态密码」或「连接密钥 + 动态密码」），保留已填的连接密钥，并提示「该连接密钥需要动态密码：请输入 6 位动态码（或一次性恢复码）后再次验证」。
- 另一方向：选择「仅动态密码」且服务端没有启用的仅动态密码密钥（401 `totp_not_configured`）时，自动切到「连接密钥 + 动态密码」并提示。
- 实现：`internal/app/editor.go` 纯函数 `autoSwitchAuthMode(mode, err)` + `doSubmit` 接线；`helpers_test.go` 单测。
- 模拟器实测：隔离服务 `ek_testboth1` 的 key 用「连接密钥」提交 → 自动切「连接密钥 + 动态密码」、key 保留、提示出现 → 填正确动态码保存成功（新增「自动切换测试」设备）。

### 18.2 等待输入系统通知（前台提醒）

- 触发：状态刷新发现设备「等待输入」数量变化（`finishRefresh` 返回 waiting 变化）→ `notifyWaiting`：waiting>0 发/更新通知（ID `waiting-<设备ID>`，同 ID 替换，正文带数量），waiting==0 关闭通知；15s 轮询下仅变化时触发。
- 点击：`mygo.App.OnNotificationClick` 在 `main.go` 的 `Run` 前注册 → `waiting-<id>` 进入该设备页（`openMachine`）；冷启动点击（Start 未完成）先记待办，Start 完成后打开（`pendingNotifyOpen`）。
- 设置页新增「通知」区块 →「发送测试通知」按钮（首次触发 Android 13+ 通知权限请求）。
- 验证（模拟器）：设置页点「发送测试通知」→ 系统权限弹窗（Allow / Don't allow）→ Allow → 通知栏出现「Cursor Bridge 通知测试」+ 正文（截图确认）；`dumpsys notification` 记录 `tag=test-notification channel=mygo`。单测覆盖通知文案、`finishRefresh` 的 waiting 变化判定（0→1 / 1→1 / 1→2 / 2→0 / -1）与点击待办。
- 未验证：真实「等待输入」→ 通知 的端到端（需要本机 Agent Host 有挂起的 AskQuestion，避免扰动真实会话）；App 退到后台不刷新状态、不产生通知（Phase 2）。

### 18.3 性能实测（模拟器，Android 16，debug 构建）

- 冷启动：`am start -W`（force-stop 后，默认设备直进）TotalTime 1792 ms / WaitTime 1795 ms。
- 内存（设备页 WebView 加载后）：TOTAL PSS 130,872 KB（≈128 MB）/ TOTAL RSS 268,752 KB；Java Heap 15 MB、Native Heap 23 MB；WebViews 1。
- 备注：debug 构建带 automation / WebView 调试，Release 通常更小；未测 Release 与多页切换内存。

### 18.4 下载能力结论（Android 平台缺口）

- 实测：页面内 blob（`URL.createObjectURL` + `a.download`）、`data:`、同源 https 三种下载均不触发 `OnWillDownload`、不落盘（`files/Downloads` 目录都未创建）。
- 根因：Mygo 的 Android 宿主 `WebWindow` 未调用 `WebView.setDownloadListener`；Go 侧 `DownloadStarted` 只有 darwin / linux 实现；`internal/mobile` 无下载 wire 消息。`OnWillDownload` 空回调在 Android 不会被调用。
- 建议：给 Mygo 增加 Android 下载链路（`setDownloadListener` → wire 事件 → Go `DownloadStarted` + HTTP 下载落 `App.Path(PathDownloads)`；blob / data 需 JS 侧补齐）；或 App 侧经 PreloadScript 自建下载通道。期间在页面/文档说明「Android 下载暂不可用」。
- **后续（0.2.7 已实现）**：采用「Kotlin 侧 `setDownloadListener` 本地补丁（不经 Go wire）+ 页面 `window.__bridgeDownloadName` 传名 + 桥接 CSP `connect-src blob:`」方案，blob / data / http(s) 下载均可落盘公共 Downloads；详见 §26。

### 18.5 清除凭据与重新验证（续验收）

- 设置页 →「清除全部已保存凭据」→ 确认弹窗「清除」→ 提示「已清除全部保存的凭据」；刷新后各设备变「登录已失效，请重新验证（输入连接密钥或动态密码）」/「连接密钥无效或已失效…」/「尝试过于频繁，请 N 秒后再试」（清凭据后每 15s 轮询连续 401 触发防爆破限流，属正常保护；正确 key 不受限），摘要「全部离线」。
- 编辑「测试机」→ 填回连接密钥 → 保存修改 → 恢复在线（摘要「1 在线」）。
- 观察：清除后 <15s 列表可能短暂显示旧「在线」摘要，下一轮刷新纠正。

### 18.6 其他

- 键盘残留观察项（§17）未改：Mygo Go API 无收起软键盘入口，`SurfaceWindow` 的 IME 控制不覆盖嵌入式 WebView。列为待办（可在 Mygo `WebWindow` 隐藏/销毁时 `hideSoftInputFromWindow`）。
- 遗留/未做：下载（18.4）、后台通知 / 前台服务保活、SSE 客户端、`host.instanceId`、相机扫码（模拟器无摄像头）、写操作、release keystore、Deep link 等 Phase 3 项。

---

## 19. 设置页重设计与应用内更新（2026-12-31 晚）

### 19.1 设置页重设计

- 顶部 Hero 卡：应用图标（`internal/app/assets/icon.png`，go:embed + `ui.DecodeImage`，与 `resources/icon.png` 同一张图）+ 「Cursor Bridge」+ 版本 pill（`v0.1.0`）+ 副标题「多机远程控制客户端」；图标解码失败退回「CB」字母徽标。
- 分组圆角卡片（`t.Surface` + 1px `t.Border` + 16 圆角），小号分组标题：设备 / 通知 / 更新 / 关于。
- 行（`settingsRow`）：彩色圆角图标徽标（`internal/app/icons.go` 4 个 24×24 线性 SVG：refresh / bell / download / trash，`ui.MustParseSVG` + `ui.Icon`）+ 标题 + 副标题 + 可选右侧状态 pill + chevron「›」，`mobile.Ink` 波纹；「清除全部已保存凭据」为危险色（红字 + 红图标）。
- 「关于」改为卡片内 5 条小字边界说明。

### 19.2 应用内检查更新与安装

- 数据源：GitHub Releases（`kingchen95272025/cursor-bridge-app` 的 `releases/latest`；`Accept: application/vnd.github+json`、`User-Agent: cursor-bridge-app`）。`CURSOR_BRIDGE_UPDATE_API` 环境变量可覆盖 API 根（测试用；Android 上经 debug 版 `mygo.env` 传入）。
- 检查更新：点击「检查更新」→ 拉 latest → `tag_name` 与 `mygo.App.Version()` 比较（去 `v`、忽略 `-`/`+` 后缀，数字逐段比较）→ 行尾 pill「已是最新 / 有新版本」；失败显示中文错误。
- 有新版本时卡片展开：版本名、Release 说明摘要（前 4 行、≤220 字）、「下载并安装 vX.Y.Z」按钮 → 下载到 `App.Path(PathCache)/updates/<asset>.apk`（先 `.part` 后改名；进度百分比实时更新按钮文字）。
- 安装：下载完调 `mygo.Shell.OpenExternal("file://<apk>")` → Android 宿主本地补丁（`third_party/mygo` `HostImpl.openURL`）：`file://*.apk` 走 FileProvider（`<pkg>.mygo.files`，`cache-path` 已允许）+ `ACTION_VIEW`（`application/vnd.android.package-archive`）；未授予「安装未知应用」（`canRequestPackageInstalls()` false）时跳 `ACTION_MANAGE_UNKNOWN_APP_SOURCES` 并返回失败 → 页面提示「已打开系统设置：请允许本应用「安装未知应用」，返回后再点一次安装」，按钮变「安装已下载的安装包」。
- `mygo.json` 增加 `REQUEST_INSTALL_PACKAGES` 权限。
- 模拟器端到端验证（本地 mock 更新服务 `http://10.0.2.2:18080`，`CURSOR_BRIDGE_UPDATE_API` 经 `mygo.env` 传入）：
  1. 检查更新 →「发现新版本 v0.2.0」+ 更新说明 + 按钮；
  2. 点下载 →「正在下载… 64%」→ 完成 → 无授权 → 自动跳系统「安装未知应用」页 + App 提示；
  3. 打开「Allow from this source」→ 返回 →「安装已下载的安装包」→ 系统安装器「Do you want to update this app?」→ Update → `InstallSuccess`，`lastUpdateTime` 更新；
  4. 真实 GitHub（api.github.com）在模拟器直连被 RST → 界面正确显示「检查更新失败：… connection reset by peer」（宿主机走代理可访问；真机有可用网络/代理时正常工作）。
- 单测 `update_test.go`：版本比较、apk 资产选择（arm64 优先）、Release 解析与请求头、404/403 错误、下载进度与 `.part` 清理、说明截断。

### 19.3 其他

- 设置页操作反馈：`a.flash` 文案只在设备列表视图渲染（`machinesView`），设置页内的即时反馈目前靠行内状态（更新卡片）；「已清除全部保存的凭据」等 flash 需切回设备页可见。可后续统一在根视图显示。
- 观察：mygo-automation 的无障碍 press 对「检查更新」行未生效（同结构的其他行正常）；真实触摸（坐标 tap）正常，不影响用户。

### 19.4 历史更新记录与更新说明阅读（2027-01-02）

- **数据层（`internal/app/update.go`）**：
  - `updateRelease` 增加 `id` / `draft` / `prerelease`；抽出 `updateRequest`（Accept `application/vnd.github+json` + UA `cursor-bridge-app`）与 `updateAPIError`（404「仓库还没有发布版本」/ 403、429 限流 / 其他状态带 API message），`fetchLatestRelease` 复用。
  - `fetchReleasesPage(ctx, client, page, perPage)`：`GET {API}/repos/kingchen95272025/cursor-bridge-app/releases?per_page=<perPage>&page=<page>`；`hasMore` 优先取响应头 `Link` 的 `rel="next"`（`linkHasNext` 正则；头存在但无 next 即 false），无 `Link` 时按**过滤前**原始条数 `== perPage` 回退；过滤 `draft` 与 `prerelease`；错误映射与 latest 一致；`releaseHistoryPerPage = 10`。
  - 纯函数：`mergeReleases(old, batch)` 按 id（无 id 按 tag_name）去重后按 `parseVersion` 降序（无法解析排后并按 `PublishedAt` 降序兜底），不修改入参切片；`releaseSummary(body, maxLines, maxRunes)` 参数化（`releaseNotes` 保留为 `releaseSummary(body, 4, 220)`）；`formatReleaseDate` 把 RFC3339 转 `YYYY-MM-DD`，解析失败原样返回。
- **状态与逻辑**：`releaseHistoryState{items, nextPage, loading, loaded, hasMore, err}`（`App.releaseHistory`，`a.mu` 保护；滚动状态 `App.releaseHistoryScroll` 主线程持有）内存缓存；`loadReleaseHistoryPage` 后台拉取并在发起前同步置 `loading` 防并发重复，失败保留页码、重试同页，成功后合并、`nextPage` 递增、按响应更新 `hasMore`；`setReleaseHistory` 同时重绘根窗口与已打开的 `releaseHistoryWin`（关闭时由 `OnClose/OnClosed` 清空引用）。
- **UI（`internal/app/release_view.go`、`list.go`、`icons.go`）**：
  - 设置页「更新」组新增行「查看历史更新记录」（`iconHistory` 时钟回退图标，副标题「按版本查看历次发布说明，支持全屏阅读」），点击 `openReleaseHistory` 推原生窗口（标题「历史更新记录」）。
  - 历史页：`ui.Scroll().Fill().TrackScroll` + 卡片列表（每项：`tag_name` + `formatReleaseDate` + `name` + `releaseSummary(body, 2, 80)` 两行摘要 + chevron，`mobile.Ink`）；页脚状态：加载中「正在加载…」、失败「加载失败：…（点击重试）」（重试同页）、「加载更多」按钮、到底「已显示全部 N 个版本」；空态「暂无更新记录」；滚动到 `MaxY-120` 内且 `hasMore && !loading && err==""` 时自动加载下一页（离屏回调）；首次打开无缓存才拉 page=1，重开用缓存并回到顶部；点条目 `openReleaseReader(rel, p.win)` 压入历史页窗口。
  - 阅读页 `releaseReader`：推原生窗口（标题 = tag_name），顶部固定版本号 + 日期 + 名称 + 「全屏 / 退出全屏」文本按钮（`mygo.SystemBars.SetHidden(true/false)`；`OnClose` / `OnClosed` 一律恢复 `SetHidden(false)` 并清全屏状态），`ui.Scroll().Fill()` 内 `markdown.View(c, body, nil)` 完整正文（无正文显示「该版本没有更新说明」），正文末尾「在 GitHub 查看」（`html_url` 为空不显示，`openExternal`）。
  - 检查更新新版本卡片：去掉 `releaseNotes` 截断，改为「更新说明」标题行 + 右侧「全屏」按钮（打开 `openReleaseReader(*st.latest, nil)`），正文用 `ui.Scroll().FillWidth().MaxHeight(200).TrackScroll(&a.updateNotesScroll)` 内 `markdown.View` 完整渲染（长说明可上下滑动，换新版本时滚动归零）；下载 / 安装按钮与「已是最新」分支不变。
- **测试**：`update_test.go` 新增 `fetchReleasesPage`（路径/查询/头、过滤、Link next 与回退、403/429/500/坏 JSON/404）、`linkHasNext`、`mergeReleases`、`releaseSummary`/`formatReleaseDate`、`checkUpdate` 端到端（`CURSOR_BRIDGE_UPDATE_API` + `SetVersion`）、分页加载与失败重试（httptest）；`ui_test.go` 新增设置页入口、历史页加载/空态/列表/加载更多/失败重试/到底、更新说明完整性与可滚动、「全屏」进入读者、读者全屏切换与关闭恢复系统栏、无正文/无链接状态。全量 `go test -count=1 ./...` **115 PASS**（基线 101，新增 14 项），`go vet ./...` 通过，`go test -race` 并发加载用例通过。
- **模拟器真机验收（2027-01-02，`cursor-bridge-api36`，debug 构建，方法见 `docs/testing.md` §7）**：
  - 本地 mock `http://10.0.2.2:18080`（`CURSOR_BRIDGE_UPDATE_API`）：设置页「更新」组出现「查看历史更新记录」（截图 `/tmp/app-update-05-settings-bottom.png`）；历史页 page=1 10 条（版本/日期/标题/两行摘要，`/tmp/app-update-17-history-list.png`）→ 触底自动加载 page 2（含重复 v1.2.0 去重后共 19 条，`/tmp/app-update-18-history-page1-bottom.png`）→ page 3 首次 500 显示「加载失败：GitHub API 500… / 点击重试」（`/tmp/app-update-19-history-error-retry.png`）→ 点击重试成功追加 v1.1.0、v1.0.0 → 「已显示全部 21 个版本」（`/tmp/app-update-20-history-end.png`）；返回重开命中内存缓存不再请求（`/tmp/app-update-24-history-reopen-cached.png`）；点条目进入完整阅读页（`/tmp/app-update-21-history-reader.png`）→ 全屏隐藏系统栏 / 退出全屏恢复（`/tmp/app-update-22-history-reader-fullscreen.png`、`/tmp/app-update-14-reader-exit-fullscreen.png`）→ 返回历史页（滚动与列表保留，`/tmp/app-update-23-back-to-history.png`）→ 返回设置页。
  - 检查更新 mock latest v9.9.9 长 Markdown：发现新版本卡片内更新说明完整渲染、限高 200dp 内层滚动可取到尾部 `END-OF-NOTES-999`（`/tmp/app-update-07-history-list.png`、`/tmp/app-update-08-notes-scroll-1.png`、`/tmp/app-update-09-notes-scroll-2.png`），「全屏」进阅读页完整正文 + 「在 GitHub 查看」（`/tmp/app-update-10b-reader-v9999.png`、`/tmp/app-update-13-reader-bottom.png`），全屏切换与返回均正常（`/tmp/app-update-11-reader-fullscreen.png`、`/tmp/app-update-12-reader-fullscreen-clean.png`、`/tmp/app-update-14-reader-exit-fullscreen.png`、`/tmp/app-update-15-back-settings.png`）。
  - 真实 API（不带 `mygo.env` 重启）：模拟器本次可直连 `api.github.com`，检查更新显示「已是最新」（v0.2.7，`/tmp/app-update-30-real-api-result.png`）；真实历史记录列出 8 个版本并显示「已显示全部 8 个版本」（`/tmp/app-update-31-real-history.png`），点 v0.2.7 进入真实完整说明阅读页（`/tmp/app-update-32-real-reader.png`）。
  - 稳定性：logcat 无 FATAL / ANR；App 保留原 2 台设备数据；真实桥接 pid 94364 未重启，`bots.json` 6 个 Bot、`automations.json` 5 条自动化未变。

---

## 20. 消息提醒（系统通知）与设备拖动排序（0.2.2，2026-12-31）

### 20.1 系统通知（四类事件 + 设置页类型管理）

- **完整方案**：桥接仓库 `docs/notifications-design.md`（产品方案、接口契约、实施记录与验收）。服务端依赖 `GET /api/execution/notifications?since=<游标>`（桥接 0.3.83+，旧版 404 时 App 静默降级为无通知）；通知仅由 App 原生 `showNotification` 发出，网页 / 浏览器环境不接入系统通知、不申请权限。
- **通知类型与文案**：任务完成（`设备名 · 任务完成` / `“会话标题”已完成`）、任务失败（`… · 任务失败` / `“…执行失败：原因`）、工具授权（`… · 等待工具授权` / `“…请求执行命令：npm run build`，子代理加「（子代理）」）、等待回答（`… · 等待你的回答` / `“…：问题（等 N 问）”`）。审批 / 问答按「设备 + 类型 + 会话」聚合成一条，处理完自动关闭；任务完成 / 失败一次性并按事件 id 去重。
- **实现**：
  - `internal/bridgeclient`：`NotifyFeed` / `NotifyPending` / `NotifyEvent`、`Client.Notifications(ctx, since)`、`PageURLWithConversation` / `ValidConversationID`（`?shell=1&conversation=<id>`）。
  - `internal/app/notify.go`（取代旧 `notifyWaiting` / `waiting-<设备ID>` 单类通知）：前台 8 秒轮询（`notifyLoop`，`Power.OnResume` 立即补拉、`Power.OnSuspend` 跳过，并发 4，404 标记旧桥接、429 退避）；每设备状态 `cursor / pending（含 clicked 抑制）/ shown / seen（事件 id 上限 200）/ retryAfter / unsupported`；`reconcileMachineNotify` 纯决策；通知 ID `cbn|<machineID>|<kind>|<conversationID>|<key>`；`HandleNotificationClick` 解析后 `openMachineTarget`（同一设备已打开时复用 WebView `LoadURL` 导航；冷启动沿用 `pendingNotifyOpen` 并存会话 ID）；发送失败写入设置页 hint。
  - `internal/app/notify_prefs.go`：四类开关全局一套，`userDataDir/notifications.json`（0600、原子写、缺失/损坏/部分文件回退默认全开）；关闭类型立即关闭已显示通知；全关后重开重置游标避免补发旧事件。
  - `internal/app/status.go`：移除 `/live` 前 2 个活跃会话等待探测；设备行「等待输入」改由 feed `pending` 的不同会话数更新（`setMachineWaiting`）。
  - `internal/app/list.go` + `icons.go`：设置页「通知」分组为四类开关（`settingsToggleRow`，新增完成 / 失败 / 盾牌 / 问答图标）+「发送测试通知」（按已开启类型列出示例文案）+ 权限失败提示；删除设备 / 清凭据时关闭对应通知状态；关于页文案更新。
- **测试**：`notify_test.go`（格式化、ID 往返、pending 生命周期、类型开关、事件去重与禁用不补发、偏好存储、点击 / 冷启动待办、等待计数、关闭类型与重置游标、删除设备清理、测试通知、`finishRefresh`）、`ui_test.go`（设置页开关与提示）、`bridgeclient/client_test.go`（feed 解析与 `since`、会话直达 URL）。
- **模拟器 E2E（API 36 arm64 headless，debug 构建；隔离服务 + 桩 Agent Host + 合成 bridge.db，经 `tunnel-test`）**：
  - 待审批 / 待问答通知出现且文案正确，设备行「2 个等待输入」；`finish` 完成 / 失败后出现对应通知；
  - 清除待审批后审批通知自动消失、等待数变 1；
  - 单条通知真实点击 → 页面 `?shell=1&conversation=conv-q`（CDP 确认加载会话与提问卡片）；审批通知点击后同一 WebView 导航到 `conv-live`；
  - `am kill` 杀进程后展开通知组点击「pc2 · 等待你的回答」→ 冷启动，WebView 地址 `?shell=1&conversation=conv-q`；
  - 退后台期间完成任务无通知；回前台后两台设备各自补发 `done|conv-bg` 通知；
  - 设置页关闭「等待回答」→ `notifications.json` 写 `"question":false`、已显示问答通知立即消失；重开 → 仍待处理的问答通知重新出现；「发送测试通知」弹出「已开启：任务完成、任务失败、工具授权、等待回答。…」；重启 App 偏好保留；
  - 观察：通知组折叠摘要（`Cursor Bridge · now (4 ⌄)`）直接点按走系统启动应用语义（无 `mygo.notification` extra），需展开分组后点击单条通知；App 在前台时 Android 将通知标记为 SILENT（系统行为）。
- **未验证 / 限制**：旧版桥接（404）仅单测覆盖未搭旧服务实测；后台 / 锁屏实时提醒未做（已确认本期不做，仅回前台补发，补发窗口 12 小时 / 每次 50 条）。

### 20.2 设备列表拖动排序

- **交互**：≥2 台设备时标题行右侧出现「排序」；进入排序模式后每张卡片固定 54 DIP（间距 8），整卡为垂直 `ui.Draggable`（触屏按下拖动优先于滚动），被拖卡片抬升（`ZIndex(10)` + 阴影 + 强调边框），目标槽位高亮；松手 `Repo.Move(from, to)` 立即保存；标题行「完成」或切到设置页退出。排序模式按一屏约 12 台设备设计（整卡可拖，不提供滚动——已知限制）。
- **数据**：`internal/profiles/profiles.go` 新增 `Repo.Move(from, to)`（移除并插入到目标槽位、保存失败回滚、越界 / 原地不动忽略；默认设备按 ID 不受顺序影响）。
- **测试**：`TestRepoMoveOrderAndPersist`、`TestSortReorderTarget`、`TestSortModeViewAndMove`；模拟器实测：添加第二台设备后进入排序，拖动第二张卡片到首位 —— 界面顺序与 `machines.json` 一致（`['pc2', 'chenkangxideMacBook-Pro.local']`），强杀重启后顺序与通知偏好均保留。

---

## 21. 设备图标（平台默认徽标 + 自定义上传）（0.2.2，2026-12-31）

### 21.1 产品行为

- **设备列表**：每行左侧显示 40 DIP 圆角徽标；设备平台类型决定默认徽标——macOS（深灰渐变 + 白色 Apple）、Windows（蓝色渐变 + 白色四格）、Linux（浅银渐变 + Tux 企鹅）；旧记录（无平台字段）显示中性显示器徽标。排序模式卡片同样显示图标（替换原序号）。
- **新建 / 编辑设备页**：「设备信息」新增「设备平台类型」下拉（macOS / Windows / Linux，默认 macOS，编辑时回显已保存平台）与「设备图标」区：52 DIP 预览 + 状态文字（「<平台> 默认图标」/「自定义图标」）+「选择图片」+ 自定义时的「恢复默认」。切换平台时默认徽标实时切换。
- **自定义上传**：点「选择图片」拉起系统照片选择器（Photo Picker，无需存储权限）；选中后居中裁成方形并缩放为 160×160 PNG 作为预览；保存设备时写入 `userDataDir/logos/<设备ID>.png`（0600）；删除设备时清理该文件；「恢复默认」在保存时删除文件并回到平台徽标。
- 只支持 JPG / PNG / GIF / WebP 图片（HEIC 等提示换图）；单文件上限 16MB、源尺寸上限 12000px。

### 21.2 实现

- `internal/profiles/profiles.go`：`Machine` 新增 `platform`（`mac` / `windows` / `linux`），`NormalizePlatform` 归一化（macos/darwin/osx→mac，win/win32→windows 等；未知→空，显示中性徽标）；加载 / 新增 / 更新时归一化。
- `internal/app/assets/logos/{macos,windows,linux,default}.svg`（全彩 SVG 徽标，`go:embed`）；`internal/app/logo.go`：`defaultLogoSVG` / `labelForPlatform` / `platformFromLabel`、`processLogoImage`（解码 → 居中裁方 → `x/image/draw` CatmullRom 缩放到 160 → PNG 编码；空/超大/非法输入返回中文错误）、App 侧 `logoDir` / `logoCache` 与 `customLogoSource` / `hasCustomLogo` / `machineLogoSource` / `setMachineLogo`（临时文件 + rename 原子写，同步缓存）/ `removeMachineLogo` / `machineLogoTile`；`readLogoFile` 预检查文件大小。
- `internal/app/editor.go`：`platformCh` + `ui.Select`；`logoField`（预览 / 状态 / 选择图片 / 恢复默认 / 错误提示）；`pickLogo` 调 `imagepicker.Pick`（插件导入即自动纳入构建；等待用户选择故另起 goroutine，3 分钟超时，完成后 `uiUpdate` 回到主线程解码预览）；`resetLogo`；`editorInput` 携带 platform / logo 字段；`apply` 保存 `Platform`，并在保存成功后执行 `saveLogo`（新增与编辑共用；失败仅提示不阻塞设备保存）。
- `internal/app/list.go`：`machineRow` 改为自绘列表行（内嵌 `mobile.SwipeRow` 左滑编辑/删除）：Logo 40 + 标题/副标题 `MaxLines(1)` 省略号 + 状态列 + chevron + `mobile.Ink` 波纹（长主机名不再换行撑高行）；`machineSortRow` 左侧 32 DIP 图标；`removeMachine` 调 `removeMachineLogo`。
- 依赖：`go.mod` 将 `golang.org/x/image` 升为直接依赖（缩放与 WebP 解码）；`go.sum` 由 `go mod tidy` 更新。
- 测试：`logo_test.go`（默认徽标可渲染且互异、平台标签往返、`processLogoImage` 裁剪/缩放/拒绝空与超大、logo 存取/跨实例读盘/删除回退）；`ui_test.go` 新增 `TestEditorPlatformAndLogoSections`（平台/图标区文案、切换平台更新默认标签、自定义与恢复默认、已有自定义图标回显）；profiles 平台归一化。

### 21.3 模拟器验收（API 36 arm64 headless，debug 构建）

- 旧记录两台设备显示中性显示器徽标；编辑 `pc2` 选择 Windows → 编辑页预览实时切为 Windows 徽标、文案「Windows 默认图标」→ 保存后列表显示 Windows 徽标，`machines.json` 写入 `"platform":"windows"`。
- 新建 `tb` 选择 Linux（平台下拉实时带出企鹅徽标）→ 保存后列表显示 Linux 徽标，`"platform":"linux"`。
- 推送测试图到相册后编辑 `pc2` → 选择图片 → 系统 Photo Picker 选中 → 编辑页显示裁剪为方形的自定义预览与「恢复默认」→ 保存后列表显示自定义图标，`files/Cursor Bridge/logos/<设备ID>.png` 落盘（11 KB）。
- 编辑中「恢复默认」→ 文案与预览回到 Windows 徽标 → 保存后图标文件删除、列表回到 Windows 徽标。
- 排序模式卡片显示对应设备图标，拖动排序不受影响。

---

## 22. 后台保活与底部标签栏美化（0.2.3，2026-12-31）

> 0.2.3 发布内容；对应实况通知调研见桥接仓库 `docs/live-notifications-design.md`（调研完成，暂不实施）。

### 22.1 后台保活（通知设置）

- **产品行为**：设置页「通知」分组新增「后台保活」开关（默认关闭，`notifications.json` 新增 `keepAlive` 字段，旧文件缺省为 false）。开启后启动 Android 前台服务，退到后台/锁屏仍继续 8 秒轮询通知 feed，通知栏显示一条低重要性静默常驻通知「Cursor Bridge 正在后台监听」（渠道 `mygo.keepalive`，`IMPORTANCE_LOW`，不可划掉）；关闭即停止服务并移除常驻通知，回到原有「仅前台实时 + 回前台补发」兜底。开关开启后副标题显示「已开启 · 后台监听中，常驻通知会显示在通知栏」，并出现「允许后台运行」入口（`ACTION_REQUEST_IGNORE_BATTERY_OPTIMIZATIONS`，已允许时副标题改为「已忽略电池优化；部分机型还需在系统设置中允许自启动」）；通知权限未开启或启动失败时在开关下方显示内联提示。
- **原生实现（Mygo 移动插件）**：新增 `internal/app/keepalive` 包（`mygo-plugin.json` + `android/KeepAlivePlugin.kt`、`android/KeepAliveService.kt`，由 `mygo build` 并入宿主 `dev.mygo` 包与 Gradle）：
  - manifest 合并权限 `FOREGROUND_SERVICE`、`FOREGROUND_SERVICE_SPECIAL_USE`、`REQUEST_IGNORE_BATTERY_OPTIMIZATIONS` 与 `<service android:name="dev.mygo.KeepAliveService" android:exported="false" android:foregroundServiceType="specialUse">`（含 `PROPERTY_SPECIAL_USE_FGS_SUBTYPE`）；
  - 服务 `onStartCommand` 调用 `startForeground`（API 34+ 带 `FOREGROUND_SERVICE_TYPE_SPECIAL_USE`），`START_NOT_STICKY`（进程被强杀后重新打开 App 自动恢复）；选 `specialUse` 避开 Android 15+ `dataSync` 6 小时/24 小时上限（GitHub Releases 侧载不分发 Play，无需 Play 声明审核）；
  - 插件方法：`start`（首次开启时经 `PluginHost.requestPermissions` 申请 Android 13+ 通知权限，即使拒绝也启动服务）、`stop`、`state`（running / notificationGranted / ignoringBattery）、`requestIgnoreBattery`（优先系统弹窗，缺失时打开电池优化列表）。
- **Go 侧**：
  - `internal/app/keepalive.go`：`keepAliveBackend` 接口（默认 `nativeKeepAlive` 调插件，测试用 fake 替身）、`setKeepAlive`（保存偏好 → 启动/停止服务 → 失败回滚开关并提示）、`startKeepAliveAtStart`、`resumeKeepAlive`（回前台刷新电池状态/重启丢失的服务）、`requestIgnoreBatteryOptimizations` 与 `watchBatteryExemption`（系统电池优化弹窗打开后每 1.5s 轮询豁免状态、最多 60s，用户允许后无需切换前后台即刷新副标题）、`notifyPollBlocked()`（`suspended && !keepAliveOn` 的单一门控）、`keepAliveHint` 原子提示；
  - `internal/app/notify.go`：`notifyLoop` / `startNotifyPoll` / `pollAllNotifications` 三处 `suspended` 判断改走 `notifyPollBlocked()`；
  - `internal/app/app.go`：`New` 初始化 backend，`Start` 按偏好自动恢复服务（不再次弹权限框），`OnResume` 触发 `resumeKeepAlive`；
  - `internal/app/list.go`：设置页「后台保活」开关（`settingsToggleRow`，闪电图标）、状态副标题、内联提示、「允许后台运行」行（充电电池图标）、关于页文案更新；`internal/app/icons.go` 新增 `iconBolt` / `iconBattery`。
- **测试**：`keepalive_test.go`（偏好持久化/旧文件兼容、启停与门控、失败回滚、不支持环境、通知权限提示、启动与恢复、电池优化引导）；`ui_test.go` 新增 `TestSettingsKeepAliveRow`（默认/开启/电池豁免/提示/无插件隐藏）；`notify_test.go` 既有用例回归通过；`go vet` 干净。
- **模拟器验收（API 36 arm64 headless，release APK，隔离测试服务 + 测试隧道 `tunnel-test` + 桩 Agent Host）**：
  - 设置页开启「后台保活」→ `notifications.json` 写 `"keepAlive": true`；`dumpsys activity services` 显示 `KeepAliveService` `isForeground=true types=0x40000000`；`dumpsys notification` 显示常驻通知 `flags=ONGOING_EVENT|NO_CLEAR|FOREGROUND_SERVICE`、`channel=mygo.keepalive` `importance=2`、无声音震动；
  - 退到桌面（后台）后在测试库结束一个运行中会话 → 12 秒内三台设备各自弹出「任务完成」通知（后台持续轮询生效）；
  - 关闭「后台保活」→ 偏好写 `"keepAlive": false`、服务消失、常驻通知与「允许后台运行」行消失；退后台结束会话期间无通知，回到 App 后立即补发三台设备完成通知（兜底逻辑不变）；
  - 再次开启 → 强杀进程（`am force-stop`）→ 重启 App → `Start` 自动恢复前台服务与常驻通知；
  - 点击「允许后台运行」→ 系统「Let app always run in background?」弹窗 → Allow → `dumpsys deviceidle whitelist` 含 `com.cursorbridge.app`，停留 App 内约 2 秒后副标题自动变为「已忽略电池优化；部分机型还需在系统设置中允许自启动」（`watchBatteryExemption` 轮询）；撤销豁免并回前台后副标题回到「点击允许本应用忽略电池优化，提高后台存活率」。
- **限制**：进程被系统/厂商省电策略强杀后需重新打开 App 才恢复保活（`START_NOT_STICKY`）；部分国产 ROM 仍需用户在系统设置中允许自启动；FCM 未做。

### 22.2 底部标签栏美化

- `internal/app/list.go`：`tabBar` 从 54dp 改为 60dp、`t.Surface` 表面色 + 顶部 0.5 细线；`tabButton` 改用与设置页一致的 `ui.Icon` + SVG 线性图标（`icons.go` 新增 `iconTabDevices` 显示器+手机、`iconTabSettings` 齿轮；22dp），激活项图标包在 30dp 高/15 圆角胶囊（`Accent.Alpha(0.12)`）内、图标与文字用 Accent 色、文字 12sp/600，未激活用 `TextMuted`/500；移除旧手绘 `machinesIcon` / `settingsIcon` / `strokeIcon`。
- **测试**：`logo_test.go` 新增 `TestTabAndRowIconsRender`（4 个新 SVG 图标可解析、无 unsupported、可渲染非空）；`ui_test.go` 既有标签切换测试通过；模拟器截图确认设备列表页与设置页底栏（图标辨识度、胶囊、字重对比）。

---

## 23. 壳模式侧栏「返回设备列表」入口（0.2.4，2026-12-31）

> 对应桥接仓库 0.3.84；配合 `?shell=1` 壳模式。截图：`test/tmp/shots/emu-22-sidebar-open.png`（侧栏按钮）、`emu-23-back-to-list.png`（点击后回设备列表）。

### 23.1 产品行为

- App 环境（`?shell=1` 壳模式）下，页面左侧栏头部在设置（齿轮）按钮左侧新增「返回设备列表」图标按钮（返回箭头 + 屏幕，`aria-label` / `title`「返回设备列表」）。
- 点击后直接关闭设备页 WebView，回到 App 原生设备列表（无论当前在首页/会话详情/抽屉），不经过页面返回栈；系统返回手势的逐层返回行为保持不变。
- 仅当页面检测到宿主壳提供 `window.__bridgeShellOpenDeviceList()` 时显示：浏览器 / PWA、旧版 App 不显示；旧版桥接页面（< 0.3.84）无该按钮，自动降级（仍可用系统返回与首页返回）。

### 23.2 实现

- **桥接层页面**（`magpie-agent-cursor-bridge-enhanced` 0.3.84，`control/execution.html` / `execution-ui.js` / `execution.css`）：
  - 侧栏头部新增 `<button id="shellDeviceList" class="cx-side-device-list" ... hidden>`；`svgIcon('devicesBack')` 图标；`setupShellDeviceList()` 仅在 `SHELL_MODE` 且 `typeof window.__bridgeShellOpenDeviceList === 'function'` 时取消 `hidden` 并绑定点击调用；`initSidebar` 初始化图标。
  - 手机端头部顺序：品牌(1) → 设备列表按钮(2，`margin-left:auto`) → 设置(3) → 关闭列表/返回(4)；无 hook 时按钮 `[hidden]` 不占位，`[hidden] + .cx-side-display-toggle` 仍将设置按钮推到右侧。桌面/紧凑侧栏同样位于设置按钮左侧。
- **App 侧**（`internal/app/webview.go`）：
  - `shellDeviceListScript()` 追加到设备页 `PreloadScript`，文档起始注入 `window.__bridgeShellOpenDeviceList = function(){ location.href = "/__bridge_shell__/device-list"; }`（同源相对路径）。
  - `OnWillNavigate` 先判断 `isShellDeviceListNav(raw, mp.origin)`（同源 + 路径为哨兵 `shellDeviceListPath`），命中则 `PreventDefault()` 并 `go a.closeMachine()`；哨兵请求不会发出。
  - 仍为 untrusted page（不开放 Go 绑定 / TrustedOrigins）。
- **兼容**：新 App + 旧页面 → 页面无按钮；旧 App + 新页面 → 无 hook 按钮隐藏；新 App + 新页面 → 显示并可用。

### 23.3 测试

- 桥接仓库 `test/execution.test.js`：按钮标记与顺序（在设置按钮之前）、`#shellDeviceList` 默认 `hidden`、CSS 顺序与 `[hidden]` 兜底、`devicesBack` 图标、`setupShellDeviceList()` 的 hook 检测与调用；`demo/` 同步。
- App 仓库 `internal/app/webview_test.go`：`shellDeviceListScript()` 含 hook 与哨兵路径；`isShellDeviceListNav` 匹配同源哨兵（含 query），拒绝其它路径 / 其它 origin / http / 前后缀伪造域名 / 空 origin。`go test ./...` 全部通过。
- 浏览器层（headless Chrome + `demo/app.html?shell=1`，390×844）：注入 hook 后侧栏按钮显示、位于设置左侧、触摸点击触发 hook；无 hook 时保持隐藏且设置按钮仍靠右。

### 23.4 模拟器验收（2026-12-31，Windows 本机）

- 环境：Android SDK emulator 37.3.10 + `system-images;android-36;google_apis;x86_64`，AVD `cursor-bridge-api36`（Pixel 7，Android 16，x86_64，`hw.keyboard=yes`），headless `-gpu host`（WHPX + Intel Iris Xe；软件渲染器在此模拟器上会因 LLVM JIT 崩溃）；debug x86_64 构建（临时 `mygo.json` `android.abis` 含 `amd64`，`go tool mygo build -platform android/amd64 -debug`）安装到模拟器，`MYGO_AUTOMATION=@app` + `mygo-automation` 驱动原生 UI，WebView CDP（`tcp:9333`）检查页面。
- 后端：真实桥接 `https://tunnel-2.example.com`（0.3.83，只读；测试期间临时将工作区 0.3.84 前端文件覆盖到本机已安装 release 目录的 `control/execution-{html,css,ui.js}`，测试后已按备份恢复并校验 SHA-256）。设备添加用「连接密钥」模式验证并保存。
- 通过项：
  - 添加设备成功（设备卡显示 `DESKTOP-525VKL7 · <域名>`，在线）；
  - WebView 加载 `?shell=1`，页面 `typeof window.__bridgeShellOpenDeviceList === 'function'`（PreloadScript 注入生效）；
  - 打开侧栏：`#shellDeviceList` 可见（`hidden=false`）、位于设置按钮左侧（按钮 x=301 / 设置 x=335 / 关闭 x=369，y=19，29×29 CSS px，间距 6px），顺序「品牌 → 设备列表 → 设置 → 关闭」，无重叠/换行（截图 `emu-22-sidebar-open.png`）；
  - 真实触摸点击按钮（adb input tap）：WebView 页面 CDP target 消失（`type=page` 计数 0），原生界面回到设备列表（`mygo-automation snapshot` 显示设备卡片 + 底部标签；截图 `emu-23-back-to-list.png`）；
  - 回归：恢复旧版前端后重开设备页，系统返回（keyevent 4）在首页直接回到设备列表（`__bridgeShellBack()` 返回 false → `closeMachine()`），行为不变。
- 未覆盖：旧版 App 实机（由 headless Chrome 无 hook 用例覆盖隐藏逻辑）；真机手势返回（本次改动未涉及返回路径）。

---

## 24. 实况通知（Android Live Updates，0.2.5，2026-12-31）

> 对应桥接仓库 0.3.85（通知 feed 新增 `active[]`）；完整方案与验收详见桥接仓库 `docs/live-notifications-design.md`。

### 24.1 产品行为

- 设置页「通知」组新增独立开关「实况通知」（默认关闭，`notifications.json` 的 `live`，旧文件兼容默认 false）；不改变四类事件通知开关的语义；开启时轮询间隔 5 秒（否则 8 秒）。
- 有任务运行时每台设备一条静默常驻通知（渠道 `mygo.live`，低重要性、无声音震动，`setOngoing` / `setOnlyAlertOnce`，与「后台保活」常驻通知分开显示）：
  - 标题：`设备 · N 个任务运行中`（有待处理交互追加 `· M 个等待处理`）；
  - 正文：`“最近更新的会话” [等 N 个任务] · 状态`，状态按 `active[]` 的 `state` 映射：`model` → 模型生成中、`tool` → 调用工具：X、`waiting` → 等待客户端响应；有待处理交互追加 `· 待授权/待回答`；
  - 状态栏胶囊文本（Android 16+ `shortCriticalText`，≤7 字）：待授权 / 待回答 / `N 个任务` / 运行中；
  - Android 16+ 请求提升为 Live Update（`ProgressStyle` indeterminate、`shortCriticalText`、`android.requestPromotedOngoing` extra、manifest `POST_PROMOTED_NOTIFICATIONS`），未提升自动为普通常驻通知；< 36 使用 `BigTextStyle`；
  - 点击：单任务直达该会话（通知 id 第 4 段为会话 ID，复用 `mygo.notification` 点击链路）；多任务打开设备页（第 4 段为 `-`，`conversationID=""`）；
  - 任务全部结束自动关闭（由完成/失败事件通知接管）；关闭开关 / 删除设备 / 清除凭据立即关闭；用户划掉后按「运行 + 待处理集合」变化解除抑制（`active()` 轮询对账）；旧桥接（无 `active` 字段）静默不显示并在设置页提示升级（0.3.85+）；
  - 未开「后台保活」时退后台停止轮询（通知保留最后一次内容），回前台立即刷新；开启保活则后台持续更新。

### 24.2 实现

- `internal/bridgeclient/types.go`：`NotifyActive`、`NotifyFeed.Active` 与 `ActiveSupported`（自定义 `UnmarshalJSON` 区分旧桥接缺字段与空数组）。
- `internal/app/notify_prefs.go`：`NotifyPrefs.Live` / `live` 字段、`setLive`、`pollWanted()`；`NotifyLive` 通知类型常量（不进四类 `validNotifyKind`，`parseNotifyNotificationID` 特判）。
- `internal/app/live.go`：`notifyLiveContent` 文案 / `liveChip` / `liveKey` / `reconcileMachineLive` 状态机 / `executeLiveActions` / `closeLiveNotifications` / `liveBridgeNotice` / `setLivePref`；`notifyLoop` 动态间隔 `notifyPollEvery()`；`pendingWaitInfo` 统一等待处理计数。
- `internal/app/livenotify/`：Go 包装（`Show` / `Close` / `Active` / `Available`）+ `android/LiveNotifyPlugin.kt`（渠道 `mygo.live`、`Notification.Builder` ongoing/silent、API 36+ `ProgressStyle` + `shortCriticalText` + promoted extra、`active()` 返回当前 live 标签、`promoted` 返回值）+ `mygo-plugin.json`（`POST_PROMOTED_NOTIFICATIONS` 字面量）。
- `internal/app/notify.go`：`parseNotifyNotificationID` 支持 `cbn|<machine>|live|<conv 或 ->|live`；`pollNotifyMachine` 集成 live 对账（`Active()`）与 `executeLiveActions`；`dropNotifyState(s)` 关闭 live 通知；`feedPendingConversations` 改用 `pendingWaitInfo`。
- `internal/app/list.go` / `icons.go`：设置页「实况通知」开关（`iconActivity` 脉冲图标、副标题与保活联动提示、旧桥接提示）、关于页文案。

### 24.3 测试

- `live_test.go`：文案与 chip（≤7 字）、`livePending`、状态机 lifecycle（0→1 / 不变 / 内容变化 / 多任务切换 ID / 划掉抑制与解除 / 结束清理 / 关闭开关 / 旧桥接）、ID 解析、`live` 偏好持久化与旧文件兼容、轮询间隔与 `pollWanted`、设置开关关闭通知、执行动作与错误提示、删除设备/清凭据关闭、旧桥接提示。
- `bridgeclient/client_test.go`：`active` 字段解析（含 `tools`/`startedAt`）与旧响应无字段兼容。
- `go test ./...` 全部通过，`go vet ./...` 干净。

### 24.4 模拟器验收（Android 16 / API 36.0 arm64，`cursor-bridge-api36`，debug APK）

- 环境：隔离测试服务 `test/tmp/home` + 桩 Agent Host（`test/tmp/notify-harness.mjs`）+ 测试隧道 `tunnel-test`；DB 的 `conv-q` / `conv-live` 为运行中会话。
- 通过项：
  - 开关默认关闭（旧 `notifications.json` 无 `live`）→ 打开后落盘 `"live": true`、副标题切换「已开启 · 任务运行中在通知栏/锁屏实时更新」；关闭落盘 `"live": false`；
  - 三台设备各一条 live 通知（`id=27766` / 0x6c76，`channel=mygo.live` importance 2，`flags=ONGOING_EVENT|ONLY_ALERT_ONCE|SILENT`，`category=progress`）；
  - `dumpsys notification --noredact`：`android.template=android.app.Notification$ProgressStyle`、`android.progressIndeterminate=true`、`android.requestPromotedOngoing=true`、`android.shortCriticalText=待授权`、标题 `pc2 · 2 个任务运行中 · 2 个等待处理`、正文 `“等待回答的会话” 等 2 个任务 · 模型生成中 · 待授权/待回答`；
  - 状态实时更新（DB 注入 running `llm_calls` / pending `tool_rounds`）：同一 ID 静默原地更新为「模型生成中」/「调用工具：Shell」；单任务时 ID 变为 `…|live|conv-live|live`、旧多任务 ID 关闭；
  - 任务结束：`finish conv-q` → 单任务通知「`pc2 · 1 个任务运行中 · 1 个等待处理` / “等待审批的会话” · 调用工具：Shell · 待授权」并存 done 事件通知；全部结束 → live 通知 0 条、done 三台接管；
  - 点击（`am start` 带 `mygo.notification` extra 等价通知 contentIntent）：多任务 → 设备页（从会话详情回到首页）；单任务 → 直达「等待审批的会话」详情；
  - 关闭开关 → 1.2 秒内 live 通知消失（不等轮询）；重新打开 → 7 秒内恢复；
  - 保活开 + 后台：改状态后 8 秒内正文更新；保活关 + 后台：12 秒不更新，回前台 2.5 秒内恢复更新。
- 观察/未覆盖：`FLAG_PROMOTED_ONGOING` 未置位（API 36.0 无提升管线，预期；真机状态栏胶囊需 Android 16 QPR1+ / ColorOS 16 验证）；模拟器上 ongoing 通知不可滑动清除，划掉抑制未做端到端验证（由 `TestReconcileLiveLifecycle` 覆盖）。

---

## 25. 交互细节优化（0.2.6，2027-01-01）

### 25.1 默认设备冷启动实时探测

- 冷启动不再无条件打开默认设备：`Start()` 先处理通知冷启动目标；无通知目标时后台执行 `autoOpenDefault()`——对默认设备发起一次实时 `Overview` 请求（不带 ETag，超时 6 秒 `defaultProbeTimeout`）。
- 探测成功（真实在线）→ 回到主线程检查当前未打开任何设备页（用户在探测期间已手动操作则不覆盖）→ `openMachine(id)` 进入远程控制页首页（`?shell=1`，不带 `conversation`）。
- 探测失败 / 超时 / 需要认证 → 停留在设备列表（首页），状态由常规刷新继续更新。
- 热恢复（进程存活、从后台回前台）保持当前页面，不重新触发自动进入。

### 25.2 通知跳转同页面不重载

- `openMachineTarget(id, conversationID)` 在同设备 WebView 已打开时读取 `Page().URL()`：`samePageTarget(url, conversationID)` 比较 URL 的 `conversation` 参数——目标会话就是当前打开的会话（或目标为设备页首页且当前 URL 无 `conversation` 参数，如多任务实况通知）→ 直接返回，不调用 `LoadURL`；目标不同才加载新地址。
- 页面内导航（`history.replaceState`）会同步 `conversation` 参数，因此判断与屏幕内容一致；草稿态不带 `conversation` 参数，仍会正常加载目标会话。

### 25.3 编辑设备非认证字段本地保存

- 编辑已有设备时，若归一化后地址与认证方式均未变、未填写连接密钥 / 动态密码，且设备已有保存的凭据（连接密钥或 Cookie）→ 本地直接保存（`doLocalSave`）：沿用原 `AuthMode`、密钥、Cookie、Host/状态字段，仅更新名称 / 平台 / 地址（未变）/ 图标 / 默认设备标记；不联网验证、不提示补填凭据。
- 其余情况（改了地址、切换认证方式、填了新密钥或动态密码、或设备没有任何已保存凭据）→ 走原有完整验证流程。
- 判定逻辑抽为 `localOnlyEdit(mode, norm)`、字段应用抽为 `localEditMachine(...)`，便于单测。

### 25.4 扫码独立全屏页面

- 点击「扫码添加」不再在表单卡片内嵌相机小窗：创建独立 Push 页面「扫码添加」（`scanView`：相机预览 `ui.WebView(c, cam).Fill()` 铺满内容区 + 顶部提示条「把电脑控制台的二维码对准相机」+ 底部全宽「取消扫码」按钮），`camera.New` 绑定该扫码窗口。
- 系统返回键 / 返回箭头由 Push 栈弹回编辑页（`OnClosed` 复位相机与状态）；「取消扫码」按钮与识别成功同样关闭扫码页并回到编辑页（表单内容保留）；识别成功回填地址（及旧 `#k=` 密钥）。
- 实现取舍：Push 窗口的系统返回由原生导航栈优先处理（`Navigation.back()`），`OverlayShortcut(KeyBack)` 无法在编辑页叠加层里拦截，因此采用独立扫码页；扫码页关闭用 `OnClosed` 注册清理（系统弹栈不触发 `OnClose`）。
- 编辑窗口同时注册 `OnClosed` 清理（`closed` 标记与扫码清理），系统弹栈关闭编辑器时同样释放相机。

### 25.5 测试

- `helpers_test.go`：`TestLocalOnlyEdit`（仅改名称本地保存、填写动态码/密钥走验证、地址或认证方式变更走验证、无凭据设备必须验证、仅动态密码 + Cookie 可本地保存、新建设备不走本地方案）、`TestLocalEditMachineKeepsCredentialsAndStatus`（只应用非认证字段，认证方式 / Host / 状态保留）。
- `webview_test.go`：`TestSamePageTarget`（同会话、不同会话、无 conversation 参数、首页目标、空值、非法 URL）。
- `go test ./...` 全部通过。

### 25.6 模拟器验收（2027-01-01，macOS + `cursor-bridge-api36` arm64 模拟器，debug APK）

- 后端：隔离执行服务 `test/tmp/home`（`batch1-harness.mjs`，端口 13591）+ `tunnel-test` 测试隧道；设备以 `tunnel-test` 域名 + 连接密钥模式添加并在线。
- 通过项：
  - 在线冷启动（force-stop 后 `am start`）→ 直接进入设备远程控制页首页；停掉隔离服务后冷启动 → 停留在设备列表（设备显示离线）；
  - 编辑设备连接密钥留空仅改名称 → 保存成功（不提示请输入连接密钥），列表显示新名称且仍在线；
  - 通知跳转（`am start --es mygo.notification`，与通知点击同一处理链路）：打开 conv-live 后注入页面标记 → 同会话通知 → 标记保留、URL 不变（不重载）；换 conv-mixed 通知 → 页面重载并切到目标会话；
  - 扫码：点击「扫码添加」→ 首次相机权限弹窗 → 允许后进入独立全屏「扫码添加」页面（提示条 + 相机预览铺满 + 取消扫码按钮）；系统返回 → 回编辑页且表单保留；再次扫码可正常重开；点击「取消扫码」→ 回编辑页。
- 未覆盖：二维码识别成功回调（模拟器无真实摄像头画面）；下拉通知栏真实点击（本次模拟器上观察到一次未携带 extra 的 LAUNCHER 启动，跳转逻辑以上述等价 intent 路径验证）。


---

## 26. WebView 原生下载通道（0.2.7，2027-01-01）

### 26.1 背景与根因

- 现象：远程控制页在 App 内「下载到手机」（导出长图 / 导出 Markdown / 文件查看器下载）点击后页面 toast「已开始下载」，但手机里没有文件；浏览器 / PWA 正常。
- 根因（§18.4）：Android WebView 自身不保存下载，必须 `WebView.setDownloadListener`；Mygo 的 Android 宿主 `WebWindow` 未注册下载监听 —— `OnWillDownload` 空回调在 Android 不会被调用；`navigator.share` / `navigator.canShare` 在 WebView 中为 undefined（实测），页面只能走 `<a download>`（blob URL），被静默丢弃。

### 26.2 实现（本地 Mygo 补丁 + 页面配合）

- `third_party/mygo/internal/mobile/android/mygo/src/main/java/dev/mygo/WebWindow.kt`：`init` 调 `setupDownloads()`；`web.setDownloadListener`：
  - `blob:` / `data:`：先 `evaluateJavascript` 读页面建议名（`window.__bridgeDownloadName`，读后即清；DownloadListener 对 blob 拿不到 `a[download]` 名称、`contentDisposition` 为空），再让页面把 blob 读成 base64（`window.__mygoDl`；轮询 60ms、上限 30s），按 64K 字符分块取回解码写入公共 Downloads —— Android 10+ `MediaStore.Downloads`（`RELATIVE_PATH=Download`、`IS_PENDING` 1→0 收尾，失败删除；同名自动编号），旧版写 app 外部 Downloads 目录；成功 Toast「已保存到下载：<文件名>」。
  - `http(s):`：交系统 `DownloadManager`（带页面 Cookie 与 User-Agent，通知栏显示，落公共 Downloads）。
- 页面侧（桥接仓库 0.3.92）：`saveBlobDownload` 与图片查看器下载在 `anchor.click()` 前写 `window.__bridgeDownloadName = 文件名`；CSP `connect-src 'self' blob:`（壳层在页面上下文 `fetch(blob:)` 读字节需要）。
- 注意：`third_party/mygo` 是项目内模块副本，升级 Mygo 时需保留该补丁（与 #4670 一并）。

### 26.3 模拟器验收（2027-01-01，`cursor-bridge-api36`，0.2.7 APK）

- 安装 `build/android/cursor-bridge-0.2.7.apk`（arm64，x86_64 模拟器经 ARM 转译运行），隔离服务 + `tunnel-test`。
- 文件查看器图片预览（`conv-img` 文件引用 `shot.png`）→ 下载按钮 → `/sdcard/Download/shot.png`（12363B，PNG 魔数正确）。
- 导出会话长图 → 保存弹层「下载到手机」→ `/sdcard/Download/conversation-conv-img.png`（72210B，PNG 正确）；导出会话 Markdown → `conversation-conv-img.md`（135B，内容正确）；重复下载自动编号 `conversation-conv-img (1).md`。
- `content query --uri content://media/external/downloads`：`is_pending=0`，`_display_name` 为页面建议的文件名。
- 0.2.6 首版补丁时因 CSP 未放开 `blob:` 出现 `Refused to connect to blob:... connect-src 'self'`（页面读取 blob 失败）——已在桥接 0.3.92 CSP 修复。
