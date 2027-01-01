# Bot 模式 · App 端设计方案（通知字段与文案）

> 状态：**设计方案（2027-01-01）**，尚未实施。分支 `feat/bot-mode`。
> 配套：桥接层仓库 `magpie-agent-cursor-bridge-enhanced` 的 `docs/bot-mode-e2e-design.md`（端到端详细设计，§5.9 / §8.3）与 `docs/bot-layer-frontend-integration-design.md`。
> 关联文档：[design.md](design.md)（App 总体设计）· [testing.md](testing.md)

## 1. 结论与范围

Bot 模式是桥接层（远程控制执行服务）新增的功能，**默认关闭**；开启后新增的 Bot 入口、Bot 会话、待办/自动化/向导/设置等 UI **全部在远程控制网页内实现**。App 端是 WebView 壳，**自动复用网页全部新界面**，因此 App 只做**最小改动**：

1. 通知 feed 解析新增的可选字段 `botId` / `botName`（旧桥接无字段时行为不变）。
2. 系统通知文案在会话名前带 Bot 名（`issue 值班 · Home Chat`）。
3. 其余（等待计数、点击深链、设置页、实况通知、前台轮询逻辑）**不改**。

明确不做：原生 Bot 页面、Bot 管理 UI、独立的 Bot 通知开关（沿用现有四类通知 `done / failed / approval / question`）。

## 2. 服务端约定（依赖契约）

桥接层 `GET /api/execution/notifications` 在既有响应上**只加可选字段**（`omitempty`，旧端忽略即兼容）：

| 数组 | 新增字段 | 出现条件 |
|---|---|---|
| `pending[]` | `botId?`、`botName?` | 该待处理属于 Bot 会话（按 `bot-sessions.json` 反查） |
| `events[]` | `botId?`、`botName?` | 该完成/失败事件来自 Bot 会话 |
| `active[]` | `botName?`（可选，本期不消费） | 同上 |

- **Bot 模式关闭时服务端直接过滤 Bot 相关的 `pending[]` / `events[]`**（不出现在 feed 里）→ App 的等待计数、系统通知、实况通知自动不受影响，App 不需要感知 `botMode` 开关。
- 旧版桥接（无 `/api/execution/bots` 或字段缺省）→ `botId/botName` 为空 → App 走现有文案，行为与现在完全一致。

## 3. App 端改动清单（文件级）

### 3.1 `internal/bridgeclient/types.go`

`NotifyPending`、`NotifyEvent` 结构体各增：

```go
BotID   string `json:"botId,omitempty"`
BotName string `json:"botName,omitempty"`
```

（`NotifyFeed` 结构不变；`active[]` 字段本期不解析。）

### 3.2 `internal/app/notify.go`

- `notifyPendingContent(deviceName, conversationTitle string, kind NotifyKind, items []bridgeclient.NotifyPending)` 增加 `botName string` 参数（聚合组取组内首个非空 `BotName`）。
- `notifyEventContent(deviceName string, ev bridgeclient.NotifyEvent, kind NotifyKind)` 从 `ev.BotName` 读取。
- 会话标签：现有 `notifySessionLabel(title)` 的输入改为：
  - `botName != ""` → `notifySessionLabel(botName + " · " + title)`（例：`issue 值班 · Home Chat`）
  - 否则 → 现行为 `notifySessionLabel(title)`。
- 标题格式保持现状（`设备 · 等待你的回答 / 等待工具授权 / 任务完成 / 任务失败`），只改 body 的会话前缀；不改通知 ID（`cbn|…`）与去重逻辑。

### 3.3 测试

| 文件 | 用例 |
|---|---|
| `internal/bridgeclient/client_test.go` | feed 解析：含 `botId/botName` 的 pending/event 正确映射；缺省字段解析为零值不报错。 |
| `internal/app/notify_test.go` | ① 带 `BotName` 的 pending → body 以 `issue 值班 · Home Chat` 开头；② 无 `BotName` → 与现有断言一致（回归）；③ 同会话多 item 聚合仍只出一条，取组内 `BotName`；④ 事件（done/failed）带 `BotName` 文案。 |

### 3.4 不改的部分（显式列出，避免误改）

- 等待计数（`waiting-<device>`）与设备列表状态：直接来自 feed 的 pending 数量，Bot 项已被服务端过滤/纳入，无需分支。
- 点击深链：仍按 `conversationId` 直达会话（网页内 Bot 会话是普通会话）。
- 设置页、`notify_prefs`、实况通知（`live.go` / `livenotify`）：不动。
- WebView 壳（`?shell=1`、返回钩子、下载通道）：不动；Bot 页面全部走网页。

## 4. 验收

1. 旧桥接 + 新 App：通知文案与现版本一致，无解析错误。
2. 新桥接 + 旧 App：忽略新字段，通知正常（无 Bot 名前缀）。
3. 新桥接 + 新 App（Bot 模式开启）：Bot 会话的等待回答/工具授权/完成/失败通知正文以 `Bot名 · 会话名` 开头；点击直达会话；处理完通知回收。
4. Bot 模式关闭：不出现任何 Bot 相关通知。
5. `go test ./...` 全绿（含新增用例）。
