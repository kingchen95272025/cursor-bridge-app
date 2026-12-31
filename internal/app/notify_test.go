package app

import (
	"strings"
	"testing"
	"time"

	"github.com/kingchen95272025/cursor-bridge-app/internal/profiles"
)

func TestWaitingNotifyContent(t *testing.T) {
	title, body := waitingNotifyContent("书房电脑", 2)
	if !strings.Contains(title, "书房电脑") || !strings.Contains(title, "等待") {
		t.Errorf("title = %q", title)
	}
	if !strings.Contains(body, "2 个会话") || !strings.Contains(body, "点击") {
		t.Errorf("body = %q", body)
	}
	if got := waitingNotifyID("m1"); got != "waiting-m1" {
		t.Errorf("id = %q", got)
	}
}

// TestFinishRefreshWaitingNotify pins the transition rule the waiting
// notification rests on: finishRefresh reports a changed waiting count, and
// only then does refreshOne post, update or close the notification.
func TestFinishRefreshWaitingNotify(t *testing.T) {
	a := &App{runtimes: map[string]*runtimeMachine{"m1": {}}}

	// 0 -> 1: post the notification.
	if !a.finishRefresh("m1", profiles.StatusOnline, "", 1, 1, "e1", map[string]string{}, map[string]bool{}, time.Time{}) {
		t.Error("0->1 should notify")
	}
	// Unchanged count: nothing new to show.
	if a.finishRefresh("m1", profiles.StatusOnline, "", 1, 1, "", nil, nil, time.Time{}) {
		t.Error("1->1 should not notify")
	}
	// 1 -> 2: update the body.
	if !a.finishRefresh("m1", profiles.StatusOnline, "", 2, 2, "", nil, nil, time.Time{}) {
		t.Error("1->2 should notify")
	}
	// 2 -> 0: close it.
	if !a.finishRefresh("m1", profiles.StatusOnline, "", 0, 0, "", nil, nil, time.Time{}) {
		t.Error("2->0 should notify (close)")
	}
	// waiting -1 (ETag unchanged / failed refresh) keeps the previous value.
	if a.finishRefresh("m1", profiles.StatusOnline, "", -1, -1, "", nil, nil, time.Time{}) {
		t.Error("-1 should not notify")
	}
	if rt := a.runtimes["m1"]; rt.waiting != 0 || rt.status != profiles.StatusOnline {
		t.Errorf("runtime after -1: waiting=%d status=%q", rt.waiting, rt.status)
	}
	// Unknown machine: no panic, no notify.
	if a.finishRefresh("missing", profiles.StatusOnline, "", 1, 1, "", nil, nil, time.Time{}) {
		t.Error("missing machine should not notify")
	}
}

func TestHandleNotificationClickPending(t *testing.T) {
	a := &App{}
	// Not a waiting notification: ignored.
	a.HandleNotificationClick("something-else")
	if a.pendingNotifyOpen.Load() != nil {
		t.Error("unrelated id should be ignored")
	}
	// Before Start: kept until the windows exist.
	a.HandleNotificationClick("waiting-m1")
	if v, _ := a.pendingNotifyOpen.Load().(string); v != "m1" {
		t.Errorf("pending id = %v", a.pendingNotifyOpen.Load())
	}
}
