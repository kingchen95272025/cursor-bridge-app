package app

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/kingchen95272025/cursor-bridge-app/internal/app/livenotify"
	"github.com/kingchen95272025/cursor-bridge-app/internal/bridgeclient"
)

// Live activity notification (实况通知): one ongoing, silently updating system
// notification per device while at least one main conversation is running.
//
// It is separate from the switchable event kinds in notify.go: the live
// notification is a status bar item (not an alert), driven by the feed's
// active[] snapshot (running main conversations + what each is doing) and
// the pending[] list (waiting-for-user count and kind). It shows while
// active[] is non-empty and closes as soon as no task runs; the completed /
// failed events then arrive through the ordinary notifications.
//
// On Android it goes through the livenotify plugin (Kotlin): the only way to
// set setOngoing, ProgressStyle and the Android 16 live-update fields. The
// notification id has the usual shape cbn|<machine>|live|<conv>|live, where
// <conv> is the running conversation when a single task runs (tap to open
// it) or "-" when several run (tap opens the device page).
const (
	notifyLivePollInterval = 5 * time.Second // live notification on: poll faster than the 8s default
	liveNotifyOpTimeout    = 15 * time.Second
	liveChipCap            = 7 // Android 16 shows at most 7 characters of the short critical text in full
	liveNotifyKey          = "live"
	liveDeviceConv         = "-" // conversation part of a multi-task live notification (tap → device page)
)

// liveState is one machine's live-notification state in memory.
type liveState struct {
	shown       bool   // a live notification is currently shown
	id          string // its notification id
	content     string // title/body/chip signature last shown (unchanged → stay quiet)
	suppressed  bool   // the user dismissed it: stay quiet until the key changes
	suppressKey string // the running/waiting set at dismissal time
}

// liveAction is one live-notification call the reconciler decided on.
type liveAction struct {
	Close bool
	ID    string
	Title string
	Body  string
	Chip  string
}

// liveSink lets tests replace the native live-notification calls (livenotify
// plugin). Production leaves it nil: the calls go through the plugin.
type liveSink interface {
	Show(ctx context.Context, n livenotify.Notification) error
	Close(ctx context.Context, id string) error
	// Active lists the ids of the live notifications the system still shows;
	// an id missing from the list was dismissed by the user.
	Active(ctx context.Context) ([]string, error)
}

type nativeLiveSink struct{}

func (nativeLiveSink) Show(ctx context.Context, n livenotify.Notification) error {
	_, err := livenotify.Show(ctx, n)
	return err
}

func (nativeLiveSink) Close(ctx context.Context, id string) error { return livenotify.Close(ctx, id) }

func (nativeLiveSink) Active(ctx context.Context) ([]string, error) { return livenotify.Active(ctx) }

func (a *App) liveSinkOrNative() liveSink {
	if a.liveSink != nil {
		return a.liveSink
	}
	return nativeLiveSink{}
}

// liveNotifySupported reports whether the live notification can run here
// (Android with the livenotify plugin, or a test sink).
func (a *App) liveNotifySupported() bool {
	if a.liveSink != nil {
		return true
	}
	return a.liveCapable
}

// ---------- rendering ----------

// liveView is the rendered live notification of one device.
type liveView struct {
	ID    string
	Title string
	Body  string
	Chip  string
}

// livePendingInfo is what the feed's pending interactions say about a device:
// how many conversations wait for the user and of which kind.
type livePendingInfo struct {
	conversations int
	approval      bool
	question      bool
}

// pendingWaitInfo folds a feed's pending interactions into a livePendingInfo
// (distinct conversations with an approval or question, and their kinds).
func pendingWaitInfo(items []bridgeclient.NotifyPending) livePendingInfo {
	seen := make(map[string]struct{})
	var info livePendingInfo
	for _, p := range items {
		if p.ConversationID == "" || !bridgeclient.ValidConversationID(p.ConversationID) {
			continue
		}
		switch p.Kind {
		case "exec_approval":
			info.approval = true
		case "ask_question":
			info.question = true
		default:
			continue
		}
		seen[p.ConversationID] = struct{}{}
	}
	info.conversations = len(seen)
	return info
}

func livePending(feed bridgeclient.NotifyFeed) livePendingInfo {
	return pendingWaitInfo(feed.Pending)
}

// liveStateText is the status part of the body for one running conversation.
func liveStateText(item bridgeclient.NotifyActive) string {
	switch item.State {
	case "model":
		return "模型生成中"
	case "tool":
		tools := make([]string, 0, len(item.Tools))
		for _, name := range item.Tools {
			if s := clipLine(name, 20); s != "" {
				tools = append(tools, s)
			}
		}
		if len(tools) == 0 {
			return "调用工具"
		}
		return "调用工具：" + strings.Join(tools, "、")
	case "waiting":
		return "等待客户端响应"
	}
	return "运行中"
}

// livePendingHint is the waiting hint appended to the body ("" when none).
func livePendingHint(p livePendingInfo) string {
	switch {
	case p.approval && p.question:
		return "待授权/待回答"
	case p.approval:
		return "待授权"
	case p.question:
		return "待回答"
	}
	return ""
}

// liveChip is the short status text of the status bar chip (≤7 characters):
// a waiting kind first, then the task count, then "运行中".
func liveChip(count int, p livePendingInfo) string {
	var chip string
	switch {
	case p.approval:
		chip = "待授权"
	case p.question:
		chip = "待回答"
	case count > 1:
		chip = fmt.Sprintf("%d 个任务", count)
	default:
		chip = "运行中"
	}
	if len([]rune(chip)) > liveChipCap {
		chip = "运行中"
	}
	return chip
}

// notifyLiveContent renders the live notification of one device from the
// feed's running list (newest updated first, non-empty) and pending list:
// a title (device + running count + waiting count), a body (the most
// recently updated task + its state + the waiting hint) and the chip.
func notifyLiveContent(machineID, deviceName string, active []bridgeclient.NotifyActive, pending livePendingInfo) liveView {
	device := notifyDeviceLabel(deviceName)
	count := len(active)
	first := active[0]

	title := fmt.Sprintf("%s · %d 个任务运行中", device, count)
	if pending.conversations > 0 {
		title += fmt.Sprintf(" · %d 个等待处理", pending.conversations)
	}

	status := liveStateText(first)
	session := notifySessionLabel(first.ConversationTitle)
	var body string
	if count > 1 {
		body = fmt.Sprintf("%s 等 %d 个任务 · %s", session, count, status)
	} else {
		body = fmt.Sprintf("%s · %s", session, status)
	}
	if hint := livePendingHint(pending); hint != "" {
		body += " · " + hint
	}

	conv := liveDeviceConv
	if count == 1 && bridgeclient.ValidConversationID(first.ConversationID) {
		conv = first.ConversationID
	}
	return liveView{
		ID:    notifyNotificationID(machineID, NotifyLive, conv, liveNotifyKey),
		Title: clipLine(title, 48),
		Body:  clipLine(body, 180),
		Chip:  liveChip(count, pending),
	}
}

// liveKey identifies a feed's running and waiting set: a user-dismissed live
// notification stays suppressed until this key changes (a new task appears,
// or a new approval / question is waiting).
func liveKey(feed bridgeclient.NotifyFeed) string {
	running := make([]string, 0, len(feed.Active))
	for _, item := range feed.Active {
		running = append(running, item.ConversationID)
	}
	sort.Strings(running)

	seen := make(map[string]struct{})
	waiting := make([]string, 0, len(feed.Pending))
	for _, p := range feed.Pending {
		if p.ConversationID == "" || !bridgeclient.ValidConversationID(p.ConversationID) {
			continue
		}
		if p.Kind != "exec_approval" && p.Kind != "ask_question" {
			continue
		}
		key := p.Kind + "@" + p.ConversationID
		if _, ok := seen[key]; ok {
			continue
		}
		seen[key] = struct{}{}
		waiting = append(waiting, key)
	}
	sort.Strings(waiting)
	return strings.Join(running, ",") + "|" + strings.Join(waiting, ",")
}

// ---------- reconciliation (pure apart from mutating st) ----------

// reconcileMachineLive folds one feed poll into the machine's live state and
// returns the live-notification actions it implies.
//
//   - the switch off, or a bridge without the active field: close and forget;
//   - no running task: close and forget (a new task starts fresh);
//   - a shown notification missing from activeIDs was dismissed by the user:
//     suppress until the running/waiting set changes;
//   - first show or changed content: show (same id updates in place);
//   - unchanged: stay quiet.
func reconcileMachineLive(st *machineNotify, machineID, deviceName string, feed bridgeclient.NotifyFeed, prefs NotifyPrefs, activeIDs map[string]bool) []liveAction {
	live := &st.live
	actions := make([]liveAction, 0)

	closeShown := func() {
		if live.shown && live.id != "" {
			actions = append(actions, liveAction{Close: true, ID: live.id})
		}
		*live = liveState{}
	}

	if !prefs.Live || !feed.ActiveSupported {
		closeShown()
		return actions
	}
	if live.shown && live.id != "" && activeIDs != nil && !activeIDs[live.id] {
		// The user dismissed it (swiped away): stay quiet until a new task or
		// a new pending interaction appears.
		live.suppressed = true
		live.suppressKey = liveKey(feed)
		live.shown = false
		live.id = ""
		live.content = ""
	}
	if len(feed.Active) == 0 {
		closeShown()
		return actions
	}
	key := liveKey(feed)
	if live.suppressed {
		if key == live.suppressKey {
			return actions
		}
		live.suppressed = false
		live.suppressKey = ""
	}

	view := notifyLiveContent(machineID, deviceName, feed.Active, livePending(feed))
	content := view.Title + "\x00" + view.Body + "\x00" + view.Chip
	if live.shown && live.id == view.ID && live.content == content {
		return actions
	}
	if live.shown && live.id != "" && live.id != view.ID {
		actions = append(actions, liveAction{Close: true, ID: live.id})
	}
	live.shown = true
	live.id = view.ID
	live.content = content
	actions = append(actions, liveAction{ID: view.ID, Title: view.Title, Body: view.Body, Chip: view.Chip})
	return actions
}

// ---------- native calls ----------

// executeLiveActions runs the live-notification actions against the native
// plugin (or the test sink).
func (a *App) executeLiveActions(actions []liveAction) {
	if len(actions) == 0 || !a.liveNotifySupported() {
		return
	}
	sink := a.liveSinkOrNative()
	for _, act := range actions {
		ctx, cancel := context.WithTimeout(context.Background(), liveNotifyOpTimeout)
		var err error
		if act.Close {
			err = sink.Close(ctx, act.ID)
		} else {
			err = sink.Show(ctx, livenotify.Notification{ID: act.ID, Title: act.Title, Body: act.Body, Chip: act.Chip})
		}
		cancel()
		if err != nil {
			a.setNotifyIssue("实况通知发送失败：" + err.Error())
			continue
		}
		// Clear only a live-delivery error: an event notification's failure
		// hint must not be wiped by a successful live update.
		if strings.HasPrefix(a.notifyIssueText(), "实况通知") {
			a.setNotifyIssue("")
		}
	}
}

// closeLiveNotification closes one live notification (best effort).
func (a *App) closeLiveNotification(id string) {
	if id == "" || !a.liveNotifySupported() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), liveNotifyOpTimeout)
	defer cancel()
	_ = a.liveSinkOrNative().Close(ctx, id)
}

// closeLiveNotifications closes every device's live notification and forgets
// its state (the live switch turned off).
func (a *App) closeLiveNotifications() {
	a.notifyMu.Lock()
	var ids []string
	for _, st := range a.notifyStates {
		if st.live.shown && st.live.id != "" {
			ids = append(ids, st.live.id)
		}
		st.live = liveState{}
	}
	a.notifyMu.Unlock()
	for _, id := range ids {
		a.closeLiveNotification(id)
	}
}

// liveBridgeNotice is the hint shown in the settings page when a polled
// bridge does not send the active field (an older bridge, which cannot drive
// the live notification).
func (a *App) liveBridgeNotice() string {
	a.notifyMu.Lock()
	defer a.notifyMu.Unlock()
	for _, st := range a.notifyStates {
		if st.liveUnsupported || st.unsupported {
			return "有设备的桥接版本过旧（需升级到 0.3.85 及以上），实况通知在该设备不可用"
		}
	}
	return ""
}

// ---------- settings toggle ----------

// setLivePref flips the live activity notification switch from the settings
// page: persists it, closes shown live notifications when turned off, and
// starts a poll right away when turned on so running tasks show at once.
func (a *App) setLivePref(on bool) {
	if a.notifyPrefs == nil {
		return
	}
	changed, err := a.notifyPrefs.setLive(on)
	if err != nil {
		a.flash("保存通知设置失败：" + err.Error())
	}
	if !changed {
		return
	}
	if !on {
		a.closeLiveNotifications()
	} else if a.liveNotifySupported() {
		a.startNotifyPoll()
	}
	a.mu.Lock()
	home := a.home
	a.mu.Unlock()
	if home != nil {
		home.Update(func() {})
	}
}
