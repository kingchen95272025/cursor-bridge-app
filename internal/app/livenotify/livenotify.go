// Package livenotify is the App's live activity notification (实况通知): an
// ongoing, silently updating system notification shown while a task runs. On
// Android it goes through the livenotify mobile plugin (Kotlin), which can
// express what mygo.NewNotification cannot: setOngoing, ProgressStyle, the
// short critical text and the Android 16 promoted-notification extras. On
// platforms without the plugin every call reports errors.ErrUnsupported.
package livenotify

import (
	"context"

	"github.com/egoist/mygo"
)

const pluginID = "livenotify"

// Notification is what one device's live notification shows.
type Notification struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Body  string `json:"body"`
	// Chip is the short status text of the status bar chip (Android 16+, at
	// most 7 characters): "运行中", "待授权", "2 个任务"…
	Chip string `json:"chip,omitempty"`
}

// ShowResult is what the system did with the notification.
type ShowResult struct {
	// Promoted is true when the system promoted the notification to a live
	// update (status bar chip on Android 16 QPR1+ / ColorOS 16).
	Promoted bool `json:"promoted"`
}

// Available reports whether this runtime has the native live-notification
// plugin (Android only).
func Available() bool { return mygo.Native(pluginID).Available() }

// Show creates or updates one live notification in place (same ID).
func Show(ctx context.Context, n Notification) (ShowResult, error) {
	var res ShowResult
	if err := mygo.Native(pluginID).Call(ctx, "show", n, &res); err != nil {
		return ShowResult{}, err
	}
	return res, nil
}

// Close removes one live notification.
func Close(ctx context.Context, id string) error {
	return mygo.Native(pluginID).Call(ctx, "close", map[string]string{"id": id}, nil)
}

// Active returns the ids of the live notifications currently shown in the
// notification shade. A shown id missing from the set was dismissed by the
// user (or cleared by the system), which the App uses to suppress the live
// notification until the task state changes.
func Active(ctx context.Context) ([]string, error) {
	var res struct {
		IDs []string `json:"ids"`
	}
	if err := mygo.Native(pluginID).Call(ctx, "active", nil, &res); err != nil {
		return nil, err
	}
	return res.IDs, nil
}
