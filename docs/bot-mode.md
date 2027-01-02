# Bot 模式 · App 端设计方案（Bot 通知类型、偏好开关与文案）

> 状态：**已实施（2027-01-02，基于 2027-01-01 修订方案）**。分支 `feat/bot-mode`。
> 配套：桥接层仓库 `magpie-agent-cursor-bridge-enhanced` 的 `docs/bot-mode-e2e-design.md`（端到端详细设计，§5.11 Bot 系统消息通知 / §5.9 / §8.3）与 `docs/bot-layer-frontend-integration-design.md`。
> 关联文档：[design.md](design.md)（App 总体设计）· [testing.md](testing.md)
> 实施备注（2027-01-02）：`notifyEventContent` 对全部事件 kind 统一按 `ev.BotName` 拼接 `botName · ev.Title` 会话标签（手动 Bot 会话的 `done/failed` 也带 Bot 名前缀，对应 e2e §5.11）；`bot_done` 在 `ev.AutomationName` 非空时于「已完成」后附 `（自动化名）`（`“issue 值班 · Home Chat”已完成（Issue 巡检）`），`bot_failed` 只附失败原因；`notifications.json` 的 `types` 键为 kind 值（`bot_done / bot_failed / bot_ask / bot_approval`）。

## 1. 结论与范围

Bot 模式是桥接层（远程控制执行服务）新增的功能，**默认关闭**；开启后新增的 Bot 入口、Bot 会话、待办/自动化/向导/设置等 UI **全部在远程控制网页内实现**。App 端是 WebView 壳，**自动复用网页全部新界面**，App 只做**通知链路**的适配：

1. **定义 4 类 Bot 系统通知**（与现有四类 `done / failed / approval / question` 并列、独立开关）：
   `bot_done`（Bot 自动任务完成）、`bot_failed`（Bot 自动任务失败）、`bot_ask`（Bot 等待你的回答）、`bot_approval`（Bot 等待工具授权）。
2. **设置页「通知」组新增 4 个 Bot 通知开关**（默认全开；存本地 `notifications.json`；`saveLocked()` 的 `Types` map 需补 4 个新键，否则重启后设置丢失）。
3. 通知文案的会话名前缀带 Bot 名（`issue 值班 · Home Chat`）；标题按类型区分（沿用 `设备 · <类型>` 结构，4 类确切文案见 §3、§4.3）。
4. 偏好与 Web 端设置键的映射（两端各自独立存储与生效）：App `NotifyPrefs.BotDone / BotFailed / BotAsk / BotApproval` ↔ Web `botNotify.autoDone / autoFailed / ask / approval`。
5. 不改：等待计数、点击深链、实况通知、WebView 壳、设备列表等。

明确不做：原生 Bot 页面、Bot 管理 UI、Bot 模式开关本身（网页设置里配置；App 只消费服务端 feed）。

## 2. 服务端约定（依赖契约）

桥接层 `GET /api/execution/notifications` 在既有响应上**只加可选字段**（`omitempty`，旧端忽略即兼容）：

| 数组 | 新增 / 变化 |
|---|---|
| `pending[]` | 增 `botId?`、`botName?`（Bot 会话的 `exec_approval` / `ask_question`） |
| `events[]` | `type` 取值新增 `bot_done`（Bot 自动运行完成）、`bot_failed`（自动运行失败 / 超时 / 取消 / 发送失败 / 连续失败自动暂停）；附 `botId?`、`botName?`、`automationName?`。手动 Bot 会话回合结束仍为 `done` / `failed` + `botId/botName` |
| `active[]` | 增 `botName?`（可选，本期不消费） |

Bot 自动 run 的事件分类（bridge 侧规则，App 只消费结果）：

- **分类依据**：bridge 用 `sendUserMessage` 返回的 `turnId` 关联 bridge.db run（`cursor_request_id == turnId`，M1 待验证）→ 命中自动化 run 的终态事件归 `bot_done` / `bot_failed`（带 `botId/botName/automationName`）。
- **合成事件**：`timeout` / `cancelled` / 发送失败等没有 bridge.db 终态的情况，由 bridge 依 `runs.jsonl` 终态合成 feedstock event（feed 事件），`id` 形如 `botrun:<runId>`（供去重）。合成事件同样须带非空 `runId` 与合法 `conversationId`（App 端 `reconcileMachineNotify` 会跳过 `ev.ID` / `ev.RunID` 为空或 `conversationId` 非法的项）。
- **抑制重复**：自动化 run 的通用 `done` / `failed` 事件由 bridge 抑制（只发 `bot_done` / `bot_failed`）；App 无需特判——即使旧桥接仍发通用事件，也按既有 `done/failed` 正常显示。
- **Bot 模式关闭时**：bridge 的 `active[]` / `pending[]` / `events[]` 已过滤 Bot 项 → App 的等待计数、系统通知、实况通知自动不受影响；App 不需要感知 `botMode`，仍按既有开关展示。
- **通知类型开关在 App 本地生效**（与 Web 端各自独立），服务端不做类型开关过滤、全量返回 feed。
- 旧版桥接（无新字段）→ `botId/botName` 为空、事件仅 `done/failed` → 走现有文案，行为与现在完全一致。

## 3. Bot 通知类型定义（App 枚举）

| NotifyKind | key | 通知标题类型文案 / 设置页用名 | 触发来源（feed） |
|---|---|---|---|
| `NotifyBotDone` | `bot_done` | Bot 自动任务完成 | `events[].type = bot_done`（定时 / 一次性 / 事件 / webhook / 自动化「立即运行」完成） |
| `NotifyBotFailed` | `bot_failed` | Bot 自动任务失败 | `events[].type = bot_failed`（失败 / 超时 / 取消 / 发送失败 / 连续失败自动暂停；含 bridge 按 `runs.jsonl` 合成的 `botrun:<runId>` 事件） |
| `NotifyBotAsk` | `bot_ask` | Bot 等待你的回答 | `pending[]` `kind=ask_question` 且 `BotID != ""` |
| `NotifyBotApproval` | `bot_approval` | Bot 等待工具授权 | `pending[]` `kind=exec_approval` 且 `BotID != ""` |

约定：

- `notifyKinds` 顺序 = 现有四类 + Bot 四类（设置页与「测试通知」文案顺序）。
- `NotifyPrefs` 增 `BotDone / BotFailed / BotAsk / BotApproval`（JSON `botDone / botFailed / botAsk / botApproval`，默认 **true**）；与 Web `botNotify.autoDone / autoFailed / ask / approval` 一一对应（两端各自独立存储与生效）。
- 旧 `notifications.json` 缺键时由 `load()` 回退默认全开（`defaultNotifyPrefs()` 起底 + `validNotifyKind` 过滤 `Types` 键）；**但 `saveLocked()` 的 `Types` map 必须显式补 4 个新键**（见 §4.2），否则「关闭 Bot 通知」在重启后丢失（缺键回退 true）。
- `enabled / set / anyEnabled / pollWanted / validNotifyKind` 同步加入 4 个新 kind：
  - `anyEnabled` 纳入 4 项（决定轮询是否继续）；`pollWanted` = `anyEnabled || Live` 自动覆盖；
  - `validNotifyKind` **必须**加入 4 个新 kind——`parseNotifyNotificationID` 用它校验通知 ID 的 kind 段，缺了会导致点击解析失败。
- 通知 ID 与关闭逻辑按 kind 通用，无需另写分支：
  - 事件通知 ID：`notifyEventNotificationID(machineID, kind, convID, ev.ID)` = `cbn|<machine>|<kind>|<conv>|e<sha1(ev.ID) 前 6 字节 hex>`；`ev.ID`（含 `botrun:<runId>`）只参与哈希与 `st.seen` 去重、不进入通知 ID，**无需解析 `botrun:` 前缀**。
  - pending 通知 ID：`cbn|<machine>|<kind>|<conv>|p`，Bot 项 kind 段为 `bot_ask` / `bot_approval`；分组键 `pendingGroupKey(kind, conv)` = `bot_ask|<conv>` 等。
  - `closeNotificationsOfKind(kind)` 按 `shownNote.kind == kind` 关闭已显示通知、按 pending 键前缀 `kind+"|"` 清理 pending 状态——加入新 kind 后自动适配。
  - 点击解析 `parseNotifyNotificationID` 校验 `validNotifyKind` + `ValidConversationID` 后，深链仍按 `conversationId` 打开（见 §5）。

## 4. App 端改动清单（文件级）

### 4.1 `internal/bridgeclient/types.go`

- `NotifyPending`（93 行）增 `BotID string \`json:"botId,omitempty"\``、`BotName string \`json:"botName,omitempty"\``。
- `NotifyEvent`（117 行）增 `BotID`、`BotName`、`AutomationName string \`json:"automationName,omitempty"\``；`Type` 注释改为 `done | failed | bot_done | bot_failed`。
- `NotifyFeed`（142 行）结构不变。

### 4.2 `internal/app/notify_prefs.go`

- `NotifyKind` 增 4 常量：`NotifyBotDone = "bot_done"`、`NotifyBotFailed = "bot_failed"`、`NotifyBotAsk = "bot_ask"`、`NotifyBotApproval = "bot_approval"`。
- `notifyKinds` 增 4 项（现有四类在前、Bot 四类在后）。
- `NotifyPrefs` 增 4 字段：`BotDone bool \`json:"botDone"\``、`BotFailed bool \`json:"botFailed"\``、`BotAsk bool \`json:"botAsk"\``、`BotApproval bool \`json:"botApproval"\``；`defaultNotifyPrefs()` 置 true；`enabled/set` 增分支；`anyEnabled` 纳入 4 项（`pollWanted` = `anyEnabled || Live` 自动覆盖）。
- `validNotifyKind` 增 4 值（`parseNotifyNotificationID` 点击解析的前提）。
- **`saveLocked()`（219 行；`Types` map 在 226 行起）的 `Types` map 必须显式补 4 个新键**（否则关闭状态重启后丢失）：

  ```go
  Types: map[string]bool{
      string(NotifyDone):        s.prefs.Done,
      string(NotifyFailed):      s.prefs.Failed,
      string(NotifyApproval):    s.prefs.Approval,
      string(NotifyQuestion):    s.prefs.Question,
      string(NotifyBotDone):     s.prefs.BotDone,
      string(NotifyBotFailed):   s.prefs.BotFailed,
      string(NotifyBotAsk):      s.prefs.BotAsk,
      string(NotifyBotApproval): s.prefs.BotApproval,
  },
  ```

  漏写则 `load()` 时 Bot 4 键缺失 → 回退默认 true → 用户关闭的 Bot 通知重启后重新打开。`load()` 与 `notifyPrefsFilePayload` 结构本身无需改（`Types` 为 map，`load()` 遍历并经 `validNotifyKind` 过滤；缺键由 `defaultNotifyPrefs()` 起底为 true）。

### 4.3 `internal/app/notify.go`

- 事件映射（`reconcileMachineNotify` 436 行内的 `switch ev.Type`，521 行）：增 `case "bot_done": kind = NotifyBotDone`、`case "bot_failed": kind = NotifyBotFailed`。未知类型继续忽略（旧 App 对新事件静默，不报错）。事件去重仍按 `ev.ID`（`st.seen`），`botrun:<runId>` 与其他事件同规则；前置校验 `ev.ID`、`ev.RunID` 非空且 `ValidConversationID(ev.ConversationID)`（517 行），bridge 合成事件须满足。
- pending 分类（同函数内 `switch p.Kind`，453 行）：当 `p.BotID != ""` 时 `exec_approval → NotifyBotApproval`、`ask_question → NotifyBotAsk`；否则维持现有映射（`Approval` / `Question`）。Bot pending 项不再落通用 question/approval，避免重复通知。
- `notifyKindLabel`（349 行）增 4 标签：`Bot 自动任务完成`、`Bot 自动任务失败`、`Bot 等待你的回答`、`Bot 等待工具授权`（用于测试通知文案与设置页用名）。
- **必须新增 content 分支**（仅改 `notifyKindLabel` 出不了正确标题）：
  - `notifyPendingContent` 的 `switch kind` 目前只有 `NotifyApproval` / `NotifyQuestion` / `default`（default 返回 `设备 · 等待处理`）→ 新增 `NotifyBotApproval` / `NotifyBotAsk` 分支，标题与 detail/suffix 沿用对应通用分支逻辑，仅类型文案改为 `Bot 等待工具授权` / `Bot 等待你的回答` 并在会话标签前加 `botName · `；
  - `notifyEventContent` 的 `default` 返回 `"", ""` → 新增 `NotifyBotDone` / `NotifyBotFailed` 分支，标题类型文案为 `Bot 自动任务完成` / `Bot 自动任务失败`，正文沿用 `已完成` / `执行失败[：failure]` 并加 `botName · ` 会话前缀。
- `notifyPendingContent(deviceName, conversationTitle string, kind NotifyKind, items []bridgeclient.NotifyPending)`（291 行）：**不改函数签名**；Bot 名称从 `items` 中取（聚合组取首个非空 `BotName`，空则原样）。正文的会话标签输入为 `botName · conversationTitle`（两者都有时；`conversationTitle` 为空则用 `botName`），仍经 `notifySessionLabel` 加引号截断；detail / suffix 沿用 `notifyApprovalDetail` / `notifyQuestionDetail` / `notifyCountSuffix`。
- `notifyEventContent(deviceName string, ev bridgeclient.NotifyEvent, kind NotifyKind)`（330 行）：**不改函数签名**；读 `ev.BotName` 拼会话标签 `botName · ev.Title`（`ev.Title` 为空则用 `botName`）；`ev.AutomationName` 非空时可附在正文（可选，不新增标题层级）。
- `notifyTestBody(prefs)`（367 行）：**无需单独改**——它遍历 `notifyKinds` 列出已开启 kind 的 `notifyKindLabel` 并以 `、` 连接；`notifyKinds` 加入 Bot 4 类后测试通知自动覆盖（全开时为 8 类标签，不含 `NotifyLive`）。
- 其余（ID 规则、去重、点击解析、关闭回收、轮询）按 kind 通用，不改逻辑（兼容点见 §3）。

4 类确切文案（沿用现有标题拼接 `device + " · " + 类型` 与正文 `“会话标签” + 内容` 格式）：

| 通知类型 | 标题（示例） | 正文（示例） |
|---|---|---|
| `bot_approval`（Bot 等待工具授权） | `书房电脑 · Bot 等待工具授权` | `“issue 值班 · Home Chat”请求执行命令：npm run build`（多条聚合加 `（等 2 项）`） |
| `bot_ask`（Bot 等待你的回答） | `书房电脑 · Bot 等待你的回答` | `“issue 值班 · Home Chat”：要使用哪种方案？（等 2 问）` |
| `bot_done`（Bot 自动任务完成） | `书房电脑 · Bot 自动任务完成` | `“issue 值班 · Home Chat”已完成`（`ev.AutomationName` 非空时可附自动化名） |
| `bot_failed`（Bot 自动任务失败） | `书房电脑 · Bot 自动任务失败` | `“issue 值班 · Home Chat”执行失败：gateway: HTTP 401`（无失败原因则 `“issue 值班 · Home Chat”执行失败`） |

> 现有代码的文案基准：`notifyPendingContent` 标题为 `device + " · 等待工具授权"` / `device + " · 等待你的回答"`，正文 `“会话名”请求…`；`notifyEventContent` 标题为 `device + " · 任务完成"` / `device + " · 任务失败"`，正文 `“会话名”已完成` / `“会话名”执行失败[：failure]`。Bot 4 类只替换类型文案并给会话标签加 `botName · ` 前缀。

### 4.4 `internal/app/list.go`（设置页）

- 位置：`settingsView`（545 行）的 `settingsGroup(c, "通知", ...)`（576 行）内。现有 4 个 `settingsToggleRow` 顺序为 `notifyDone`（584 行，任务完成）→ `notifyFailed`（596 行，任务失败）→ `notifyApproval`（606 行，工具授权（审批））→ `notifyQuestion`（616 行，等待回答（问答））；随后是 `if a.liveNotifySupported()` 实况通知（624 行，`notifyLive`）、`if a.keepAliveSupported()` 后台保活（649 行，`notifyKeepAlive`）与「发送测试通知」（691 行，`testNotify`）。
- **插入位置**：在 `notifyQuestion` 的 `settingsToggleRow` 闭合（623 行 `})`）之后、`if a.liveNotifySupported()`（624 行）之前插入（第一条 Bot 行前补 `settingsDivider(c)`，其余行间沿用现有分隔），**位于 `liveNotifySupported()` / `keepAliveSupported()` 条件块之外**（任何设备都显示）。注意 App 设置页该组名为「通知」（Web 端设置弹窗对应组名为「消息与提醒」）。
- 4 个开关沿用现有 `settingsToggleRow(c, settingsToggleOptions{...})` 行风格（icon/tint/title/subtitle/value/onChange），行间 `settingsDivider(c)`：
  - `key: "notifyBotDone"`、`title: "Bot 自动任务完成"`、`value: prefs.BotDone`、`onChange: func(on bool) { a.setNotifyPref(NotifyBotDone, on) }`
  - `key: "notifyBotFailed"`、`title: "Bot 自动任务失败"`、`value: prefs.BotFailed`、`onChange: func(on bool) { a.setNotifyPref(NotifyBotFailed, on) }`
  - `key: "notifyBotAsk"`、`title: "Bot 等待你的回答"`、`value: prefs.BotAsk`、`onChange: func(on bool) { a.setNotifyPref(NotifyBotAsk, on) }`
  - `key: "notifyBotApproval"`、`title: "Bot 等待工具授权"`、`value: prefs.BotApproval`、`onChange: func(on bool) { a.setNotifyPref(NotifyBotApproval, on) }`
- subtitle：每行一句触发场景（如「Bot 自动唤醒运行完成时提醒」「Bot 自动唤醒运行失败或超时时提醒」「Bot 会话向你提问时提醒」「Bot 会话等待你批准操作时提醒」），并给出说明文案「仅 Bot 模式开启时会出现」（可放组内说明行或首行 subtitle，沿用现有小字 `ui.Text(...).TextColor(t.TextMuted)` 样式，参考 `notifyIssue` 提示区）。图标复用现有 `iconBell` / `iconDone` / `iconAlert` / `iconQuestion` / `iconShield` 等，无需新增 SVG。

### 4.5 测试

| 文件 | 用例 |
|---|---|
| `internal/bridgeclient/client_test.go` | feed 解析：`bot_done/bot_failed` 事件与 `botId/botName/automationName`；pending 的 `botId/botName`；缺省字段零值不报错。 |
| `internal/app/notify_test.go` | ① `bot_done/bot_failed` 事件 → 对应 kind 通知（标题 `设备 · Bot 自动任务完成/失败`，正文含 `Bot 名 · 会话名` 前缀）；② Bot pending 分流 `bot_ask/bot_approval`（`BotID != ""`；非 Bot 仍 question/approval；Bot 名从 `items` 取、聚合组取首个非空 `BotName`）；③ 关闭某 Bot kind → 不弹且已显示的该 kind 通知被关闭（`setNotifyPref` → `closeNotificationsOfKind`）；④ 旧偏好文件缺 Bot 字段 → 默认全开；**`saveLocked()` 落盘 4 个新键**：关闭某 Bot kind 后 `notifications.json` 的 `types` 含全部 8 键且值正确，重新 `newNotifyPrefsStore` 后关闭状态保持（防重启丢设置）；⑤ 测试通知文案包含 8 类标签；⑥ `botrun:<runId>` 事件去重不重弹、`runId`/`conversationId` 非法跳过；⑦ 点击解析对 `bot_done/bot_failed/bot_ask/bot_approval` 四种 kind 的通知 ID 可解析（`validNotifyKind` 覆盖）。 |
| `internal/app/ui_test.go` | 设置页渲染 4 个 Bot 开关（`notifyBotDone/notifyBotFailed/notifyBotAsk/notifyBotApproval`）与说明文案（现有 `TestSettingsNotifyTypeSwitchesAndHints` 182 行扩展断言）；`setNotifyPref` 持久化。 |

## 5. 不改的部分（显式列出，避免误改）

- 等待计数（`waiting-<device>`）与设备列表状态：来自 feed pending 数量（`feedPendingConversations` → `pendingWaitInfo` 只统计 `exec_approval` / `ask_question`），Bot 项由服务端过滤 / 纳入，无需分支。
- 点击深链：仍按 `conversationId` 直达会话（网页内 Bot 会话是普通会话）。
- 实况通知（`live.go` / `livenotify`）：不动。
- WebView 壳（`?shell=1`、返回钩子、下载通道）：不动；Bot 页面全部走网页。

## 6. 验收

1. 旧桥接 + 新 App：通知文案与现版本一致，无解析错误。
2. 新桥接 + 旧 App：`bot_done/bot_failed` 事件被静默忽略；Bot pending 仍按 question/approval 弹出（仅缺 Bot 分类），无报错。
3. 新桥接 + 新 App（Bot 模式开启）：
   - 定时 / 一次性 / 事件 / 立即运行完成 → `设备 · Bot 自动任务完成`（正文 `“issue 值班 · Home Chat”已完成`，可附自动化名）；
   - 自动运行失败 / 超时 / 取消 / 发送失败 → `设备 · Bot 自动任务失败`；
   - Bot 会话提问 / 授权 → `设备 · Bot 等待你的回答` / `设备 · Bot 等待工具授权`（不出现通用 question/approval 重复通知）；
   - 手动在 Bot 会话发消息的回合结束 → 现有「任务完成/失败」+ Bot 名前缀（`“issue 值班 · Home Chat”已完成`）；
   - 自动化 run 的通用 done/failed 被 bridge 抑制 → 不出现重复的通用通知；
   - `bot_failed` 含 `botrun:<runId>` 合成事件（timeout / cancelled / 发送失败）→ 正常弹出且按 id 去重不重弹；
   - 备注：自动 run 的 `bot_done/bot_failed` 分类依赖 bridge 用 `sendUserMessage` 返回的 `turnId` 关联 bridge.db run（`cursor_request_id == turnId`，**M1 待验证**）。
4. 设置页分别关闭 4 个 Bot 通知开关 → 对应类型不再弹出（现有四类不受影响）；**重启 App 后关闭状态保持**（`saveLocked()` 已落盘 4 个新键）；旧偏好文件升级后默认全开。
5. Bot 模式关闭：bridge 过滤 Bot 项（`active[]` / `pending[]` / `events[]`），不出现任何 Bot 相关通知。
6. `go test ./...` 全绿（含新增用例）。
