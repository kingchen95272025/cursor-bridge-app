package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/kingchen95272025/cursor-bridge-app/internal/app/livenotify"
	"github.com/kingchen95272025/cursor-bridge-app/internal/bridgeclient"
)

// fakeLiveSink stands in for the livenotify plugin.
type fakeLiveSink struct {
	mu        sync.Mutex
	shown     []livenotify.Notification
	closed    []string
	active    []string
	activeErr error
	showErr   error
}

func (f *fakeLiveSink) Show(ctx context.Context, n livenotify.Notification) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.showErr != nil {
		return f.showErr
	}
	f.shown = append(f.shown, n)
	return nil
}

func (f *fakeLiveSink) Close(ctx context.Context, id string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.closed = append(f.closed, id)
	return nil
}

func (f *fakeLiveSink) Active(ctx context.Context) ([]string, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.activeErr != nil {
		return nil, f.activeErr
	}
	return append([]string(nil), f.active...), nil
}

func liveFeed(active ...bridgeclient.NotifyActive) bridgeclient.NotifyFeed {
	return bridgeclient.NotifyFeed{Active: active, ActiveSupported: true, Cursor: "10"}
}

func TestNotifyLiveContent(t *testing.T) {
	model := []bridgeclient.NotifyActive{{
		ConversationID: "conv-1", ConversationTitle: "修复登录页样式问题", State: "model", Label: "模型生成中", Model: "Opus",
	}}
	v := notifyLiveContent("m1", "书房电脑", model, livePendingInfo{})
	if v.Title != "书房电脑 · 1 个任务运行中" {
		t.Errorf("title = %q", v.Title)
	}
	if v.Body != "“修复登录页样式问题” · 模型生成中" {
		t.Errorf("body = %q", v.Body)
	}
	if v.Chip != "运行中" {
		t.Errorf("chip = %q", v.Chip)
	}
	if v.ID != "cbn|m1|live|conv-1|live" {
		t.Errorf("id = %q", v.ID)
	}

	// Tool state names the tools; several join with 、.
	tool := []bridgeclient.NotifyActive{{
		ConversationID: "conv-2", ConversationTitle: "重构配置加载", State: "tool", Tools: []string{"Shell"},
	}}
	if got := notifyLiveContent("m1", "书房电脑", tool, livePendingInfo{}).Body; got != "“重构配置加载” · 调用工具：Shell" {
		t.Errorf("tool body = %q", got)
	}
	two := []bridgeclient.NotifyActive{{ConversationID: "conv-2", ConversationTitle: "x", State: "tool", Tools: []string{"Shell", "Read"}}}
	if got := notifyLiveContent("m1", "d", two, livePendingInfo{}).Body; got != "“x” · 调用工具：Shell、Read" {
		t.Errorf("multi tool body = %q", got)
	}
	if got := notifyLiveContent("m1", "d", []bridgeclient.NotifyActive{{ConversationID: "conv-2", State: "tool"}}, livePendingInfo{}).Body; got != "“会话” · 调用工具" {
		t.Errorf("tool without names = %q", got)
	}

	waiting := []bridgeclient.NotifyActive{{ConversationID: "conv-3", ConversationTitle: "等待", State: "waiting"}}
	if got := notifyLiveContent("m1", "d", waiting, livePendingInfo{}).Body; got != "“等待” · 等待客户端响应" {
		t.Errorf("waiting body = %q", got)
	}

	// Several tasks: newest first in the body, count suffix, device page target.
	multi := []bridgeclient.NotifyActive{
		{ConversationID: "conv-1", ConversationTitle: "修复登录页样式问题", State: "model"},
		{ConversationID: "conv-2", ConversationTitle: "重构配置加载", State: "tool"},
	}
	v = notifyLiveContent("m1", "书房电脑", multi, livePendingInfo{})
	if v.Title != "书房电脑 · 2 个任务运行中" {
		t.Errorf("multi title = %q", v.Title)
	}
	if v.Body != "“修复登录页样式问题” 等 2 个任务 · 模型生成中" {
		t.Errorf("multi body = %q", v.Body)
	}
	if v.Chip != "2 个任务" {
		t.Errorf("multi chip = %q", v.Chip)
	}
	if v.ID != "cbn|m1|live|-|live" {
		t.Errorf("multi id = %q", v.ID)
	}

	// Waiting for the user: count in the title, kind in the body and chip.
	v = notifyLiveContent("m1", "书房电脑", model, livePendingInfo{conversations: 1, approval: true})
	if v.Title != "书房电脑 · 1 个任务运行中 · 1 个等待处理" {
		t.Errorf("pending title = %q", v.Title)
	}
	if v.Body != "“修复登录页样式问题” · 模型生成中 · 待授权" {
		t.Errorf("pending body = %q", v.Body)
	}
	if v.Chip != "待授权" {
		t.Errorf("pending chip = %q", v.Chip)
	}
	v = notifyLiveContent("m1", "书房电脑", model, livePendingInfo{conversations: 2, question: true})
	if v.Chip != "待回答" || !strings.HasSuffix(v.Body, " · 待回答") {
		t.Errorf("question view = %+v", v)
	}
	v = notifyLiveContent("m1", "书房电脑", model, livePendingInfo{conversations: 1, approval: true, question: true})
	if !strings.HasSuffix(v.Body, " · 待授权/待回答") || v.Chip != "待授权" {
		t.Errorf("both view = %+v", v)
	}

	// The chip is at most 7 characters; a long count falls back.
	if got := liveChip(1200, livePendingInfo{}); got != "运行中" {
		t.Errorf("long chip = %q", got)
	}
	if got := liveChip(12, livePendingInfo{}); got != "12 个任务" {
		t.Errorf("12 chip = %q", got)
	}
	if got := liveChip(3, livePendingInfo{question: true}); got != "待回答" {
		t.Errorf("pending chip wins over count = %q", got)
	}

	// Long content is clipped.
	long := []bridgeclient.NotifyActive{{ConversationID: "conv-1", ConversationTitle: strings.Repeat("长", 60), State: "model"}}
	v = notifyLiveContent("m1", "设备", long, livePendingInfo{})
	if len([]rune(v.Body)) > 180 || !strings.Contains(v.Body, "…") {
		t.Errorf("clipped body = %q", v.Body)
	}
	if len([]rune(v.Title)) > 48 {
		t.Errorf("clipped title = %q", v.Title)
	}
}

func TestLivePending(t *testing.T) {
	feed := bridgeclient.NotifyFeed{Pending: []bridgeclient.NotifyPending{
		{InteractionID: "i1", Kind: "exec_approval", ConversationID: "conv-1"},
		{InteractionID: "i2", Kind: "ask_question", ConversationID: "conv-1"},
		{InteractionID: "i3", Kind: "exec_approval", ConversationID: "conv-2"},
		{InteractionID: "i4", Kind: "other", ConversationID: "conv-3"},
		{InteractionID: "i5", Kind: "exec_approval", ConversationID: "bad id"},
	}}
	info := livePending(feed)
	if info.conversations != 2 || !info.approval || !info.question {
		t.Fatalf("livePending = %+v", info)
	}
	if got := livePending(bridgeclient.NotifyFeed{}); got.conversations != 0 || got.approval || got.question {
		t.Fatalf("empty livePending = %+v", got)
	}
}

func TestReconcileLiveLifecycle(t *testing.T) {
	st := &machineNotify{}
	prefs := NotifyPrefs{Live: true}
	item := bridgeclient.NotifyActive{ConversationID: "conv-1", ConversationTitle: "修复登录", State: "model"}
	feed := liveFeed(item)

	// 0→1: one show, the conversation is the tap target.
	actions := reconcileMachineLive(st, "m1", "书房电脑", feed, prefs, nil)
	if len(actions) != 1 || actions[0].Close || actions[0].ID != "cbn|m1|live|conv-1|live" {
		t.Fatalf("first show = %+v", actions)
	}
	if actions[0].Title != "书房电脑 · 1 个任务运行中" || actions[0].Chip != "运行中" {
		t.Fatalf("first content = %+v", actions[0])
	}

	// Unchanged: quiet.
	shown := map[string]bool{"cbn|m1|live|conv-1|live": true}
	if got := reconcileMachineLive(st, "m1", "书房电脑", feed, prefs, shown); len(got) != 0 {
		t.Fatalf("unchanged = %+v", got)
	}

	// State changed: same id, updated content.
	feed.Active[0].State = "tool"
	feed.Active[0].Tools = []string{"Shell"}
	actions = reconcileMachineLive(st, "m1", "书房电脑", feed, prefs, shown)
	if len(actions) != 1 || actions[0].Close || actions[0].Body != "“修复登录” · 调用工具：Shell" {
		t.Fatalf("updated = %+v", actions)
	}

	// A second running task switches the id to the device page: the old one
	// closes first.
	feed.Active = append(feed.Active, bridgeclient.NotifyActive{ConversationID: "conv-2", ConversationTitle: "重构", State: "waiting"})
	actions = reconcileMachineLive(st, "m1", "书房电脑", feed, prefs, shown)
	if len(actions) != 2 || !actions[0].Close || actions[0].ID != "cbn|m1|live|conv-1|live" || actions[1].ID != "cbn|m1|live|-|live" {
		t.Fatalf("multi actions = %+v", actions)
	}

	// The user dismissed it (missing from the system's active list): quiet,
	// and suppressed while the running/waiting set is unchanged.
	actions = reconcileMachineLive(st, "m1", "书房电脑", feed, prefs, map[string]bool{})
	if len(actions) != 0 {
		t.Fatalf("dismissed actions = %+v", actions)
	}
	if !st.live.suppressed {
		t.Fatal("dismiss should suppress")
	}
	if got := reconcileMachineLive(st, "m1", "书房电脑", feed, prefs, nil); len(got) != 0 {
		t.Fatalf("suppressed = %+v", got)
	}

	// A new pending interaction lifts the suppression and shows again.
	feed.Pending = []bridgeclient.NotifyPending{{InteractionID: "i-1", Kind: "exec_approval", ConversationID: "conv-2"}}
	actions = reconcileMachineLive(st, "m1", "书房电脑", feed, prefs, nil)
	if len(actions) != 1 || actions[0].Close || actions[0].Chip != "待授权" {
		t.Fatalf("after new pending = %+v", actions)
	}

	// A new task also lifts the suppression.
	st.live.suppressed = true
	st.live.suppressKey = liveKey(feed)
	feed.Active = append(feed.Active, bridgeclient.NotifyActive{ConversationID: "conv-3", ConversationTitle: "第三个", State: "model"})
	actions = reconcileMachineLive(st, "m1", "书房电脑", feed, prefs, nil)
	if len(actions) != 1 || actions[0].Close {
		t.Fatalf("after new task = %+v", actions)
	}

	// Everything finished: close and forget; a later task starts fresh.
	feed.Active = nil
	feed.Pending = nil
	actions = reconcileMachineLive(st, "m1", "书房电脑", feed, prefs, nil)
	if len(actions) != 1 || !actions[0].Close {
		t.Fatalf("close actions = %+v", actions)
	}
	if st.live.shown || st.live.suppressed || st.live.id != "" || st.live.suppressKey != "" {
		t.Fatalf("state after close = %+v", st.live)
	}
	actions = reconcileMachineLive(st, "m1", "书房电脑", liveFeed(item), prefs, nil)
	if len(actions) != 1 || actions[0].Close {
		t.Fatalf("fresh task = %+v", actions)
	}

	// Switch off: closes what is shown and forgets the state.
	actions = reconcileMachineLive(st, "m1", "书房电脑", liveFeed(item), NotifyPrefs{Live: false}, nil)
	if len(actions) != 1 || !actions[0].Close {
		t.Fatalf("switch off = %+v", actions)
	}
	if st.live.shown {
		t.Fatal("state after switch off should be empty")
	}

	// An older bridge (no active field): quiet and closes nothing.
	older := bridgeclient.NotifyFeed{Active: []bridgeclient.NotifyActive{item}, ActiveSupported: false}
	if got := reconcileMachineLive(&machineNotify{}, "m1", "书房电脑", older, prefs, nil); len(got) != 0 {
		t.Fatalf("older bridge = %+v", got)
	}
	// A shown notification closes when the bridge stops reporting active.
	actions = reconcileMachineLive(st, "m1", "书房电脑", liveFeed(item), prefs, nil)
	if len(actions) != 1 || actions[0].Close {
		t.Fatalf("re-show = %+v", actions)
	}
	actions = reconcileMachineLive(st, "m1", "书房电脑", older, prefs, nil)
	if len(actions) != 1 || !actions[0].Close {
		t.Fatalf("older bridge close = %+v", actions)
	}
}

func TestParseLiveNotificationID(t *testing.T) {
	id := notifyNotificationID("m1", NotifyLive, "conv-1", liveNotifyKey)
	if id != "cbn|m1|live|conv-1|live" {
		t.Fatalf("id = %q", id)
	}
	target, kind, ok := parseNotifyNotificationID(id)
	if !ok || kind != NotifyLive || target.machineID != "m1" || target.conversationID != "conv-1" {
		t.Fatalf("parse live = %+v %q %v", target, kind, ok)
	}
	device := notifyNotificationID("m1", NotifyLive, liveDeviceConv, liveNotifyKey)
	target, kind, ok = parseNotifyNotificationID(device)
	if !ok || kind != NotifyLive || target.machineID != "m1" || target.conversationID != "" {
		t.Fatalf("parse device-page live = %+v %q %v", target, kind, ok)
	}
	if _, _, ok := parseNotifyNotificationID("cbn|m1|live|bad id|live"); ok {
		t.Error("an invalid live conversation must not parse")
	}
	if _, _, ok := parseNotifyNotificationID("cbn|m1|live||live"); ok {
		t.Error("an empty live conversation must not parse")
	}
	// live is not one of the four switchable event kinds.
	if validNotifyKind(NotifyLive) {
		t.Error("live must not count as an event kind")
	}
}

func TestLivePrefPersists(t *testing.T) {
	dir := t.TempDir()
	s := newNotifyPrefsStore(dir)
	if s.snapshot().Live {
		t.Fatal("live should be off by default")
	}
	changed, err := s.setLive(true)
	if err != nil || !changed {
		t.Fatalf("setLive(true): changed=%v err=%v", changed, err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "notifications.json"))
	if err != nil {
		t.Fatalf("read prefs: %v", err)
	}
	if !strings.Contains(string(raw), `"live": true`) {
		t.Fatalf("prefs file missing live: %s", raw)
	}
	if !newNotifyPrefsStore(dir).snapshot().Live {
		t.Fatal("live should survive a reload")
	}
	if changed, err := s.setLive(true); err != nil || changed {
		t.Fatalf("same value should not report a change: changed=%v err=%v", changed, err)
	}
	// An older file without the field keeps live off.
	if err := os.WriteFile(filepath.Join(dir, "notifications.json"), []byte(`{"version":1,"types":{"done":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if newNotifyPrefsStore(dir).snapshot().Live {
		t.Fatal("old prefs file should default live off")
	}
	var nilStore *notifyPrefsStore
	if changed, err := nilStore.setLive(true); err == nil || changed {
		t.Fatalf("nil store should fail: changed=%v err=%v", changed, err)
	}
}

func TestNotifyPollWantedAndInterval(t *testing.T) {
	store := newNotifyPrefsStore(t.TempDir())
	a := New()
	a.notifyPrefs = store
	// The notification kinds default on; turning them all off leaves polling
	// off until the live switch is on.
	for _, kind := range notifyKinds {
		if _, err := store.set(kind, false); err != nil {
			t.Fatal(err)
		}
	}
	if store.snapshot().pollWanted() {
		t.Fatal("all kinds off, live off: polling not wanted")
	}
	if got := a.notifyPollEvery(); got != notifyPollInterval {
		t.Fatalf("poll interval = %v, want %v", got, notifyPollInterval)
	}
	if _, err := store.setLive(true); err != nil {
		t.Fatal(err)
	}
	if !store.snapshot().pollWanted() {
		t.Fatal("live on alone should want polling")
	}
	if got := a.notifyPollEvery(); got != notifyLivePollInterval {
		t.Fatalf("live poll interval = %v, want %v", got, notifyLivePollInterval)
	}
}

func TestSetLivePrefClosesShown(t *testing.T) {
	store := newNotifyPrefsStore(t.TempDir())
	a := New()
	a.notifyPrefs = store
	a.notifyCapable = true
	a.notifySink = &fakeNotifySink{}
	sink := &fakeLiveSink{}
	a.liveSink = sink
	a.notifyStates = map[string]*machineNotify{}
	st := a.ensureNotifyStateLocked("m1")
	liveID := notifyNotificationID("m1", NotifyLive, "conv-1", liveNotifyKey)
	st.live = liveState{shown: true, id: liveID, content: "x"}

	// Turning the switch off closes the shown live notification and forgets
	// its state.
	if _, err := store.setLive(true); err != nil {
		t.Fatal(err)
	}
	a.setLivePref(false)
	sink.mu.Lock()
	closed := append([]string(nil), sink.closed...)
	sink.mu.Unlock()
	if len(closed) != 1 || closed[0] != liveID {
		t.Fatalf("closed = %v", closed)
	}
	a.notifyMu.Lock()
	shown := st.live.shown
	a.notifyMu.Unlock()
	if shown {
		t.Fatal("live state should be forgotten after turning the switch off")
	}
	if store.snapshot().Live {
		t.Fatal("live pref should be off")
	}
}

func TestExecuteLiveActions(t *testing.T) {
	a := New()
	sink := &fakeLiveSink{}
	a.liveSink = sink
	a.executeLiveActions([]liveAction{
		{ID: "id-1", Title: "t", Body: "b", Chip: "运行中"},
		{Close: true, ID: "id-2"},
	})
	sink.mu.Lock()
	shown := append([]livenotify.Notification(nil), sink.shown...)
	closed := append([]string(nil), sink.closed...)
	sink.mu.Unlock()
	if len(shown) != 1 || shown[0].ID != "id-1" || shown[0].Chip != "运行中" {
		t.Fatalf("shown = %+v", shown)
	}
	if len(closed) != 1 || closed[0] != "id-2" {
		t.Fatalf("closed = %v", closed)
	}

	// A show error becomes the settings page hint.
	sink.showErr = errors.New("boom")
	a.executeLiveActions([]liveAction{{ID: "id-3", Title: "t"}})
	if issue := a.notifyIssueText(); !strings.Contains(issue, "boom") {
		t.Fatalf("issue = %q", issue)
	}
}

func TestDropNotifyStateClosesLive(t *testing.T) {
	a := New()
	a.notifyCapable = true
	a.notifySink = &fakeNotifySink{}
	sink := &fakeLiveSink{}
	a.liveSink = sink
	a.notifyStates = map[string]*machineNotify{}
	st := a.ensureNotifyStateLocked("m1")
	liveID := notifyNotificationID("m1", NotifyLive, "conv-1", liveNotifyKey)
	st.live = liveState{shown: true, id: liveID}
	a.dropNotifyState("m1")
	sink.mu.Lock()
	closed := append([]string(nil), sink.closed...)
	sink.mu.Unlock()
	if len(closed) != 1 || closed[0] != liveID {
		t.Fatalf("closed = %v", closed)
	}

	// Clearing every credential closes live notifications too.
	st = a.ensureNotifyStateLocked("m2")
	liveID2 := notifyNotificationID("m2", NotifyLive, "conv-2", liveNotifyKey)
	st.live = liveState{shown: true, id: liveID2}
	a.dropAllNotifyStates()
	sink.mu.Lock()
	closed = append([]string(nil), sink.closed...)
	sink.mu.Unlock()
	if len(closed) != 2 || closed[1] != liveID2 {
		t.Fatalf("closed after dropAll = %v", closed)
	}
}

func TestLiveBridgeNotice(t *testing.T) {
	a := New()
	if got := a.liveBridgeNotice(); got != "" {
		t.Fatalf("notice = %q, want empty", got)
	}
	a.notifyMu.Lock()
	a.notifyStates = map[string]*machineNotify{"m1": {liveUnsupported: true}}
	a.notifyMu.Unlock()
	if got := a.liveBridgeNotice(); !strings.Contains(got, "0.3.85") {
		t.Fatalf("notice = %q", got)
	}
}
