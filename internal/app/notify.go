package app

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/egoist/mygo"
	"github.com/kingchen95272025/cursor-bridge-app/internal/bridgeclient"
	"github.com/kingchen95272025/cursor-bridge-app/internal/profiles"
)

// System notifications for finished tasks, for conversations waiting on the
// user (tool approval, AskQuestion) and for Bot mode (Bot automation runs
// done / failed, Bot conversations waiting for an answer / an approval).
//
// The App polls each online machine's notification feed while it is in the
// foreground (notifyLoop); every poll reconciles the machine's pending
// interactions and new finished-run events into stable notifications:
//   - approval / question notifications (including the Bot kinds) are
//     aggregated per device + kind + conversation and disappear once the
//     conversation has nothing pending;
//   - done / failed / bot_done / bot_failed notifications are one-shot events
//     deduped by event id (a Bot event may carry a synthesized botrun:<runId>
//     id, deduped the same way);
//   - a tap opens the device's remote-control page straight at the
//     conversation (?shell=1&conversation=<id>), also on a cold start.
//
// The remote-control page and browsers never use system notifications: the
// only exit is this native engine (showNotification → mygo.NewNotification),
// gated by notificationsAvailable (mygo.NotificationsSupported on Android).
const (
	notifyPollInterval = 8 * time.Second
	notifyPollTimeout  = 15 * time.Second
	notifyConcurrency  = 4
	notifySeenCap      = 200

	notifyIDPrefix = "cbn"
	testNotifyID   = "test-notification"
)

// notifyTarget is what a notification tap opens: the device and, when the
// notification belongs to a conversation, that conversation.
type notifyTarget struct {
	machineID      string
	conversationID string
}

// pendingNote tracks one aggregated approval / question notification of a
// conversation. clicked suppresses showing it again after the user opened it
// (Android auto-cancels the tapped notification) until the source changes.
type pendingNote struct {
	id      string
	content string
	clicked bool
}

// shownNote is one notification currently tracked for closing later (type
// switched off, machine removed); kind + conv drive the grouping.
type shownNote struct {
	kind NotifyKind
	conv string
}

// machineNotify is one machine's notification state in memory. Nothing here
// is persisted: a restarted app starts with a fresh cursor (it does not
// replay history) while pending interactions still show up from the
// baseline poll.
type machineNotify struct {
	cursor      string
	pending     map[string]*pendingNote // key: kind|conversation
	shown       map[string]shownNote    // notification id -> tracked notification
	seen        map[string]struct{}     // event ids already handled
	seenOrder   []string
	retryAfter  time.Time
	unsupported bool

	// Live activity notification (live.go).
	live            liveState
	liveUnsupported bool // the bridge does not send the active field
}

// notifyAction is one system-notification call the reconciler decided on.
type notifyAction struct {
	ID             string
	Close          bool
	Kind           NotifyKind
	ConversationID string
	Title          string
	Body           string
}

// notifySink lets tests replace the system notification calls. Production
// leaves it nil: showNotification then goes through Mygo and the system.
type notifySink interface {
	Show(id, title, body string) error
	Close(id string)
}

// ---------- notification ids and click targets ----------

func notifyNotificationID(machineID string, kind NotifyKind, conversationID, key string) string {
	return strings.Join([]string{notifyIDPrefix, machineID, string(kind), conversationID, key}, "|")
}

// notifyEventNotificationID derives the id of a finished-run notification:
// the trailing key is a short hash of the event id so the tag stays short and
// only uses id-safe characters.
func notifyEventNotificationID(machineID string, kind NotifyKind, conversationID, eventID string) string {
	sum := sha1.Sum([]byte(eventID))
	return notifyNotificationID(machineID, kind, conversationID, "e"+hex.EncodeToString(sum[:6]))
}

// parseNotifyNotificationID splits a notification id back into its click
// target. ok is false for anything this app did not create. The live
// activity notification (cbn|<machine>|live|<conv>|live) is special-cased:
// its conversation part is "-" when several tasks run, which opens the
// device page instead of a conversation.
func parseNotifyNotificationID(id string) (target notifyTarget, kind NotifyKind, ok bool) {
	parts := strings.Split(id, "|")
	if len(parts) != 5 || parts[0] != notifyIDPrefix {
		return notifyTarget{}, "", false
	}
	machineID, kindText, conversationID := parts[1], parts[2], parts[3]
	if machineID == "" || strings.ContainsAny(machineID, "|") {
		return notifyTarget{}, "", false
	}
	if kindText == string(NotifyLive) {
		if conversationID == liveDeviceConv {
			return notifyTarget{machineID: machineID}, NotifyLive, true
		}
		if !bridgeclient.ValidConversationID(conversationID) {
			return notifyTarget{}, "", false
		}
		return notifyTarget{machineID: machineID, conversationID: conversationID}, NotifyLive, true
	}
	k := NotifyKind(kindText)
	if !validNotifyKind(k) || !bridgeclient.ValidConversationID(conversationID) {
		return notifyTarget{}, "", false
	}
	return notifyTarget{machineID: machineID, conversationID: conversationID}, k, true
}

// HandleNotificationClick is registered with mygo.App.OnNotificationClick
// before mygo.App.Run (main.go): a tap may be what launched the app, so it
// can arrive before Start has built the windows.
func (a *App) HandleNotificationClick(id string) {
	target, kind, ok := parseNotifyNotificationID(id)
	if !ok {
		return
	}
	a.markNotificationClicked(target.machineID, target.conversationID, kind)
	if !a.started.Load() {
		a.pendingNotifyOpen.Store(target)
		return
	}
	a.openMachineTarget(target.machineID, target.conversationID)
}

// markNotificationClicked remembers that the user opened a pending approval /
// question notification, so the next poll does not show it again while the
// same pending item is still waiting.
func (a *App) markNotificationClicked(machineID, conversationID string, kind NotifyKind) {
	a.notifyMu.Lock()
	defer a.notifyMu.Unlock()
	st := a.notifyStates[machineID]
	if st == nil {
		return
	}
	if note := st.pending[pendingGroupKey(kind, conversationID)]; note != nil {
		note.clicked = true
	}
}

// openPendingNotification opens the device of a notification tap that
// cold-started the app, now that Start has run.
func (a *App) openPendingNotification() {
	v := a.pendingNotifyOpen.Load()
	if v == nil {
		return
	}
	target, _ := v.(notifyTarget)
	if target.machineID == "" {
		return
	}
	a.pendingNotifyOpen.Store(notifyTarget{})
	a.openMachineTarget(target.machineID, target.conversationID)
}

// ---------- formatting ----------

// clipLine flattens whitespace and shortens s to at most cap runes, ending
// with an ellipsis.
func clipLine(s string, cap int) string {
	s = strings.Join(strings.Fields(s), " ")
	if cap <= 0 || s == "" {
		return ""
	}
	r := []rune(s)
	if len(r) <= cap {
		return s
	}
	if cap == 1 {
		return "…"
	}
	return string(r[:cap-1]) + "…"
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if s := strings.TrimSpace(v); s != "" {
			return s
		}
	}
	return ""
}

func notifyDeviceLabel(name string) string {
	if s := clipLine(name, 24); s != "" {
		return s
	}
	return "设备"
}

func notifySessionLabel(title string) string {
	label := clipLine(title, 28)
	if label == "" {
		label = "会话"
	}
	return "“" + label + "”"
}

// notifyItemsBotName returns the Bot name of a pending group: the first
// non-empty BotName among its items (empty for an ordinary conversation).
func notifyItemsBotName(items []bridgeclient.NotifyPending) string {
	for _, it := range items {
		if name := strings.TrimSpace(it.BotName); name != "" {
			return name
		}
	}
	return ""
}

// notifySessionTitle prefixes a Bot item's conversation title with the Bot
// name ("botName · title"); when one side is empty the other is used and when
// both are empty the result is empty (notifySessionLabel then falls back to
// the generic “会话”).
func notifySessionTitle(botName, title string) string {
	bot := strings.TrimSpace(botName)
	conv := strings.TrimSpace(title)
	switch {
	case bot != "" && conv != "":
		return bot + " · " + conv
	case bot != "":
		return bot
	default:
		return conv
	}
}

func notifyOperationLabel(op string) string {
	switch strings.ToLower(strings.TrimSpace(op)) {
	case "delete":
		return "删除文件"
	case "write":
		return "写入文件"
	case "read":
		return "读取文件"
	case "shell":
		return "执行命令"
	case "mcp":
		return "调用 MCP 工具"
	}
	return ""
}

func notifyApprovalDetail(p bridgeclient.NotifyPending) string {
	prefix := ""
	if p.Subagent {
		prefix = "（子代理）"
	}
	label := notifyOperationLabel(p.Operation)
	target := clipLine(firstNonEmpty(p.Path, p.Command, p.ToolTitle, p.ToolName), 60)
	switch {
	case label == "" && target == "":
		return prefix + "请求确认操作"
	case label == "":
		return prefix + "请求操作：" + target
	case target == "":
		return prefix + "请求" + label
	default:
		return prefix + "请求" + label + "：" + target
	}
}

func notifyQuestionDetail(p bridgeclient.NotifyPending) string {
	prefix := ""
	if p.Subagent {
		prefix = "（子代理）"
	}
	detail := clipLine(firstNonEmpty(p.Question, p.Title), 60)
	if detail == "" {
		return prefix + "等待你的回答"
	}
	return prefix + "：" + detail
}

func notifyCountSuffix(n int, unit string) string {
	if n <= 1 {
		return ""
	}
	return fmt.Sprintf("（等 %d %s）", n, unit)
}

// notifyPendingContent is the title and body of an aggregated approval /
// question notification (device + kind + conversation). Bot pending groups
// (bot_ask / bot_approval) use the Bot wording and a "botName · title" session
// label; the Bot name comes from the items so the signature stays unchanged.
func notifyPendingContent(deviceName, conversationTitle string, kind NotifyKind, items []bridgeclient.NotifyPending) (title, body string) {
	device := notifyDeviceLabel(deviceName)
	session := notifySessionLabel(notifySessionTitle(notifyItemsBotName(items), conversationTitle))
	var detail, suffix string
	switch kind {
	case NotifyApproval, NotifyBotApproval:
		title = device + " · 等待工具授权"
		if kind == NotifyBotApproval {
			title = device + " · Bot 等待工具授权"
		}
		if len(items) > 0 {
			detail = notifyApprovalDetail(items[0])
		} else {
			detail = "请求确认操作"
		}
		suffix = notifyCountSuffix(len(items), "项")
	case NotifyQuestion, NotifyBotAsk:
		title = device + " · 等待你的回答"
		if kind == NotifyBotAsk {
			title = device + " · Bot 等待你的回答"
		}
		if len(items) > 0 {
			detail = notifyQuestionDetail(items[0])
		} else {
			detail = "等待你的回答"
		}
		// Count the questions themselves: one AskQuestion with several
		// questions, or several pending AskQuestion interactions.
		total := 0
		for _, it := range items {
			n := it.QuestionCount
			if n < 1 {
				n = 1
			}
			total += n
		}
		suffix = notifyCountSuffix(total, "问")
	default:
		title = device + " · 等待处理"
	}
	body = session + detail + suffix
	return clipLine(title, 48), clipLine(body, 180)
}

// notifyEventContent is the title and body of a finished-run notification.
// Bot events (bot_done / bot_failed) use the Bot wording and a
// "botName · title" session label; an ordinary done / failed run of a Bot
// conversation (manual turn) keeps its kind but also gets the Bot name.
// bot_done appends the automation name when the bridge reports one.
func notifyEventContent(deviceName string, ev bridgeclient.NotifyEvent, kind NotifyKind) (title, body string) {
	device := notifyDeviceLabel(deviceName)
	session := notifySessionLabel(notifySessionTitle(ev.BotName, ev.Title))
	switch kind {
	case NotifyDone:
		title = device + " · 任务完成"
		body = session + "已完成"
	case NotifyFailed:
		title = device + " · 任务失败"
		body = session + "执行失败"
		if failure := clipLine(ev.Failure, 80); failure != "" {
			body += "：" + failure
		}
	case NotifyBotDone:
		title = device + " · Bot 自动任务完成"
		body = session + "已完成"
		if auto := clipLine(ev.AutomationName, 60); auto != "" {
			body += "（" + auto + "）"
		}
	case NotifyBotFailed:
		title = device + " · Bot 自动任务失败"
		body = session + "执行失败"
		if failure := clipLine(ev.Failure, 80); failure != "" {
			body += "：" + failure
		}
	default:
		return "", ""
	}
	return clipLine(title, 48), clipLine(body, 180)
}

func notifyKindLabel(kind NotifyKind) string {
	switch kind {
	case NotifyDone:
		return "任务完成"
	case NotifyFailed:
		return "任务失败"
	case NotifyApproval:
		return "工具授权"
	case NotifyQuestion:
		return "等待回答"
	case NotifyBotDone:
		return "Bot 自动任务完成"
	case NotifyBotFailed:
		return "Bot 自动任务失败"
	case NotifyBotAsk:
		return "Bot 等待你的回答"
	case NotifyBotApproval:
		return "Bot 等待工具授权"
	case NotifyLive:
		return "实况通知"
	}
	return ""
}

// notifyTestBody lists the enabled kinds for the settings page test
// notification; empty when every kind is off.
func notifyTestBody(prefs NotifyPrefs) string {
	labels := make([]string, 0, len(notifyKinds))
	for _, kind := range notifyKinds {
		if prefs.enabled(kind) {
			labels = append(labels, notifyKindLabel(kind))
		}
	}
	if len(labels) == 0 {
		return ""
	}
	return "已开启：" + strings.Join(labels, "、") + "。有对应事件时会这样提醒你；点击通知可直达会话。"
}

// ---------- reconciliation (pure apart from mutating st) ----------

func pendingGroupKey(kind NotifyKind, conversationID string) string {
	return string(kind) + "|" + conversationID
}

func recordSeenEvent(st *machineNotify, id string) {
	st.seen[id] = struct{}{}
	st.seenOrder = append(st.seenOrder, id)
	if len(st.seenOrder) <= notifySeenCap {
		return
	}
	drop := len(st.seenOrder) - notifySeenCap
	for _, old := range st.seenOrder[:drop] {
		delete(st.seen, old)
	}
	rest := make([]string, notifySeenCap)
	copy(rest, st.seenOrder[drop:])
	st.seenOrder = rest
}

// pruneShown keeps the tracked-notification map bounded by dropping the
// oldest one-shot entries while keeping every currently pending one.
func pruneShown(st *machineNotify) {
	if len(st.shown) <= notifySeenCap {
		return
	}
	pendingIDs := make(map[string]struct{}, len(st.pending))
	for _, p := range st.pending {
		pendingIDs[p.id] = struct{}{}
	}
	for id := range st.shown {
		if len(st.shown) <= notifySeenCap {
			break
		}
		if _, keep := pendingIDs[id]; keep {
			continue
		}
		delete(st.shown, id)
	}
}

type pendingGroup struct {
	kind  NotifyKind
	conv  string
	title string
	items []bridgeclient.NotifyPending
}

// reconcileMachineNotify folds one feed poll into the machine's state and
// returns the notification actions it implies.
//
// Pending interactions are grouped per kind + conversation (one notification
// each): a new group shows, changed content re-shows the same id, and a group
// that disappeared (or whose kind is switched off) closes. Finished-run
// events are deduped by event id and shown once when their kind is enabled.
func reconcileMachineNotify(st *machineNotify, machineID, deviceName string, feed bridgeclient.NotifyFeed, prefs NotifyPrefs) []notifyAction {
	if st.pending == nil {
		st.pending = map[string]*pendingNote{}
	}
	if st.shown == nil {
		st.shown = map[string]shownNote{}
	}
	if st.seen == nil {
		st.seen = map[string]struct{}{}
	}
	actions := make([]notifyAction, 0)

	// 1. Pending interactions, grouped per kind + conversation.
	groups := make(map[string]*pendingGroup)
	order := make([]string, 0)
	for _, p := range feed.Pending {
		var kind NotifyKind
		bot := p.BotID != ""
		switch p.Kind {
		case "exec_approval":
			kind = NotifyApproval
			if bot {
				kind = NotifyBotApproval
			}
		case "ask_question":
			kind = NotifyQuestion
			if bot {
				kind = NotifyBotAsk
			}
		default:
			continue
		}
		if p.InteractionID == "" || !bridgeclient.ValidConversationID(p.ConversationID) {
			continue
		}
		key := pendingGroupKey(kind, p.ConversationID)
		g := groups[key]
		if g == nil {
			g = &pendingGroup{kind: kind, conv: p.ConversationID, title: p.ConversationTitle}
			groups[key] = g
			order = append(order, key)
		}
		if g.title == "" {
			g.title = p.ConversationTitle
		}
		g.items = append(g.items, p)
	}
	active := make(map[string]struct{}, len(order))
	for _, key := range order {
		g := groups[key]
		if !prefs.enabled(g.kind) {
			continue // the stale loop below closes it and forgets the state
		}
		id := notifyNotificationID(machineID, g.kind, g.conv, "p")
		title, body := notifyPendingContent(deviceName, g.title, g.kind, g.items)
		content := title + "\x00" + body
		prev := st.pending[key]
		if prev != nil && prev.id != id {
			actions = append(actions, notifyAction{ID: prev.id, Close: true})
			delete(st.shown, prev.id)
			prev = nil
		}
		if prev == nil {
			st.pending[key] = &pendingNote{id: id, content: content}
			st.shown[id] = shownNote{kind: g.kind, conv: g.conv}
			active[key] = struct{}{}
			actions = append(actions, notifyAction{ID: id, Kind: g.kind, ConversationID: g.conv, Title: title, Body: body})
			continue
		}
		active[key] = struct{}{}
		if prev.content == content {
			continue // unchanged (also after the user opened it): stay quiet
		}
		prev.content = content
		prev.clicked = false
		actions = append(actions, notifyAction{ID: id, Kind: g.kind, ConversationID: g.conv, Title: title, Body: body})
	}
	for key, note := range st.pending {
		if _, ok := active[key]; ok {
			continue
		}
		actions = append(actions, notifyAction{ID: note.id, Close: true})
		delete(st.pending, key)
		delete(st.shown, note.id)
	}

	// 2. New finished-run events, deduped by event id.
	for _, ev := range feed.Events {
		if ev.ID == "" || ev.RunID == "" || !bridgeclient.ValidConversationID(ev.ConversationID) {
			continue
		}
		var kind NotifyKind
		switch ev.Type {
		case "done":
			kind = NotifyDone
		case "failed":
			kind = NotifyFailed
		case "bot_done":
			kind = NotifyBotDone
		case "bot_failed":
			kind = NotifyBotFailed
		default:
			continue // cancelled / unknown stay silent
		}
		if _, seen := st.seen[ev.ID]; seen {
			continue
		}
		recordSeenEvent(st, ev.ID)
		if !prefs.enabled(kind) {
			continue
		}
		id := notifyEventNotificationID(machineID, kind, ev.ConversationID, ev.ID)
		title, body := notifyEventContent(deviceName, ev, kind)
		st.shown[id] = shownNote{kind: kind, conv: ev.ConversationID}
		pruneShown(st)
		actions = append(actions, notifyAction{ID: id, Kind: kind, ConversationID: ev.ConversationID, Title: title, Body: body})
	}
	return actions
}

// ---------- system notification calls ----------

// showNotification is the only place a system notification is created. The
// web page, the WebView and browsers never call it: system notifications are
// an App-only, native capability.
func (a *App) showNotification(id, title, body string) error {
	if a.notifySink != nil {
		return a.notifySink.Show(id, title, body)
	}
	if !mygo.NotificationsSupported() {
		return errors.New("当前环境不支持系统通知")
	}
	return mygo.NewNotification(mygo.NotificationOptions{ID: id, Title: title, Body: body}).Show()
}

func (a *App) closeNotification(id string) {
	if a.notifySink != nil {
		a.notifySink.Close(id)
		return
	}
	if !mygo.NotificationsSupported() {
		return
	}
	mygo.NewNotification(mygo.NotificationOptions{ID: id}).Close()
}

// notificationsAvailable reports whether this runtime can show system
// notifications at all (App on a platform Mygo supports; a test sink counts).
func (a *App) notificationsAvailable() bool {
	if a.notifySink != nil {
		return true
	}
	return a.notifyCapable
}

func (a *App) setNotifyIssue(msg string) {
	a.notifyMu.Lock()
	changed := a.notifyIssue != msg
	a.notifyIssue = msg
	a.notifyMu.Unlock()
	if !changed {
		return
	}
	a.mu.Lock()
	home := a.home
	a.mu.Unlock()
	if home != nil {
		home.Update(func() {})
	}
}

// notifyIssueText is the last notification delivery problem (such as a denied
// system permission), shown as a hint in the settings page; empty when the
// last delivery worked.
func (a *App) notifyIssueText() string {
	a.notifyMu.Lock()
	defer a.notifyMu.Unlock()
	return a.notifyIssue
}

func (a *App) executeNotifyActions(actions []notifyAction) {
	for _, act := range actions {
		if act.Close {
			a.closeNotification(act.ID)
			continue
		}
		if err := a.showNotification(act.ID, act.Title, act.Body); err != nil {
			a.setNotifyIssue("通知发送失败：" + err.Error())
			continue
		}
		a.setNotifyIssue("")
	}
}

// ---------- polling ----------

// notifyPollEvery is the poll period: 5s while the live activity
// notification is on (its progress has to feel live), the default 8s
// otherwise.
func (a *App) notifyPollEvery() time.Duration {
	if a.notifyPrefsSnapshot().Live {
		return notifyLivePollInterval
	}
	return notifyPollInterval
}

// notifyLoop polls the notification feeds of the online machines while the
// app is in the foreground, or in the background while background keep-alive
// is on (Power.OnSuspend sets suspended; OnResume polls right away so events
// that happened in the background are delivered then when keep-alive is off).
func (a *App) notifyLoop() {
	t := time.NewTimer(a.notifyPollEvery())
	defer t.Stop()
	for {
		select {
		case <-a.stopCh:
			return
		case <-t.C:
			if !a.notifyPollBlocked() {
				a.startNotifyPoll()
			}
			t.Reset(a.notifyPollEvery())
		}
	}
}

// startNotifyPoll runs one notification poll in the background (no-op while
// one is running, the app is suspended without keep-alive, notifications are
// unavailable or every kind — including the live notification — is switched
// off).
func (a *App) startNotifyPoll() {
	if a.notifyPollBlocked() || !a.notificationsAvailable() || !a.notifyPrefsSnapshot().pollWanted() {
		return
	}
	a.notifyMu.Lock()
	if a.notifyPolling {
		a.notifyMu.Unlock()
		return
	}
	a.notifyPolling = true
	a.notifyMu.Unlock()
	go func() {
		a.pollAllNotifications()
		a.notifyMu.Lock()
		a.notifyPolling = false
		a.notifyMu.Unlock()
	}()
}

func (a *App) pollAllNotifications() {
	a.mu.Lock()
	repo := a.repo
	a.mu.Unlock()
	if repo == nil || !a.notifyPrefsSnapshot().pollWanted() {
		return
	}
	machines := repo.List()
	sem := make(chan struct{}, notifyConcurrency)
	var wg sync.WaitGroup
	for _, m := range machines {
		if a.notifyPollBlocked() {
			break
		}
		a.mu.Lock()
		rt := a.runtimes[m.ID]
		var client *bridgeclient.Client
		online := false
		if rt != nil {
			client = rt.client
			online = rt.status == profiles.StatusOnline
		}
		a.mu.Unlock()
		if client == nil || !online {
			continue
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(m profiles.Machine, client *bridgeclient.Client) {
			defer wg.Done()
			defer func() { <-sem }()
			a.pollNotifyMachine(m, client)
		}(m, client)
	}
	wg.Wait()
}

// pollNotifyMachine fetches one machine's feed, reconciles it into
// notifications (the switchable event kinds and the live activity
// notification) and updates the device row's waiting count. Failures stay
// quiet: 404 (an older bridge without the feed) marks the machine
// unsupported, 429 backs off, everything else retries on the next tick.
func (a *App) pollNotifyMachine(m profiles.Machine, client *bridgeclient.Client) {
	now := time.Now()
	a.notifyMu.Lock()
	st := a.ensureNotifyStateLocked(m.ID)
	if st.unsupported || now.Before(st.retryAfter) {
		a.notifyMu.Unlock()
		return
	}
	since := st.cursor
	a.notifyMu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), notifyPollTimeout)
	defer cancel()
	feed, err := client.Notifications(ctx, since)
	if err != nil {
		a.noteNotifyPollError(m.ID, err, now)
		return
	}
	prefs := a.notifyPrefsSnapshot()
	// The live notification's dismiss check needs the ids the notification
	// shade still shows; when the query fails the check is skipped this round.
	var shownIDs map[string]bool
	if prefs.Live && a.liveNotifySupported() {
		if ids, err := a.liveSinkOrNative().Active(ctx); err == nil {
			shownIDs = make(map[string]bool, len(ids))
			for _, id := range ids {
				shownIDs[id] = true
			}
		}
	}
	a.notifyMu.Lock()
	st = a.ensureNotifyStateLocked(m.ID)
	actions := reconcileMachineNotify(st, m.ID, m.DisplayName(), feed, prefs)
	liveActions := reconcileMachineLive(st, m.ID, m.DisplayName(), feed, prefs, shownIDs)
	st.liveUnsupported = !feed.ActiveSupported
	if feed.Cursor != "" {
		st.cursor = feed.Cursor
	}
	st.retryAfter = time.Time{}
	a.notifyMu.Unlock()

	a.executeNotifyActions(actions)
	a.executeLiveActions(liveActions)
	a.setMachineWaiting(m.ID, feedPendingConversations(feed.Pending))
}

func (a *App) noteNotifyPollError(machineID string, err error, now time.Time) {
	var ae *bridgeclient.APIError
	switch {
	case errors.As(err, &ae) && ae.Status == http.StatusNotFound:
		// An older bridge without the feed endpoint: stay quiet.
		a.notifyMu.Lock()
		st := a.ensureNotifyStateLocked(machineID)
		st.unsupported = true
		a.notifyMu.Unlock()
	case errors.As(err, &ae) && ae.Status == http.StatusTooManyRequests:
		secs := ae.RetryAfter
		if secs < 15 {
			secs = 15
		}
		a.notifyMu.Lock()
		st := a.ensureNotifyStateLocked(machineID)
		st.retryAfter = now.Add(time.Duration(secs) * time.Second)
		a.notifyMu.Unlock()
	}
}

// feedPendingConversations counts the distinct conversations with something
// waiting for the user (approval or question) — the device row's waiting
// count (the same counting as the live notification's waiting hint).
func feedPendingConversations(items []bridgeclient.NotifyPending) int {
	return pendingWaitInfo(items).conversations
}

// setMachineWaiting updates the device row's waiting count from the feed's
// pending interactions (the old per-conversation /live probe is gone).
func (a *App) setMachineWaiting(machineID string, waiting int) {
	a.mu.Lock()
	rt := a.runtimes[machineID]
	changed := false
	if rt != nil && rt.waiting != waiting {
		rt.waiting = waiting
		changed = true
	}
	home := a.home
	a.mu.Unlock()
	if changed && home != nil {
		home.Update(func() {})
	}
}

// ---------- settings changes / cleanup ----------

// setNotifyPref flips one notification kind from the settings page: the
// switch is saved, a kind turned off closes its shown notifications, and when
// the first kind turns on after all were off (polling had stopped) the
// cursors reset so old events do not pop up.
func (a *App) setNotifyPref(kind NotifyKind, on bool) {
	if a.notifyPrefs == nil {
		return
	}
	before := a.notifyPrefs.snapshot()
	changed, err := a.notifyPrefs.set(kind, on)
	if err != nil {
		a.flash("保存通知设置失败：" + err.Error())
	}
	if !changed {
		return
	}
	after := a.notifyPrefs.snapshot()
	if !on {
		a.closeNotificationsOfKind(kind)
	}
	if !before.anyEnabled() && after.anyEnabled() {
		a.resetNotifyCursors()
		a.startNotifyPoll()
	}
	a.mu.Lock()
	home := a.home
	a.mu.Unlock()
	if home != nil {
		home.Update(func() {})
	}
}

// closeNotificationsOfKind closes the shown notifications of one kind and
// forgets their pending state, so re-enabling the kind shows what is still
// pending again.
func (a *App) closeNotificationsOfKind(kind NotifyKind) {
	a.notifyMu.Lock()
	var ids []string
	for _, st := range a.notifyStates {
		for id, note := range st.shown {
			if note.kind != kind {
				continue
			}
			ids = append(ids, id)
			delete(st.shown, id)
		}
		for key := range st.pending {
			if strings.HasPrefix(key, string(kind)+"|") {
				delete(st.pending, key)
			}
		}
	}
	a.notifyMu.Unlock()
	for _, id := range ids {
		a.closeNotification(id)
	}
}

func (a *App) resetNotifyCursors() {
	a.notifyMu.Lock()
	for _, st := range a.notifyStates {
		st.cursor = ""
	}
	a.notifyMu.Unlock()
}

// dropNotifyState closes every notification of a removed machine (or one
// whose credentials were cleared) and forgets its state.
func (a *App) dropNotifyState(machineID string) {
	a.notifyMu.Lock()
	st := a.notifyStates[machineID]
	var ids []string
	liveID := ""
	if st != nil {
		for id := range st.shown {
			ids = append(ids, id)
		}
		if st.live.shown {
			liveID = st.live.id
		}
		delete(a.notifyStates, machineID)
	}
	a.notifyMu.Unlock()
	for _, id := range ids {
		a.closeNotification(id)
	}
	a.closeLiveNotification(liveID)
}

// dropAllNotifyStates is dropNotifyState for every machine (credentials
// cleared).
func (a *App) dropAllNotifyStates() {
	a.notifyMu.Lock()
	var ids []string
	var liveIDs []string
	for _, st := range a.notifyStates {
		for id := range st.shown {
			ids = append(ids, id)
		}
		if st.live.shown && st.live.id != "" {
			liveIDs = append(liveIDs, st.live.id)
		}
	}
	a.notifyStates = map[string]*machineNotify{}
	a.notifyMu.Unlock()
	for _, id := range ids {
		a.closeNotification(id)
	}
	for _, id := range liveIDs {
		a.closeLiveNotification(id)
	}
}

// ensureNotifyStateLocked returns (creating if needed) a machine's state.
// Caller holds a.notifyMu.
func (a *App) ensureNotifyStateLocked(machineID string) *machineNotify {
	if a.notifyStates == nil {
		a.notifyStates = map[string]*machineNotify{}
	}
	st := a.notifyStates[machineID]
	if st == nil {
		st = &machineNotify{
			pending: map[string]*pendingNote{},
			shown:   map[string]shownNote{},
			seen:    map[string]struct{}{},
		}
		a.notifyStates[machineID] = st
	}
	if st.pending == nil {
		st.pending = map[string]*pendingNote{}
	}
	if st.shown == nil {
		st.shown = map[string]shownNote{}
	}
	if st.seen == nil {
		st.seen = map[string]struct{}{}
	}
	return st
}

// ---------- settings page helpers ----------

// notifyPrefsSnapshot returns the current switches (defaults when the store
// has not been initialised, such as in UI tests).
func (a *App) notifyPrefsSnapshot() NotifyPrefs {
	if a.notifyPrefs == nil {
		return defaultNotifyPrefs()
	}
	return a.notifyPrefs.snapshot()
}

// sendTestNotification posts a sample notification from the settings page;
// on Android 13+ the first one asks for the system's notification permission.
func (a *App) sendTestNotification() {
	if !a.notificationsAvailable() {
		a.flash("当前环境不支持系统通知")
		return
	}
	body := notifyTestBody(a.notifyPrefsSnapshot())
	if body == "" {
		a.flash("请先开启至少一种通知类型")
		return
	}
	if err := a.showNotification(testNotifyID, "Cursor Bridge 通知测试", body); err != nil {
		a.setNotifyIssue("通知发送失败：" + err.Error())
		a.flash("通知发送失败：" + err.Error())
		return
	}
	a.setNotifyIssue("")
	a.flash("已发送测试通知")
}
