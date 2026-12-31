package app

import (
	"fmt"
	"strings"

	"github.com/egoist/mygo"
	"github.com/kingchen95272025/cursor-bridge-app/internal/profiles"
)

// System notifications for conversations waiting on the user (an AskQuestion
// or an approval). The app posts one per device when its waiting count moves,
// closes it when nothing waits any more, and opens the device when the user
// taps it.
const waitingNotifyPrefix = "waiting-"

func waitingNotifyID(machineID string) string { return waitingNotifyPrefix + machineID }

// waitingNotifyContent is the title and body of a device's waiting
// notification. Kept separate so tests pin the wording.
func waitingNotifyContent(deviceName string, waiting int) (title, body string) {
	title = deviceName + " 等待你回答"
	body = fmt.Sprintf("%d 个会话正在等待输入，点击进入设备", waiting)
	return title, body
}

// HandleNotificationClick is registered with mygo.App.OnNotificationClick
// before mygo.App.Run (main.go): a tap may be what launched the app, so it
// can arrive before Start has built the windows.
func (a *App) HandleNotificationClick(id string) {
	if !strings.HasPrefix(id, waitingNotifyPrefix) {
		return
	}
	machineID := strings.TrimPrefix(id, waitingNotifyPrefix)
	if machineID == "" {
		return
	}
	if !a.started.Load() {
		a.pendingNotifyOpen.Store(machineID)
		return
	}
	a.openMachine(machineID)
}

// openPendingNotification opens the device of a notification tap that
// cold-started the app, now that Start has run.
func (a *App) openPendingNotification() {
	v := a.pendingNotifyOpen.Load()
	if v == nil {
		return
	}
	id, _ := v.(string)
	if id == "" {
		return
	}
	a.pendingNotifyOpen.Store("")
	a.openMachine(id)
}

// notifyWaiting shows, updates or closes the waiting notification of a
// machine. It runs off the status refresh, never under a.mu: waiting <= 0
// closes the notification, positive shows it (the same ID replaces an older
// one, so a changed count updates the body).
func (a *App) notifyWaiting(m profiles.Machine, waiting int) {
	if !mygo.NotificationsSupported() {
		return
	}
	id := waitingNotifyID(m.ID)
	if waiting <= 0 {
		mygo.NewNotification(mygo.NotificationOptions{ID: id}).Close()
		return
	}
	title, body := waitingNotifyContent(m.DisplayName(), waiting)
	n := mygo.NewNotification(mygo.NotificationOptions{ID: id, Title: title, Body: body})
	// A denied permission leaves the notification undelivered; the next
	// refresh still counts the sessions, and the settings page can ask again.
	_ = n.Show()
}

// sendTestNotification posts a sample notification from the settings page;
// on Android 13+ the first one asks for the system's notification permission.
func (a *App) sendTestNotification() {
	if !mygo.NotificationsSupported() {
		a.flash("当前平台不支持系统通知")
		return
	}
	err := mygo.NewNotification(mygo.NotificationOptions{
		ID:    "test-notification",
		Title: "Cursor Bridge 通知测试",
		Body:  "有会话等待你回答时会这样提醒你；点击通知可进入对应设备。",
	}).Show()
	if err != nil {
		a.flash("通知发送失败：" + err.Error())
		return
	}
	a.flash("已发送测试通知")
}
