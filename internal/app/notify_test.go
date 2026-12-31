package app

import (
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

func TestNotifyPrefsStore(t *testing.T) {
	dir := t.TempDir()
	s := newNotifyPrefsStore(dir)
	if p := s.snapshot(); !p.Done || !p.Failed || !p.Approval || !p.Question {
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
	// Reload keeps the saved switch.
	s2 := newNotifyPrefsStore(dir)
	if s2.snapshot().Approval || !s2.snapshot().Done || !s2.snapshot().Question || !s2.snapshot().Failed {
		t.Fatalf("reloaded = %+v", s2.snapshot())
	}
	if changed, err := s2.set(NotifyApproval, false); err != nil || changed {
		t.Fatalf("same value should not report a change: changed=%v err=%v", changed, err)
	}
	// A corrupt file falls back to the defaults without failing.
	if err := os.WriteFile(filepath.Join(dir, "notifications.json"), []byte("{oops"), 0o600); err != nil {
		t.Fatal(err)
	}
	if p := newNotifyPrefsStore(dir).snapshot(); !p.anyEnabled() || !p.Approval {
		t.Fatalf("corrupt file fallback = %+v", p)
	}
	// A partial file keeps the missing kinds on.
	if err := os.WriteFile(filepath.Join(dir, "notifications.json"), []byte(`{"version":1,"types":{"done":false}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	p := newNotifyPrefsStore(dir).snapshot()
	if p.Done || !p.Failed || !p.Approval || !p.Question {
		t.Fatalf("partial file = %+v", p)
	}
	// nil store behaves like the defaults (UI tests build the App without Start).
	var nilStore *notifyPrefsStore
	if !nilStore.snapshot().anyEnabled() {
		t.Error("nil store should default to all enabled")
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
	a.setNotifyPref(NotifyDone, false)
	a.setNotifyPref(NotifyQuestion, false)
	a.setNotifyPref(NotifyFailed, false)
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
