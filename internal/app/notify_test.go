package app

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/kingchen95272025/cursor-bridge-app/internal/bridgeclient"
	"github.com/kingchen95272025/cursor-bridge-app/internal/profiles"
)

type shownCall struct {
	id, title, body string
}

type fakeNotifySink struct {
	mu     sync.Mutex
	shown  []shownCall
	closed []string
	fail   error
}

func (f *fakeNotifySink) Show(id, title, body string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.fail != nil {
		return f.fail
	}
	f.shown = append(f.shown, shownCall{id: id, title: title, body: body})
	return nil
}

func (f *fakeNotifySink) Close(id string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = append(f.closed, id)
}

func pendingFeed(items ...bridgeclient.NotifyPending) bridgeclient.NotifyFeed {
	return bridgeclient.NotifyFeed{Cursor: "10", Pending: items}
}

func TestNotifyPendingContent(t *testing.T) {
	title, body := notifyPendingContent("书房电脑", "修复登录页样式问题", NotifyApproval, []bridgeclient.NotifyPending{{
		Kind: "exec_approval", Operation: "shell", Command: "npm run build\n--verbose",
	}})
	if title != "书房电脑 · 等待工具授权" {
		t.Errorf("title = %q", title)
	}
	if body != "“修复登录页样式问题”请求执行命令：npm run build --verbose" {
		t.Errorf("body = %q", body)
	}

	_, sub := notifyPendingContent("书房电脑", "修复登录页样式问题", NotifyApproval, []bridgeclient.NotifyPending{{
		Kind: "exec_approval", Operation: "write", Path: "/Users/demo/a.js", Subagent: true,
	}})
	if sub != "“修复登录页样式问题”（子代理）请求写入文件：/Users/demo/a.js" {
		t.Errorf("subagent body = %q", sub)
	}

	// Unknown operation falls back to a plain wording, then to the generic one.
	_, plain := notifyPendingContent("设备", "会话", NotifyApproval, []bridgeclient.NotifyPending{{Operation: "", ToolName: "tool-x"}})
	if plain != "“会话”请求操作：tool-x" {
		t.Errorf("plain body = %q", plain)
	}
	_, generic := notifyPendingContent("设备", "会话", NotifyApproval, []bridgeclient.NotifyPending{{}})
	if generic != "“会话”请求确认操作" {
		t.Errorf("generic body = %q", generic)
	}

	// Two approvals in one conversation are aggregated.
	_, two := notifyPendingContent("设备", "会话", NotifyApproval, []bridgeclient.NotifyPending{
		{Operation: "write", Path: "/a.js"},
		{Operation: "delete", Path: "/b.js"},
	})
	if two != "“会话”请求写入文件：/a.js（等 2 项）" {
		t.Errorf("aggregated body = %q", two)
	}

	// Long titles and targets are clipped with an ellipsis.
	_, clipped := notifyPendingContent("设备", strings.Repeat("长", 40), NotifyApproval, []bridgeclient.NotifyPending{{
		Operation: "shell", Command: strings.Repeat("x", 100),
	}})
	if !strings.Contains(clipped, "…") || len([]rune(clipped)) > 180 {
		t.Errorf("clipped body = %q", clipped)
	}

	qt, qb := notifyPendingContent("书房电脑", "重构配置加载", NotifyQuestion, []bridgeclient.NotifyPending{{
		Kind: "ask_question", Question: "要使用哪种方案？", QuestionCount: 2,
	}})
	if qt != "书房电脑 · 等待你的回答" {
		t.Errorf("question title = %q", qt)
	}
	if qb != "“重构配置加载”：要使用哪种方案？（等 2 问）" {
		t.Errorf("question body = %q", qb)
	}
	// Two pending questions with one question each also count as two.
	_, qb2 := notifyPendingContent("设备", "会话", NotifyQuestion, []bridgeclient.NotifyPending{
		{Question: "第一个问题", QuestionCount: 1},
		{Question: "第二个问题", QuestionCount: 1},
	})
	if qb2 != "“会话”：第一个问题（等 2 问）" {
		t.Errorf("question aggregate body = %q", qb2)
	}
	// Empty message falls back to title or a generic wording.
	_, qb3 := notifyPendingContent("设备", "会话", NotifyQuestion, []bridgeclient.NotifyPending{{Title: "方案确认"}})
	if qb3 != "“会话”：方案确认" {
		t.Errorf("question title fallback = %q", qb3)
	}
	_, qb4 := notifyPendingContent("设备", "", NotifyQuestion, nil)
	if qb4 != "“会话”等待你的回答" {
		t.Errorf("question generic = %q", qb4)
	}
}

func TestNotifyEventContent(t *testing.T) {
	title, body := notifyEventContent("书房电脑", bridgeclient.NotifyEvent{Title: "修复登录页样式问题"}, NotifyDone)
	if title != "书房电脑 · 任务完成" || body != "“修复登录页样式问题”已完成" {
		t.Errorf("done = %q / %q", title, body)
	}
	title, body = notifyEventContent("书房电脑", bridgeclient.NotifyEvent{Title: "失败任务", Failure: "gateway: HTTP 401"}, NotifyFailed)
	if title != "书房电脑 · 任务失败" || body != "“失败任务”执行失败：gateway: HTTP 401" {
		t.Errorf("failed = %q / %q", title, body)
	}
	_, body = notifyEventContent("书房电脑", bridgeclient.NotifyEvent{Title: "失败任务"}, NotifyFailed)
	if body != "“失败任务”执行失败" {
		t.Errorf("failed without reason = %q", body)
	}
	_, body = notifyEventContent("", bridgeclient.NotifyEvent{}, NotifyDone)
	if body != "“会话”已完成" {
		t.Errorf("empty fallback = %q", body)
	}
	// Long failure reason is clipped.
	_, body = notifyEventContent("设备", bridgeclient.NotifyEvent{Title: "会话", Failure: strings.Repeat("错", 120)}, NotifyFailed)
	if !strings.Contains(body, "…") || len([]rune(body)) > 180 {
		t.Errorf("clipped failure = %q", body)
	}
}

func TestNotifyBotPendingContent(t *testing.T) {
	// Bot tool approval: Bot wording, Bot name prefix, aggregation suffix.
	title, body := notifyPendingContent("书房电脑", "Home Chat", NotifyBotApproval, []bridgeclient.NotifyPending{{
		Kind: "exec_approval", BotID: "b1", BotName: "issue 值班", Operation: "shell", Command: "npm run build",
	}})
	if title != "书房电脑 · Bot 等待工具授权" {
		t.Errorf("bot approval title = %q", title)
	}
	if body != "“issue 值班 · Home Chat”请求执行命令：npm run build" {
		t.Errorf("bot approval body = %q", body)
	}
	// Several pending items aggregate under the same id; the Bot name comes
	// from the first item that carries one.
	_, two := notifyPendingContent("书房电脑", "Home Chat", NotifyBotApproval, []bridgeclient.NotifyPending{
		{Kind: "exec_approval", BotID: "b1", Operation: "write", Path: "/a.js"},
		{Kind: "exec_approval", BotID: "b1", BotName: "issue 值班", Operation: "delete", Path: "/b.js"},
	})
	if two != "“issue 值班 · Home Chat”请求写入文件：/a.js（等 2 项）" {
		t.Errorf("bot approval aggregate = %q", two)
	}

	// Bot question: question wording plus the accumulated question count.
	qt, qb := notifyPendingContent("书房电脑", "Home Chat", NotifyBotAsk, []bridgeclient.NotifyPending{{
		Kind: "ask_question", BotID: "b1", BotName: "issue 值班", Question: "要使用哪种方案？", QuestionCount: 2,
	}})
	if qt != "书房电脑 · Bot 等待你的回答" {
		t.Errorf("bot question title = %q", qt)
	}
	if qb != "“issue 值班 · Home Chat”：要使用哪种方案？（等 2 问）" {
		t.Errorf("bot question body = %q", qb)
	}
	_, qb2 := notifyPendingContent("书房电脑", "Home Chat", NotifyBotAsk, []bridgeclient.NotifyPending{
		{Kind: "ask_question", BotID: "b1", BotName: "issue 值班", Question: "第一个问题", QuestionCount: 1},
		{Kind: "ask_question", BotID: "b1", BotName: "issue 值班", Question: "第二个问题", QuestionCount: 1},
	})
	if qb2 != "“issue 值班 · Home Chat”：第一个问题（等 2 问）" {
		t.Errorf("bot question aggregate = %q", qb2)
	}

	// A Bot pending item without a Bot name (older bridge / missing registry
	// entry) keeps the plain conversation label.
	_, noName := notifyPendingContent("书房电脑", "Home Chat", NotifyBotAsk, []bridgeclient.NotifyPending{{
		Kind: "ask_question", BotID: "b1", Question: "继续吗？", QuestionCount: 1,
	}})
	if noName != "“Home Chat”：继续吗？" {
		t.Errorf("bot without name = %q", noName)
	}
	// Without a conversation title the Bot name alone labels the session.
	_, botOnly := notifyPendingContent("书房电脑", "", NotifyBotAsk, []bridgeclient.NotifyPending{{
		Kind: "ask_question", BotID: "b1", BotName: "issue 值班", Question: "继续吗？",
	}})
	if botOnly != "“issue 值班”：继续吗？" {
		t.Errorf("bot without title = %q", botOnly)
	}
	// The ordinary kinds keep their wording even when a Bot name is present.
	gt, gb := notifyPendingContent("书房电脑", "Home Chat", NotifyApproval, []bridgeclient.NotifyPending{{
		Operation: "shell", Command: "npm test",
	}})
	if gt != "书房电脑 · 等待工具授权" || gb != "“Home Chat”请求执行命令：npm test" {
		t.Errorf("generic approval = %q / %q", gt, gb)
	}
}

func TestNotifyBotEventContent(t *testing.T) {
	// Bot automation done: Bot wording, Bot name prefix; the automation name
	// is attached when the bridge reports one.
	ev := bridgeclient.NotifyEvent{Title: "Home Chat", BotID: "b1", BotName: "issue 值班"}
	title, body := notifyEventContent("书房电脑", ev, NotifyBotDone)
	if title != "书房电脑 · Bot 自动任务完成" || body != "“issue 值班 · Home Chat”已完成" {
		t.Errorf("bot done = %q / %q", title, body)
	}
	ev.AutomationName = "Issue 巡检"
	_, body = notifyEventContent("书房电脑", ev, NotifyBotDone)
	if body != "“issue 值班 · Home Chat”已完成（Issue 巡检）" {
		t.Errorf("bot done with automation = %q", body)
	}

	// Bot automation failed: the failure reason is appended after "执行失败".
	failed := bridgeclient.NotifyEvent{Title: "Home Chat", BotID: "b1", BotName: "issue 值班", AutomationName: "Issue 巡检", Failure: "gateway: HTTP 401"}
	title, body = notifyEventContent("书房电脑", failed, NotifyBotFailed)
	if title != "书房电脑 · Bot 自动任务失败" {
		t.Errorf("bot failed title = %q", title)
	}
	if body != "“issue 值班 · Home Chat”执行失败：gateway: HTTP 401" {
		t.Errorf("bot failed body = %q", body)
	}
	_, body = notifyEventContent("书房电脑", bridgeclient.NotifyEvent{Title: "Home Chat", BotName: "issue 值班"}, NotifyBotFailed)
	if body != "“issue 值班 · Home Chat”执行失败" {
		t.Errorf("bot failed without reason = %q", body)
	}
	// Long failure reasons are clipped for Bot failures too.
	_, body = notifyEventContent("设备", bridgeclient.NotifyEvent{Title: "会话", BotName: "Bot", Failure: strings.Repeat("错", 120)}, NotifyBotFailed)
	if !strings.Contains(body, "…") || len([]rune(body)) > 180 {
		t.Errorf("clipped bot failure = %q", body)
	}

	// A manual Bot conversation turn keeps the ordinary done / failed kind but
	// still carries the Bot name prefix (e2e §5.11).
	_, body = notifyEventContent("书房电脑", bridgeclient.NotifyEvent{Title: "Home Chat", BotID: "b1", BotName: "issue 值班"}, NotifyDone)
	if body != "“issue 值班 · Home Chat”已完成" {
		t.Errorf("manual bot done body = %q", body)
	}
	title, body = notifyEventContent("书房电脑", bridgeclient.NotifyEvent{Title: "Home Chat", BotID: "b1", BotName: "issue 值班", Failure: "boom"}, NotifyFailed)
	if title != "书房电脑 · 任务失败" || body != "“issue 值班 · Home Chat”执行失败：boom" {
		t.Errorf("manual bot failed = %q / %q", title, body)
	}
	// Without a conversation title the Bot name labels the session; without
	// any Bot name the ordinary label is used.
	_, body = notifyEventContent("书房电脑", bridgeclient.NotifyEvent{BotName: "issue 值班"}, NotifyBotDone)
	if body != "“issue 值班”已完成" {
		t.Errorf("bot done bot-only = %q", body)
	}
	_, body = notifyEventContent("书房电脑", bridgeclient.NotifyEvent{Title: "Home Chat", BotID: "b1"}, NotifyBotDone)
	if body != "“Home Chat”已完成" {
		t.Errorf("bot done without name = %q", body)
	}
}

func TestNotificationIDRoundTrip(t *testing.T) {
	id := notifyNotificationID("m1", NotifyApproval, "conv-1:a", "p")
	if id != "cbn|m1|approval|conv-1:a|p" {
		t.Fatalf("id = %q", id)
	}
	target, kind, ok := parseNotifyNotificationID(id)
	if !ok || target.machineID != "m1" || target.conversationID != "conv-1:a" || kind != NotifyApproval {
		t.Fatalf("parse = %+v %q %v", target, kind, ok)
	}
	evID := notifyEventNotificationID("m1", NotifyDone, "conv-1", "run-1:completed")
	if !strings.HasPrefix(evID, "cbn|m1|done|conv-1|e") {
		t.Fatalf("event id = %q", evID)
	}
	if evID != notifyEventNotificationID("m1", NotifyDone, "conv-1", "run-1:completed") {
		t.Error("event id must be deterministic")
	}
	if evID == notifyEventNotificationID("m1", NotifyDone, "conv-1", "run-2:completed") {
		t.Error("different events must get different ids")
	}
	if target, kind, ok := parseNotifyNotificationID(evID); !ok || target.conversationID != "conv-1" || kind != NotifyDone {
		t.Errorf("parse event id = %+v %q %v", target, kind, ok)
	}
	// Bot kinds share the id shape and parse back to their own kind (pending
	// ids and hashed event ids, including a synthesized botrun:<runId> id).
	for _, kind := range []NotifyKind{NotifyBotDone, NotifyBotFailed, NotifyBotAsk, NotifyBotApproval} {
		pendingID := notifyNotificationID("m1", kind, "conv-bot", "p")
		if target, got, ok := parseNotifyNotificationID(pendingID); !ok || got != kind || target.conversationID != "conv-bot" {
			t.Errorf("parse bot pending id %q = %+v %q %v", pendingID, target, got, ok)
		}
		synthID := notifyEventNotificationID("m1", kind, "conv-bot", "botrun:r-1")
		if !strings.HasPrefix(synthID, "cbn|m1|"+string(kind)+"|conv-bot|e") {
			t.Errorf("bot synthetic event id = %q", synthID)
		}
		if synthID != notifyEventNotificationID("m1", kind, "conv-bot", "botrun:r-1") {
			t.Errorf("bot event id must be deterministic: %q", synthID)
		}
		if target, got, ok := parseNotifyNotificationID(synthID); !ok || got != kind || target.conversationID != "conv-bot" {
			t.Errorf("parse bot event id %q = %+v %q %v", synthID, target, got, ok)
		}
	}
	for _, bad := range []string{
		"",
		"test-notification",
		"waiting-m1",
		"cbn|m1|approval|conv-1",
		"cbn||approval|conv-1|p",
		"cbn|m1|approval|bad id|p",
		"cbn|m1|nope|conv-1|p",
		"cbn|m1|approval|conv-1|p|extra",
	} {
		if _, _, ok := parseNotifyNotificationID(bad); ok {
			t.Errorf("parse(%q) should fail", bad)
		}
	}
}

func TestReconcilePendingLifecycle(t *testing.T) {
	st := &machineNotify{}
	prefs := defaultNotifyPrefs()
	feed := pendingFeed(bridgeclient.NotifyPending{
		InteractionID: "i-1", Kind: "exec_approval", ConversationID: "conv-1",
		ConversationTitle: "修复登录", Operation: "shell", Command: "npm test",
	})

	// New pending interaction: one notification with the stable id.
	actions := reconcileMachineNotify(st, "m1", "书房电脑", feed, prefs)
	if len(actions) != 1 || actions[0].Close {
		t.Fatalf("new pending actions = %+v", actions)
	}
	if actions[0].ID != "cbn|m1|approval|conv-1|p" || actions[0].Kind != NotifyApproval || actions[0].ConversationID != "conv-1" {
		t.Fatalf("new pending action = %+v", actions[0])
	}
	if actions[0].Title != "书房电脑 · 等待工具授权" || actions[0].Body != "“修复登录”请求执行命令：npm test" {
		t.Fatalf("new pending content = %q / %q", actions[0].Title, actions[0].Body)
	}

	// The same pending item again: quiet.
	if got := reconcileMachineNotify(st, "m1", "书房电脑", feed, prefs); len(got) != 0 {
		t.Fatalf("unchanged pending actions = %+v", got)
	}

	// A second approval in the same conversation: same id, updated content.
	feed.Pending = append(feed.Pending, bridgeclient.NotifyPending{
		InteractionID: "i-2", Kind: "exec_approval", ConversationID: "conv-1",
		ConversationTitle: "修复登录", Operation: "write", Path: "/a.js",
	})
	actions = reconcileMachineNotify(st, "m1", "书房电脑", feed, prefs)
	if len(actions) != 1 || actions[0].Close || actions[0].ID != "cbn|m1|approval|conv-1|p" {
		t.Fatalf("updated pending actions = %+v", actions)
	}
	if !strings.Contains(actions[0].Body, "（等 2 项）") {
		t.Fatalf("updated pending body = %q", actions[0].Body)
	}

	// The user opened the notification: unchanged content stays quiet.
	st.pending["approval|conv-1"].clicked = true
	if got := reconcileMachineNotify(st, "m1", "书房电脑", feed, prefs); len(got) != 0 {
		t.Fatalf("clicked pending actions = %+v", got)
	}

	// Content changes after the click: shows again and clears the suppression.
	feed.Pending = feed.Pending[:1]
	actions = reconcileMachineNotify(st, "m1", "书房电脑", feed, prefs)
	if len(actions) != 1 || actions[0].Close || st.pending["approval|conv-1"].clicked {
		t.Fatalf("changed-after-click actions = %+v clicked=%v", actions, st.pending["approval|conv-1"].clicked)
	}

	// Resolved: the notification closes and the state is forgotten.
	st.pending["approval|conv-1"].clicked = true
	feed.Pending = nil
	actions = reconcileMachineNotify(st, "m1", "书房电脑", feed, prefs)
	if len(actions) != 1 || !actions[0].Close || actions[0].ID != "cbn|m1|approval|conv-1|p" {
		t.Fatalf("resolved actions = %+v", actions)
	}
	if _, ok := st.pending["approval|conv-1"]; ok {
		t.Error("pending state should be forgotten after resolve")
	}
	if _, ok := st.shown["cbn|m1|approval|conv-1|p"]; ok {
		t.Error("shown state should be forgotten after resolve")
	}

	// A fresh interaction after resolve shows again.
	feed.Pending = []bridgeclient.NotifyPending{{
		InteractionID: "i-3", Kind: "exec_approval", ConversationID: "conv-1", ConversationTitle: "修复登录", Operation: "read", Path: "/b.js",
	}}
	actions = reconcileMachineNotify(st, "m1", "书房电脑", feed, prefs)
	if len(actions) != 1 || actions[0].Close {
		t.Fatalf("re-incident actions = %+v", actions)
	}
}

func TestReconcilePendingKindSwitch(t *testing.T) {
	st := &machineNotify{}
	prefs := defaultNotifyPrefs()
	feed := pendingFeed(
		bridgeclient.NotifyPending{InteractionID: "q-1", Kind: "ask_question", ConversationID: "conv-2", ConversationTitle: "重构", Question: "选哪个？", QuestionCount: 1},
	)
	if actions := reconcileMachineNotify(st, "m1", "书房电脑", feed, prefs); len(actions) != 1 || actions[0].Kind != NotifyQuestion {
		t.Fatalf("initial question actions = %+v", actions)
	}
	off := prefs
	off.Question = false
	actions := reconcileMachineNotify(st, "m1", "书房电脑", feed, off)
	if len(actions) != 1 || !actions[0].Close || actions[0].ID != "cbn|m1|question|conv-2|p" {
		t.Fatalf("disabled kind actions = %+v", actions)
	}
	// Re-enabling shows what is still pending again.
	actions = reconcileMachineNotify(st, "m1", "书房电脑", feed, prefs)
	if len(actions) != 1 || actions[0].Close || actions[0].Kind != NotifyQuestion {
		t.Fatalf("re-enabled actions = %+v", actions)
	}
	// Approval kind switched off is never shown.
	approvalFeed := pendingFeed(bridgeclient.NotifyPending{InteractionID: "a-1", Kind: "exec_approval", ConversationID: "conv-1", Operation: "shell"})
	noApproval := prefs
	noApproval.Approval = false
	if got := reconcileMachineNotify(&machineNotify{}, "m1", "书房电脑", approvalFeed, noApproval); len(got) != 0 {
		t.Fatalf("disabled approval should not show: %+v", got)
	}
}

func TestReconcileEvents(t *testing.T) {
	st := &machineNotify{}
	prefs := defaultNotifyPrefs()
	feed := bridgeclient.NotifyFeed{Events: []bridgeclient.NotifyEvent{
		{ID: "run-1:completed", Type: "done", RunID: "run-1", ConversationID: "conv-1", Title: "会话一"},
		{ID: "run-2:failed", Type: "failed", RunID: "run-2", ConversationID: "conv-2", Title: "会话二", Failure: "boom"},
		{ID: "run-3:cancelled", Type: "cancelled", RunID: "run-3", ConversationID: "conv-3"},
		{ID: "run-4:completed", Type: "done", RunID: "run-4", ConversationID: "bad id"},
	}}
	actions := reconcileMachineNotify(st, "m1", "书房电脑", feed, prefs)
	if len(actions) != 2 {
		t.Fatalf("events actions = %+v", actions)
	}
	if actions[0].Kind != NotifyDone || actions[0].ConversationID != "conv-1" || actions[0].Title != "书房电脑 · 任务完成" {
		t.Fatalf("done action = %+v", actions[0])
	}
	if !strings.HasPrefix(actions[0].ID, "cbn|m1|done|conv-1|e") {
		t.Errorf("done id = %q", actions[0].ID)
	}
	if actions[1].Kind != NotifyFailed || !strings.Contains(actions[1].Body, "执行失败：boom") {
		t.Fatalf("failed action = %+v", actions[1])
	}

	// Overlapping window replays the same ids: deduped.
	if got := reconcileMachineNotify(st, "m1", "书房电脑", feed, prefs); len(got) != 0 {
		t.Fatalf("replayed events actions = %+v", got)
	}

	// A disabled kind records the event as seen so enabling it later does not
	// replay old events.
	st2 := &machineNotify{}
	noFailed := prefs
	noFailed.Failed = false
	failedFeed := bridgeclient.NotifyFeed{Events: []bridgeclient.NotifyEvent{
		{ID: "run-9:failed", Type: "failed", RunID: "run-9", ConversationID: "conv-9", Title: "失败会话"},
	}}
	if got := reconcileMachineNotify(st2, "m1", "书房电脑", failedFeed, noFailed); len(got) != 0 {
		t.Fatalf("disabled failed should stay quiet: %+v", got)
	}
	if got := reconcileMachineNotify(st2, "m1", "书房电脑", failedFeed, prefs); len(got) != 0 {
		t.Fatalf("disabled event should stay seen after re-enable: %+v", got)
	}
	if _, ok := st2.seen["run-9:failed"]; !ok {
		t.Error("disabled event should still be recorded as seen")
	}
}

func TestReconcileBotPendingLifecycle(t *testing.T) {
	st := &machineNotify{}
	prefs := defaultNotifyPrefs()
	feed := pendingFeed(
		bridgeclient.NotifyPending{
			InteractionID: "ba-1", Kind: "exec_approval", ConversationID: "conv-bot", ConversationTitle: "Home Chat",
			BotID: "b1", BotName: "issue 值班", Operation: "shell", Command: "npm test",
		},
		bridgeclient.NotifyPending{
			InteractionID: "bq-1", Kind: "ask_question", ConversationID: "conv-bot", ConversationTitle: "Home Chat",
			BotID: "b1", BotName: "issue 值班", Question: "要使用哪种方案？", QuestionCount: 1,
		},
	)
	actions := reconcileMachineNotify(st, "m1", "书房电脑", feed, prefs)
	if len(actions) != 2 {
		t.Fatalf("bot pending actions = %+v", actions)
	}
	if actions[0].ID != "cbn|m1|bot_approval|conv-bot|p" || actions[0].Kind != NotifyBotApproval || actions[0].ConversationID != "conv-bot" {
		t.Fatalf("bot approval action = %+v", actions[0])
	}
	if actions[0].Title != "书房电脑 · Bot 等待工具授权" || actions[0].Body != "“issue 值班 · Home Chat”请求执行命令：npm test" {
		t.Fatalf("bot approval content = %q / %q", actions[0].Title, actions[0].Body)
	}
	if actions[1].ID != "cbn|m1|bot_ask|conv-bot|p" || actions[1].Kind != NotifyBotAsk || actions[1].ConversationID != "conv-bot" {
		t.Fatalf("bot question action = %+v", actions[1])
	}
	if actions[1].Title != "书房电脑 · Bot 等待你的回答" || actions[1].Body != "“issue 值班 · Home Chat”：要使用哪种方案？" {
		t.Fatalf("bot question content = %q / %q", actions[1].Title, actions[1].Body)
	}

	// Pending items without a BotID keep the ordinary approval / question kinds
	// and wording (no Bot classification, no Bot prefix).
	generic := reconcileMachineNotify(&machineNotify{}, "m1", "书房电脑", pendingFeed(
		bridgeclient.NotifyPending{InteractionID: "oa-1", Kind: "exec_approval", ConversationID: "conv-plain", ConversationTitle: "普通会话", Operation: "shell"},
		bridgeclient.NotifyPending{InteractionID: "oq-1", Kind: "ask_question", ConversationID: "conv-plain", ConversationTitle: "普通会话", Question: "继续吗？"},
	), prefs)
	if len(generic) != 2 || generic[0].Kind != NotifyApproval || generic[1].Kind != NotifyQuestion {
		t.Fatalf("generic pending actions = %+v", generic)
	}
	for _, act := range generic {
		if strings.Contains(act.Title, "Bot") || strings.Contains(act.Body, "·") {
			t.Fatalf("generic pending must keep its wording: %+v", act)
		}
	}

	// The same pending items again: quiet. Resolved: both close and forget.
	if got := reconcileMachineNotify(st, "m1", "书房电脑", feed, prefs); len(got) != 0 {
		t.Fatalf("unchanged bot pending actions = %+v", got)
	}
	feed.Pending = nil
	actions = reconcileMachineNotify(st, "m1", "书房电脑", feed, prefs)
	if len(actions) != 2 {
		t.Fatalf("resolved bot pending actions = %+v", actions)
	}
	closedIDs := map[string]bool{}
	for _, act := range actions {
		if !act.Close {
			t.Fatalf("resolved bot pending should only close: %+v", act)
		}
		closedIDs[act.ID] = true
	}
	if !closedIDs["cbn|m1|bot_approval|conv-bot|p"] || !closedIDs["cbn|m1|bot_ask|conv-bot|p"] {
		t.Fatalf("resolved bot pending closed = %v", closedIDs)
	}

	// A Bot kind switched off never shows and closes a shown notification.
	askFeed := pendingFeed(bridgeclient.NotifyPending{
		InteractionID: "bq-2", Kind: "ask_question", ConversationID: "conv-bot2", ConversationTitle: "Home Chat",
		BotID: "b1", BotName: "issue 值班", Question: "继续吗？",
	})
	off := prefs
	off.BotAsk = false
	if got := reconcileMachineNotify(&machineNotify{}, "m1", "书房电脑", askFeed, off); len(got) != 0 {
		t.Fatalf("disabled bot ask should stay quiet: %+v", got)
	}
	st2 := &machineNotify{}
	if got := reconcileMachineNotify(st2, "m1", "书房电脑", askFeed, prefs); len(got) != 1 || got[0].Kind != NotifyBotAsk {
		t.Fatalf("enabled bot ask actions = %+v", got)
	}
	closeActions := reconcileMachineNotify(st2, "m1", "书房电脑", askFeed, off)
	if len(closeActions) != 1 || !closeActions[0].Close || closeActions[0].ID != "cbn|m1|bot_ask|conv-bot2|p" {
		t.Fatalf("disabled bot ask close actions = %+v", closeActions)
	}
}

func TestReconcileBotEvents(t *testing.T) {
	st := &machineNotify{}
	prefs := defaultNotifyPrefs()
	feed := bridgeclient.NotifyFeed{Events: []bridgeclient.NotifyEvent{
		{ID: "botrun:r-1", Type: "bot_done", RunID: "r-1", ConversationID: "conv-bot", Title: "Home Chat", BotID: "b1", BotName: "issue 值班", AutomationName: "Issue 巡检"},
		{ID: "run-2:failed", Type: "bot_failed", RunID: "r-2", ConversationID: "conv-bot", Title: "Home Chat", BotID: "b1", BotName: "issue 值班", Failure: "gateway: HTTP 401"},
		{ID: "run-3:completed", Type: "done", RunID: "run-3", ConversationID: "conv-bot", Title: "Home Chat", BotID: "b1", BotName: "issue 值班"},
		{ID: "run-4:skipped", Type: "bot_skipped", RunID: "run-4", ConversationID: "conv-bot", Title: "Home Chat", BotID: "b1", BotName: "issue 值班"},
		{ID: "botrun:r-5", Type: "bot_done", RunID: "r-5", ConversationID: "bad id", Title: "Home Chat", BotName: "issue 值班"},
		{ID: "", Type: "bot_failed", RunID: "r-6", ConversationID: "conv-bot"},
	}}
	actions := reconcileMachineNotify(st, "m1", "书房电脑", feed, prefs)
	if len(actions) != 3 {
		t.Fatalf("bot events actions = %+v", actions)
	}
	if actions[0].Kind != NotifyBotDone || actions[0].ConversationID != "conv-bot" {
		t.Fatalf("bot done action = %+v", actions[0])
	}
	if actions[0].Title != "书房电脑 · Bot 自动任务完成" || actions[0].Body != "“issue 值班 · Home Chat”已完成（Issue 巡检）" {
		t.Fatalf("bot done content = %q / %q", actions[0].Title, actions[0].Body)
	}
	if !strings.HasPrefix(actions[0].ID, "cbn|m1|bot_done|conv-bot|e") {
		t.Errorf("bot done id = %q", actions[0].ID)
	}
	if actions[1].Kind != NotifyBotFailed || actions[1].Title != "书房电脑 · Bot 自动任务失败" || actions[1].Body != "“issue 值班 · Home Chat”执行失败：gateway: HTTP 401" {
		t.Fatalf("bot failed action = %+v", actions[1])
	}
	if !strings.HasPrefix(actions[1].ID, "cbn|m1|bot_failed|conv-bot|e") {
		t.Errorf("bot failed id = %q", actions[1].ID)
	}
	// A manual Bot conversation turn stays the ordinary done kind, with the
	// Bot name in the body.
	if actions[2].Kind != NotifyDone || actions[2].Title != "书房电脑 · 任务完成" || actions[2].Body != "“issue 值班 · Home Chat”已完成" {
		t.Fatalf("manual bot done action = %+v", actions[2])
	}

	// The overlapping replay window resends the same ids (synthesized
	// botrun:<runId> included): deduped.
	if got := reconcileMachineNotify(st, "m1", "书房电脑", feed, prefs); len(got) != 0 {
		t.Fatalf("replayed bot events actions = %+v", got)
	}

	// A disabled Bot kind records the event as seen so enabling it later does
	// not replay old events.
	st2 := &machineNotify{}
	noBot := prefs
	noBot.BotDone = false
	noBot.BotFailed = false
	botFeed := bridgeclient.NotifyFeed{Events: []bridgeclient.NotifyEvent{
		{ID: "botrun:r-9", Type: "bot_done", RunID: "r-9", ConversationID: "conv-bot", Title: "Home Chat", BotID: "b1", BotName: "issue 值班"},
		{ID: "run-10:failed", Type: "bot_failed", RunID: "r-10", ConversationID: "conv-bot", Title: "Home Chat", BotID: "b1", BotName: "issue 值班", Failure: "超时"},
	}}
	if got := reconcileMachineNotify(st2, "m1", "书房电脑", botFeed, noBot); len(got) != 0 {
		t.Fatalf("disabled bot kinds should stay quiet: %+v", got)
	}
	if got := reconcileMachineNotify(st2, "m1", "书房电脑", botFeed, prefs); len(got) != 0 {
		t.Fatalf("disabled bot events should stay seen after re-enable: %+v", got)
	}
	if _, ok := st2.seen["botrun:r-9"]; !ok {
		t.Error("disabled bot event should still be recorded as seen")
	}
}

func TestNotifyPrefsStore(t *testing.T) {
	dir := t.TempDir()
	s := newNotifyPrefsStore(dir)
	if p := s.snapshot(); !p.Done || !p.Failed || !p.Approval || !p.Question ||
		!p.BotDone || !p.BotFailed || !p.BotAsk || !p.BotApproval {
		t.Fatalf("defaults = %+v", p)
	}
	changed, err := s.set(NotifyApproval, false)
	if err != nil || !changed {
		t.Fatalf("set approval off: changed=%v err=%v", changed, err)
	}
	if s.snapshot().Approval {
		t.Error("approval should be off")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "notifications.json"))
	if err != nil {
		t.Fatalf("read prefs file: %v", err)
	}
	if !strings.Contains(string(raw), `"approval": false`) || !strings.Contains(string(raw), `"done": true`) {
		t.Fatalf("prefs file = %s", raw)
	}
	// saveLocked writes every kind, the four Bot kinds included: a missing key
	// would load as the default (on) and lose the switch after a restart.
	var payload notifyPrefsFilePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		t.Fatalf("prefs file json: %v", err)
	}
	if len(payload.Types) != len(notifyKinds) {
		t.Fatalf("prefs file types = %v, want all %d kinds", payload.Types, len(notifyKinds))
	}
	for _, kind := range notifyKinds {
		if _, ok := payload.Types[string(kind)]; !ok {
			t.Errorf("prefs file missing kind %q in %v", kind, payload.Types)
		}
	}
	if payload.Types[string(NotifyBotDone)] != true || payload.Types[string(NotifyBotFailed)] != true ||
		payload.Types[string(NotifyBotAsk)] != true || payload.Types[string(NotifyBotApproval)] != true {
		t.Fatalf("bot kinds should be saved on: %v", payload.Types)
	}
	// Turning a Bot kind off is saved and survives a reload.
	if changed, err := s.set(NotifyBotFailed, false); err != nil || !changed {
		t.Fatalf("set bot failed off: changed=%v err=%v", changed, err)
	}
	// Reload keeps the saved switches.
	s2 := newNotifyPrefsStore(dir)
	if p := s2.snapshot(); p.Approval || p.BotFailed || !p.Done || !p.Question || !p.Failed ||
		!p.BotDone || !p.BotAsk || !p.BotApproval {
		t.Fatalf("reloaded = %+v", p)
	}
	if changed, err := s2.set(NotifyApproval, false); err != nil || changed {
		t.Fatalf("same value should not report a change: changed=%v err=%v", changed, err)
	}
	if changed, err := s2.set(NotifyBotFailed, false); err != nil || changed {
		t.Fatalf("same bot value should not report a change: changed=%v err=%v", changed, err)
	}
	if _, err := s2.set(NotifyKind("bogus"), false); err == nil {
		t.Error("an unknown notify kind should be rejected")
	}
	// A corrupt file falls back to the defaults without failing.
	if err := os.WriteFile(filepath.Join(dir, "notifications.json"), []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p := newNotifyPrefsStore(dir).snapshot(); !p.anyEnabled() || !p.Approval || !p.BotAsk || !p.BotApproval {
		t.Fatalf("corrupt file fallback = %+v", p)
	}
	// A partial file keeps the missing kinds on (an older file has no Bot keys).
	if err := os.WriteFile(filepath.Join(dir, "notifications.json"), []byte(`{"version":1,"types":{"done":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	p := newNotifyPrefsStore(dir).snapshot()
	if p.Done || !p.Failed || !p.Approval || !p.Question ||
		!p.BotDone || !p.BotFailed || !p.BotAsk || !p.BotApproval {
		t.Fatalf("partial file = %+v", p)
	}
	// A file with some Bot keys keeps the values it has and defaults the rest on.
	if err := os.WriteFile(filepath.Join(dir, "notifications.json"), []byte(`{"version":1,"types":{"bot_ask":false,"bot_approval":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	p = newNotifyPrefsStore(dir).snapshot()
	if p.BotAsk || p.BotApproval || !p.BotDone || !p.BotFailed || !p.Done || !p.Failed || !p.Approval || !p.Question {
		t.Fatalf("partial bot file = %+v", p)
	}
	// nil store behaves like the defaults (UI tests build the App without Start).
	var nilStore *notifyPrefsStore
	if !nilStore.snapshot().anyEnabled() {
		t.Error("nil store should default to all enabled")
	}
	// validNotifyKind covers the four Bot kinds (and still rejects live);
	// enabled / set / anyEnabled include them.
	for _, kind := range append(append([]NotifyKind(nil), notifyKinds...), NotifyLive) {
		if got, want := validNotifyKind(kind), kind != NotifyLive; got != want {
			t.Errorf("validNotifyKind(%q) = %v, want %v", kind, got, want)
		}
	}
	prefs := defaultNotifyPrefs()
	for _, kind := range []NotifyKind{NotifyBotDone, NotifyBotFailed, NotifyBotAsk, NotifyBotApproval} {
		if !prefs.enabled(kind) {
			t.Errorf("default enabled(%q) = false", kind)
		}
		if !prefs.set(kind, false) || prefs.enabled(kind) {
			t.Errorf("set(%q, false) did not update", kind)
		}
	}
	if !prefs.anyEnabled() {
		t.Error("ordinary kinds still on: anyEnabled should stay true")
	}
	botOnly := NotifyPrefs{BotApproval: true}
	if !botOnly.anyEnabled() || !botOnly.enabled(NotifyBotApproval) || botOnly.enabled(NotifyApproval) {
		t.Errorf("bot-only prefs = %+v", botOnly)
	}
	if (NotifyPrefs{}).anyEnabled() {
		t.Error("zero prefs: anyEnabled should be false")
	}
}

func TestHandleNotificationClick(t *testing.T) {
	a := New()
	// Notifications this app did not create are ignored.
	a.HandleNotificationClick("something-else")
	a.HandleNotificationClick("test-notification")
	if a.pendingNotifyOpen.Load() != nil {
		t.Fatal("unrelated ids should be ignored")
	}
	// Before Start: kept until the windows exist, including the conversation.
	id := notifyNotificationID("m1", NotifyQuestion, "conv-1", "p")
	a.HandleNotificationClick(id)
	target, ok := a.pendingNotifyOpen.Load().(notifyTarget)
	if !ok || target.machineID != "m1" || target.conversationID != "conv-1" {
		t.Fatalf("pending target = %#v", a.pendingNotifyOpen.Load())
	}
	// Clicking marks the matching pending notification as opened.
	a.notifyMu.Lock()
	a.notifyStates = map[string]*machineNotify{}
	st := a.ensureNotifyStateLocked("m1")
	st.pending["question|conv-1"] = &pendingNote{id: id, content: "x"}
	a.notifyMu.Unlock()
	a.HandleNotificationClick(id)
	a.notifyMu.Lock()
	clicked := st.pending["question|conv-1"].clicked
	a.notifyMu.Unlock()
	if !clicked {
		t.Error("click should mark the pending notification opened")
	}
	// Start later consumes the pending target (no repo → openMachineTarget is a no-op).
	a.openPendingNotification()
	if v := a.pendingNotifyOpen.Load(); v != (notifyTarget{}) {
		t.Fatalf("pending target after Start = %#v", v)
	}
}

func TestFeedPendingConversations(t *testing.T) {
	items := []bridgeclient.NotifyPending{
		{InteractionID: "i1", Kind: "exec_approval", ConversationID: "conv-1"},
		{InteractionID: "i2", Kind: "ask_question", ConversationID: "conv-1"},
		{InteractionID: "i3", Kind: "exec_approval", ConversationID: "conv-2"},
		{InteractionID: "i4", Kind: "other", ConversationID: "conv-3"},
		{InteractionID: "i5", Kind: "exec_approval", ConversationID: "bad id"},
		{InteractionID: "i6", Kind: "ask_question", ConversationID: ""},
	}
	if got := feedPendingConversations(items); got != 2 {
		t.Fatalf("feedPendingConversations = %d, want 2", got)
	}
	if got := feedPendingConversations(nil); got != 0 {
		t.Fatalf("empty = %d", got)
	}
}

func TestSetMachineWaiting(t *testing.T) {
	a := &App{runtimes: map[string]*runtimeMachine{"m1": {}}}
	a.setMachineWaiting("m1", 2)
	if rt := a.runtimes["m1"]; rt.waiting != 2 {
		t.Fatalf("waiting = %d", rt.waiting)
	}
	a.setMachineWaiting("missing", 5)
	a.setMachineWaiting("m1", 0)
	if rt := a.runtimes["m1"]; rt.waiting != 0 {
		t.Fatalf("waiting after clear = %d", rt.waiting)
	}
}

func TestSetNotifyPrefClosesKindAndResetsCursor(t *testing.T) {
	store := newNotifyPrefsStore(t.TempDir())
	a := New()
	a.notifyPrefs = store
	a.notifyCapable = true
	sink := &fakeNotifySink{}
	a.notifySink = sink
	a.notifyStates = map[string]*machineNotify{}
	st := a.ensureNotifyStateLocked("m1")
	st.cursor = "123"
	approvalID := notifyNotificationID("m1", NotifyApproval, "conv-1", "p")
	questionID := notifyNotificationID("m1", NotifyQuestion, "conv-2", "p")
	doneID := notifyNotificationID("m1", NotifyDone, "conv-1", "e1")
	st.pending["approval|conv-1"] = &pendingNote{id: approvalID, content: "a"}
	st.shown[approvalID] = shownNote{kind: NotifyApproval, conv: "conv-1"}
	st.pending["question|conv-2"] = &pendingNote{id: questionID, content: "q"}
	st.shown[questionID] = shownNote{kind: NotifyQuestion, conv: "conv-2"}
	st.shown[doneID] = shownNote{kind: NotifyDone, conv: "conv-1"}

	a.setNotifyPref(NotifyApproval, false)
	sink.mu.Lock()
	closed := append([]string(nil), sink.closed...)
	sink.mu.Unlock()
	if len(closed) != 1 || closed[0] != approvalID {
		t.Fatalf("closed = %v", closed)
	}
	a.notifyMu.Lock()
	_, approvalPending := st.pending["approval|conv-1"]
	_, questionPending := st.pending["question|conv-2"]
	_, approvalShown := st.shown[approvalID]
	_, questionShown := st.shown[questionID]
	_, doneShown := st.shown[doneID]
	a.notifyMu.Unlock()
	if approvalPending || approvalShown {
		t.Error("approval pending/shown should be forgotten when its kind turns off")
	}
	if !questionPending || !questionShown || !doneShown {
		t.Error("other kinds must stay")
	}

	// All off → polling stops; turning one back on resets the cursors so old
	// events are not delivered.
	for _, kind := range notifyKinds {
		a.setNotifyPref(kind, false)
	}
	if store.snapshot().anyEnabled() {
		t.Fatal("all kinds should be off")
	}
	a.notifyMu.Lock()
	st.cursor = "999"
	a.notifyMu.Unlock()
	a.setNotifyPref(NotifyDone, true)
	a.notifyMu.Lock()
	cursor := st.cursor
	a.notifyMu.Unlock()
	if cursor != "" {
		t.Fatalf("cursor after all-off -> on = %q, want reset", cursor)
	}
	// A Bot kind also counts as "something enabled": turning all off again and
	// then re-enabling only a Bot kind resets the cursor too.
	a.setNotifyPref(NotifyDone, false)
	a.notifyMu.Lock()
	st.cursor = "1000"
	a.notifyMu.Unlock()
	a.setNotifyPref(NotifyBotDone, true)
	a.notifyMu.Lock()
	cursor = st.cursor
	a.notifyMu.Unlock()
	if cursor != "" {
		t.Fatalf("cursor after all-off -> Bot kind on = %q, want reset", cursor)
	}
}

func TestSetNotifyPrefClosesBotKind(t *testing.T) {
	dir := t.TempDir()
	store := newNotifyPrefsStore(dir)
	a := New()
	a.notifyPrefs = store
	a.notifyCapable = true
	sink := &fakeNotifySink{}
	a.notifySink = sink
	a.notifyStates = map[string]*machineNotify{}
	st := a.ensureNotifyStateLocked("m1")
	askID := notifyNotificationID("m1", NotifyBotAsk, "conv-bot", "p")
	doneID := notifyEventNotificationID("m1", NotifyBotDone, "conv-bot", "botrun:r-1")
	approvalID := notifyNotificationID("m1", NotifyApproval, "conv-plain", "p")
	st.pending["bot_ask|conv-bot"] = &pendingNote{id: askID, content: "q"}
	st.shown[askID] = shownNote{kind: NotifyBotAsk, conv: "conv-bot"}
	st.shown[doneID] = shownNote{kind: NotifyBotDone, conv: "conv-bot"}
	st.shown[approvalID] = shownNote{kind: NotifyApproval, conv: "conv-plain"}

	// Turning the Bot answer kind off closes only its own notification and
	// forgets its pending state.
	a.setNotifyPref(NotifyBotAsk, false)
	sink.mu.Lock()
	closed := append([]string(nil), sink.closed...)
	sink.mu.Unlock()
	if len(closed) != 1 || closed[0] != askID {
		t.Fatalf("closed = %v", closed)
	}
	a.notifyMu.Lock()
	_, askPending := st.pending["bot_ask|conv-bot"]
	_, askShown := st.shown[askID]
	_, doneShown := st.shown[doneID]
	_, approvalShown := st.shown[approvalID]
	a.notifyMu.Unlock()
	if askPending || askShown {
		t.Error("bot ask pending/shown should be forgotten when its kind turns off")
	}
	if !doneShown || !approvalShown {
		t.Error("other kinds must stay")
	}
	// Turning the Bot done kind off closes its event notification (hashed
	// botrun:<runId> id included).
	a.setNotifyPref(NotifyBotDone, false)
	sink.mu.Lock()
	closed = append([]string(nil), sink.closed...)
	sink.mu.Unlock()
	if len(closed) != 2 || closed[1] != doneID {
		t.Fatalf("closed = %v", closed)
	}

	// The Bot switches are written to notifications.json (all 8 keys) and
	// survive a reload; the ordinary kinds stay on.
	raw, err := os.ReadFile(filepath.Join(dir, "notifications.json"))
	if err != nil {
		t.Fatalf("read prefs file: %v", err)
	}
	if !strings.Contains(string(raw), `"bot_ask": false`) || !strings.Contains(string(raw), `"bot_done": false`) ||
		!strings.Contains(string(raw), `"bot_failed": true`) || !strings.Contains(string(raw), `"bot_approval": true`) {
		t.Fatalf("prefs file = %s", raw)
	}
	reloaded := newNotifyPrefsStore(dir).snapshot()
	if reloaded.BotAsk || reloaded.BotDone || !reloaded.BotFailed || !reloaded.BotApproval {
		t.Fatalf("reloaded bot prefs = %+v", reloaded)
	}
	if !reloaded.Done || !reloaded.Failed || !reloaded.Approval || !reloaded.Question {
		t.Fatalf("ordinary kinds must stay on: %+v", reloaded)
	}
}

func TestDropNotifyStateClosesShown(t *testing.T) {
	a := New()
	a.notifyCapable = true
	sink := &fakeNotifySink{}
	a.notifySink = sink
	a.notifyStates = map[string]*machineNotify{}
	st := a.ensureNotifyStateLocked("m1")
	id1 := notifyNotificationID("m1", NotifyDone, "conv-1", "e1")
	id2 := notifyNotificationID("m1", NotifyQuestion, "conv-2", "p")
	st.shown[id1] = shownNote{kind: NotifyDone, conv: "conv-1"}
	st.shown[id2] = shownNote{kind: NotifyQuestion, conv: "conv-2"}
	a.dropNotifyState("m1")
	sink.mu.Lock()
	closed := append([]string(nil), sink.closed...)
	sink.mu.Unlock()
	if len(closed) != 2 {
		t.Fatalf("closed = %v", closed)
	}
	a.notifyMu.Lock()
	_, still := a.notifyStates["m1"]
	a.notifyMu.Unlock()
	if still {
		t.Error("machine state should be dropped")
	}
}

func TestSendTestNotification(t *testing.T) {
	store := newNotifyPrefsStore(t.TempDir())
	a := New()
	a.notifyPrefs = store
	a.notifyCapable = true
	sink := &fakeNotifySink{}
	a.notifySink = sink
	a.sendTestNotification()
	sink.mu.Lock()
	if len(sink.shown) != 1 || sink.shown[0].id != testNotifyID {
		t.Fatalf("shown = %+v", sink.shown)
	}
	body := sink.shown[0].body
	sink.mu.Unlock()
	if !strings.Contains(body, "任务完成") || !strings.Contains(body, "工具授权") || !strings.Contains(body, "等待回答") {
		t.Fatalf("test body = %q", body)
	}
	// All eight switchable kinds are listed in settings order (live excluded).
	if !strings.Contains(body, "已开启：任务完成、任务失败、工具授权、等待回答、Bot 自动任务完成、Bot 自动任务失败、Bot 等待你的回答、Bot 等待工具授权。") {
		t.Fatalf("test body missing the eight labels: %q", body)
	}
	if only := notifyTestBody(NotifyPrefs{BotDone: true}); only != "已开启：Bot 自动任务完成。有对应事件时会这样提醒你；点击通知可直达会话。" {
		t.Fatalf("bot-only test body = %q", only)
	}
	// Everything switched off: no notification and a prompt instead.
	for _, kind := range notifyKinds {
		if _, err := store.set(kind, false); err != nil {
			t.Fatal(err)
		}
	}
	a.sendTestNotification()
	sink.mu.Lock()
	count := len(sink.shown)
	sink.mu.Unlock()
	if count != 1 {
		t.Fatalf("shown count with all kinds off = %d", count)
	}
	// A delivery error is recorded for the settings page hint.
	a.notifyPrefs = store
	a.notifyCapable = false
	if _, err := store.set(NotifyDone, true); err != nil {
		t.Fatal(err)
	}
	sink.fail = errors.New("mygo: notifications are not allowed")
	a.sendTestNotification()
	if issue := a.notifyIssueText(); !strings.Contains(issue, "not allowed") {
		t.Fatalf("issue = %q", issue)
	}
}

func TestFinishRefreshKeepsActiveAndETag(t *testing.T) {
	a := &App{runtimes: map[string]*runtimeMachine{"m1": {busy: true}}}
	a.finishRefresh("m1", profiles.StatusOnline, "", 2, "e1", time.Time{})
	rt := a.runtimes["m1"]
	if rt.active != 2 || rt.etag != "e1" || rt.status != profiles.StatusOnline || rt.busy {
		t.Fatalf("runtime = %+v", rt)
	}
	a.finishRefresh("m1", profiles.StatusOnline, "", -1, "", time.Time{})
	if rt.active != 2 || rt.etag != "e1" {
		t.Fatalf("unchanged refresh changed runtime: %+v", rt)
	}
	a.finishRefresh("missing", profiles.StatusOnline, "", 1, "e", time.Time{}) // no panic
}
