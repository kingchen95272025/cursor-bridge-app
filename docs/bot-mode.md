# Bot 模式 · App 端设计方案（Bot 通知类型、偏好开关与文案）

> 状态：**设计方案（2027-01-01）**，尚未实施。分支 `feat/bot-mode`。
> 配套：桥接层仓库 `magpie-agent-cursor-bridge-enhanced` 的 `docs/bot-mode-e2e-design.md`（端到端详细设计，§5.11 Bot 系统消息通知 / §5.9 / §8.3）与 `docs/bot-layer-frontend-integration-design.md`。
> 关联文档：[design.md](design.md)（App 总体设计）· [testing.md](testing.md)

## 1. 结论与范围

Bot 模式是桥接层（远程控制执行服务）新增的功能，**默认关闭**；开启后新增的 Bot 入口、Bot 会话、待办/自动化/向导/设置等 UI **全部在远程控制网页内实现**。App 端是 WebView 壳，**自动复用网页全部新界面**，App 只做**通知链路**的适配：

1. **定义 4 类 Bot 系统通知**（与现有四类 `done / failed / approval / question` 并列、独立开关）：
   `bot_done`（Bot 自动任务完成）、`bot_failed`（Bot 自动任务失败）、`bot_ask`（Bot 等待回答）、`bot_approval`（Bot 等待授权）。
2. **设置页新增「Bot 通知」4 个开关**（默认全开；存本地 `notifications.json`）。
3. 通知文案的会话名前缀带 Bot 名（`issue 值班 · Home Chat`）；标题按类型区分。
4. 不改：等待计数、点击深链、实况通知、WebView 壳、设备列表等。

明确不做：原生 Bot 页面、Bot 管理 UI、Bot 模式开关本身（网页设置里配置；App 只消费服务端 feed）。

## 2. 服务端约定（依赖契约）

桥接层 `GET /api/execution/notifications` 在既有响应上**只加可选字段**（`omitempty`，旧端忽略即兼容）：

| 数组 | 新增 / 变化 |
|---|---|
| `pending[]` | 增 `botId?`、`botName?`（Bot 会话的 `exec_approval` / `ask_question`） |
| `events[]` | `type` 取值新增 `bot_done`（Bot 自动化运行完成）、`bot_failed`（自动运行失败/超时/自动暂停）；附 `botId?`、`botName?`、`automationName?`。手动 Bot 会话回合结束仍为 `done` / `failed` + `botId/botName` |
| `active[]` | 增 `botName?`（可选，本期不消费） |

- **Bot 模式关闭时服务端直接过滤 Bot 相关的 `pending[]` / `events[]`** → App 的等待计数、系统通知、实况通知自动不受影响；App 不需要感知 `botMode`。
- **通知类型开关在 App 本地生效**（与 Web 端各自独立），服务端全量返回 feed。
- 旧版桥接（无新字段）→ `botId/botName` 为空、事件仅 `done/failed` → 走现有文案，行为与现在完全一致。

## 3. Bot 通知类型定义（App 枚举）

| NotifyKind | key | 设置页/通知标题用名 | 触发来源（feed） |
|---|---|---|---|
| `NotifyBotDone` | `bot_done` | Bot 自动任务完成 | `events[].type = bot_done`（定时 / 一次性 / 事件 / 自动化「立即运行」完成） |
| `NotifyBotFailed` | `bot_failed` | Bot 自动任务失败 | `events[].type = bot_failed`（失败 / 超时 / 连续失败自动暂停） |
| `NotifyBotAsk` | `bot_ask` | Bot 等待回答 | `pending[]` `kind=ask_question` 且 `BotID != ""` |
| `NotifyBotApproval` | `bot_approval` | Bot 等待授权 | `pending[]` `kind=exec_approval` 且 `BotID != ""` |

`notifyKinds` 顺序 = 现有四类 + Bot 四类（设置页与「测试通知」文案顺序）。
`NotifyPrefs` 增 `BotDone / BotFailed / BotAsk / BotApproval`（JSON `botDone` 等，默认 **true**；旧 `notifications.json` 缺失字段按默认全开，与现有 `Types` map 的缺省机制一致）。
`enabled / set / anyEnabled / pollWanted / validNotifyKind` 同步加入 4 个新 kind（通知 ID / 点击解析 / `closeNotificationsOfKind` 按 kind 通用，无需另写逻辑）。
`notifyPrefsFilePayload.Types` 为 map，新增 key 自动兼容旧文件。

## 4. App 端改动清单（文件级）

### 4.1 `internal/bridgeclient/types.go`

- `NotifyPending` 增 `BotID string \`json:"botId,omitempty"\``、`BotName string \`json:"botName,omitempty"\``。
- `NotifyEvent` 增 `BotID`、`BotName`、`AutomationName string \`json:"automationName,omitempty"\``；`Type` 注释改为 `done | failed | bot_done | bot_failed`。
- `NotifyFeed` 结构不变。

### 4.2 `internal/app/notify_prefs.go`

- `NotifyKind` 增 4 常量：`NotifyBotDone = "bot_done"`、`NotifyBotFailed = "bot_failed"`、`NotifyBotAsk = "bot_ask"`、`NotifyBotApproval = "bot_approval"`。
- `notifyKinds` 增 4 项（现有四类在前、Bot 四类在后）。
- `NotifyPrefs` 增 4 字段；`defaultNotifyPrefs()` 置 true；`enabled/set` 增分支；`anyEnabled` 纳入 4 项。
- `validNotifyKind` 增 4 值。

### 4.3 `internal/app/notify.go`

- 事件映射（约 520 行 `switch ev.Type`）：增 `case "bot_done": kind = NotifyBotDone`、`case "bot_failed": kind = NotifyBotFailed`。未知类型继续忽略（旧 App 对新事件静默，不报错）。
- pending 分类（约 450 行）：当 `p.BotID != ""` 时 `exec_approval → NotifyBotApproval`、`ask_question → NotifyBotAsk`；否则维持现有映射（`Approval` / `Question`）。
- `notifyKindLabel` 增 4 标签：`Bot 自动任务完成 / Bot 自动任务失败 / Bot 等待回答 / Bot 等待授权`（用于通知标题、测试通知文案、设置页）。
- `notifyPendingContent` / `notifyEventContent`：会话名前缀 `botName · conversationTitle`（聚合组取组内首个非空 `BotName`，空则原样）；标题沿用 `设备 · <kind 标签>`；自动任务完成正文可带自动化名（`issue 值班 · Issue 巡检 已完成`）。
- 其余（ID 规则、去重、点击解析、关闭回收、轮询）按 kind 通用，不改逻辑。

### 4.4 `internal/app/list.go`（设置页）

- 现有「通知」四项开关之后新增小节「**Bot 通知**」4 个开关：
  - Bot 自动任务完成 → `setNotifyPref(NotifyBotDone, on)`
  - Bot 自动任务失败 → `setNotifyPref(NotifyBotFailed, on)`
  - Bot 等待回答 → `setNotifyPref(NotifyBotAsk, on)`
  - Bot 等待授权 → `setNotifyPref(NotifyBotApproval, on)`
- 说明文案：「仅 Bot 模式开启时会出现」。

### 4.5 测试

| 文件 | 用例 |
|---|---|
| `internal/bridgeclient/client_test.go` | feed 解析：`bot_done/bot_failed` 事件与 `botId/botName/automationName`；pending 的 `botId/botName`；缺省字段零值不报错。 |
| `internal/app/notify_test.go` | ① `bot_done/bot_failed` 事件 → 对应 kind 通知（标题含 Bot 文案）；② Bot pending 分流 `bot_ask/bot_approval`（非 Bot 仍 question/approval）；③ 关闭某 Bot kind → 不弹且已显示的该 kind 通知被关闭；④ 旧偏好文件缺 Bot 字段 → 默认全开；⑤ 测试通知文案包含 8 类标签。 |
| `internal/app/ui_test.go` | 设置页渲染「Bot 通知」4 个开关与说明；`setNotifyPref` 持久化。 |

## 5. 不改的部分（显式列出，避免误改）

- 等待计数（`waiting-<device>`）与设备列表状态：来自 feed pending 数量，Bot 项由服务端过滤 / 纳入，无需分支。
- 点击深链：仍按 `conversationId` 直达会话（网页内 Bot 会话是普通会话）。
- 实况通知（`live.go` / `livenotify`）：不动。
- WebView 壳（`?shell=1`、返回钩子、下载通道）：不动；Bot 页面全部走网页。

## 6. 验收

1. 旧桥接 + 新 App：通知文案与现版本一致，无解析错误。
2. 新桥接 + 旧 App：`bot_done/bot_failed` 事件被静默忽略；Bot pending 仍按 question/approval 弹出（仅缺 Bot 分类），无报错。
3. 新桥接 + 新 App（Bot 模式开启）：
   - 定时/事件唤醒完成 → 「Bot 自动任务完成」通知（正文 `issue 值班 · Home Chat` 或带自动化名）；
   - 自动运行失败/超时 → 「Bot 自动任务失败」；
   - Bot 会话提问/授权 → 「Bot 等待回答 / 等待授权」（不出现通用 question/approval 重复通知）；
   - 手动在 Bot 会话发消息的回合结束 → 现有「任务完成/失败」+ Bot 名前缀。
4. 设置页分别关闭 4 个 Bot 通知开关 → 对应类型不再弹出（现有四类不受影响）；旧偏好文件升级后默认全开。
5. Bot 模式关闭：不出现任何 Bot 相关通知。
6. `go test ./...` 全绿（含新增用例）。
