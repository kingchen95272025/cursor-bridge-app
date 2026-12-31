// Package keepalive is the App's background keep-alive: on Android it runs a
// foreground service (through the keepalive mobile plugin) so the process and
// its Go notification poller keep running while the app is in the background.
// On platforms without the plugin every call reports errors.ErrUnsupported.
package keepalive

import (
	"context"

	"github.com/egoist/mygo"
)

const pluginID = "keepalive"

// State is what the Android foreground service reports.
type State struct {
	// Running is true while the foreground service is on.
	Running bool `json:"running"`
	// NotificationGranted is false when Android 13+ notification permission
	// was denied, so the ongoing notification is hidden.
	NotificationGranted bool `json:"notificationGranted"`
	// IgnoringBattery is true when the app may run without battery
	// optimizations.
	IgnoringBattery bool `json:"ignoringBattery"`
}

// Available reports whether this runtime has the native keep-alive plugin
// (Android only).
func Available() bool { return mygo.Native(pluginID).Available() }

// Start starts the foreground service. requestPermission asks for the
// notification permission first when it has not been granted (call it from
// the switch the user flipped on), and starts the service either way.
func Start(ctx context.Context, requestPermission bool) (State, error) {
	var st State
	args := map[string]any{"requestPermission": requestPermission}
	if err := mygo.Native(pluginID).Call(ctx, "start", args, &st); err != nil {
		return State{}, err
	}
	return st, nil
}

// Stop stops the foreground service and removes its ongoing notification.
func Stop(ctx context.Context) error {
	return mygo.Native(pluginID).Call(ctx, "stop", nil, nil)
}

// StateOf returns the current state of the service and the battery
// optimization exemption.
func StateOf(ctx context.Context) (State, error) {
	var st State
	if err := mygo.Native(pluginID).Call(ctx, "state", nil, &st); err != nil {
		return State{}, err
	}
	return st, nil
}

// RequestIgnoreBatteryOptimizations opens the system dialog that lets the app
// ignore battery optimizations (or the app list of battery settings when the
// dialog is unavailable).
func RequestIgnoreBatteryOptimizations(ctx context.Context) error {
	return mygo.Native(pluginID).Call(ctx, "requestIgnoreBattery", nil, nil)
}
