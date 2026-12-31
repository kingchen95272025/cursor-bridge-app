package app

import (
	"context"
	"time"

	"github.com/kingchen95272025/cursor-bridge-app/internal/app/keepalive"
)

// Background keep-alive (the settings page's 后台保活 switch): when on, the
// Android foreground service keeps the process alive so notifyLoop keeps
// polling in the background. When off (the default) notifications work as
// before: polled in the foreground and caught up on resume.

// keepAliveBackend is the native side (the keepalive plugin on Android);
// tests replace it with a fake.
type keepAliveBackend interface {
	Available() bool
	Start(ctx context.Context, requestPermission bool) (keepalive.State, error)
	Stop(ctx context.Context) error
	State(ctx context.Context) (keepalive.State, error)
	RequestIgnoreBatteryOptimizations(ctx context.Context) error
}

type nativeKeepAlive struct{}

func (nativeKeepAlive) Available() bool { return keepalive.Available() }

func (nativeKeepAlive) Start(ctx context.Context, requestPermission bool) (keepalive.State, error) {
	return keepalive.Start(ctx, requestPermission)
}

func (nativeKeepAlive) Stop(ctx context.Context) error { return keepalive.Stop(ctx) }

func (nativeKeepAlive) State(ctx context.Context) (keepalive.State, error) {
	return keepalive.StateOf(ctx)
}

func (nativeKeepAlive) RequestIgnoreBatteryOptimizations(ctx context.Context) error {
	return keepalive.RequestIgnoreBatteryOptimizations(ctx)
}

const (
	keepAliveOpTimeout    = 15 * time.Second
	keepAliveStartTimeout = 2 * time.Minute // the notification permission dialog may be up
	keepAlivePermHint     = "通知权限未开启，常驻通知不会显示；请在系统通知设置中允许"
)

// keepAliveHintText is the last keep-alive outcome shown under the switch,
// empty when the service is running normally.
func (a *App) keepAliveHintText() string {
	if v := a.keepAliveHint.Load(); v != nil {
		if s, ok := v.(string); ok {
			return s
		}
	}
	return ""
}

func (a *App) setKeepAliveHint(s string) { a.keepAliveHint.Store(s) }

// keepAliveSupported reports whether the background keep-alive service can
// run here (Android with the keepalive plugin).
func (a *App) keepAliveSupported() bool {
	return a.keepAlive != nil && a.keepAlive.Available()
}

// notifyPollBlocked reports whether the notification poller must stay quiet:
// the app is in the background and background keep-alive is not running.
func (a *App) notifyPollBlocked() bool {
	return a.suspended.Load() && !a.keepAliveOn.Load()
}

// setKeepAlive flips the 后台保活 switch from the settings page: saves the
// preference, starts or stops the foreground service, and reverts the switch
// when starting fails so the settings page never claims a service that is not
// running. Call it off the render callback.
func (a *App) setKeepAlive(on bool) {
	if a.notifyPrefs == nil {
		return
	}
	if on && !a.keepAliveSupported() {
		a.setKeepAliveHint("当前环境不支持后台保活")
		a.flash("当前环境不支持后台保活")
		return
	}
	a.keepAliveMu.Lock()
	msg := ""
	if on {
		if _, err := a.notifyPrefs.setKeepAlive(true); err != nil {
			a.flash("保存通知设置失败：" + err.Error())
		}
		if a.keepAliveOn.Load() {
			a.keepAliveMu.Unlock()
			return
		}
		ctx, cancel := context.WithTimeout(context.Background(), keepAliveStartTimeout)
		st, err := a.keepAlive.Start(ctx, true)
		cancel()
		if err != nil {
			_, _ = a.notifyPrefs.setKeepAlive(false)
			a.keepAliveOn.Store(false)
			a.setKeepAliveHint("后台保活启动失败：" + err.Error())
			msg = a.keepAliveHintText()
		} else {
			a.keepAliveOn.Store(st.Running)
			a.keepAliveIgnoringBattery.Store(st.IgnoringBattery)
			if !st.NotificationGranted {
				a.setKeepAliveHint(keepAlivePermHint)
				msg = "已开启后台保活；" + keepAlivePermHint
			} else {
				a.setKeepAliveHint("")
				msg = "已开启后台保活"
			}
		}
	} else {
		changed, err := a.notifyPrefs.setKeepAlive(false)
		if err != nil {
			a.flash("保存通知设置失败：" + err.Error())
		}
		a.keepAliveOn.Store(false)
		a.setKeepAliveHint("")
		if a.keepAliveSupported() {
			ctx, cancel := context.WithTimeout(context.Background(), keepAliveOpTimeout)
			_ = a.keepAlive.Stop(ctx)
			cancel()
		}
		if changed {
			msg = "已关闭后台保活，回到仅前台提醒"
		}
	}
	a.keepAliveMu.Unlock()
	if msg != "" {
		a.flash(msg)
	}
	a.mu.Lock()
	home := a.home
	a.mu.Unlock()
	if home != nil {
		home.Update(func() {})
	}
}

// startKeepAliveAtStart starts the foreground service when the keep-alive
// switch was left on, without asking for the notification permission again
// (the service runs even when its notification is hidden).
func (a *App) startKeepAliveAtStart() {
	if a.notifyPrefs == nil || !a.notifyPrefs.snapshot().KeepAlive || !a.keepAliveSupported() {
		return
	}
	a.keepAliveMu.Lock()
	defer a.keepAliveMu.Unlock()
	if a.keepAliveOn.Load() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), keepAliveOpTimeout)
	st, err := a.keepAlive.Start(ctx, false)
	cancel()
	if err != nil {
		a.setKeepAliveHint("后台保活启动失败：" + err.Error())
		return
	}
	a.keepAliveOn.Store(st.Running)
	a.keepAliveIgnoringBattery.Store(st.IgnoringBattery)
	if !st.NotificationGranted {
		a.setKeepAliveHint(keepAlivePermHint)
	} else {
		a.setKeepAliveHint("")
	}
}

// resumeKeepAlive runs when the app comes back to the foreground: it
// restarts the foreground service when the switch is on but the service is
// not running, and refreshes the battery-optimization state either way.
func (a *App) resumeKeepAlive() {
	if a.notifyPrefs == nil || !a.notifyPrefs.snapshot().KeepAlive || !a.keepAliveSupported() {
		return
	}
	a.keepAliveMu.Lock()
	if !a.keepAliveOn.Load() {
		ctx, cancel := context.WithTimeout(context.Background(), keepAliveOpTimeout)
		st, err := a.keepAlive.Start(ctx, false)
		cancel()
		if err == nil {
			a.keepAliveOn.Store(st.Running)
			a.keepAliveIgnoringBattery.Store(st.IgnoringBattery)
			if st.NotificationGranted {
				a.setKeepAliveHint("")
			} else {
				a.setKeepAliveHint(keepAlivePermHint)
			}
		} else {
			a.setKeepAliveHint("后台保活启动失败：" + err.Error())
		}
	} else {
		ctx, cancel := context.WithTimeout(context.Background(), keepAliveOpTimeout)
		st, err := a.keepAlive.State(ctx)
		cancel()
		if err == nil {
			a.keepAliveOn.Store(st.Running)
			a.keepAliveIgnoringBattery.Store(st.IgnoringBattery)
			if st.Running && st.NotificationGranted {
				a.setKeepAliveHint("")
			} else if !st.NotificationGranted {
				a.setKeepAliveHint(keepAlivePermHint)
			}
		}
	}
	a.keepAliveMu.Unlock()
	a.mu.Lock()
	home := a.home
	a.mu.Unlock()
	if home != nil {
		home.Update(func() {})
	}
}

// requestIgnoreBatteryOptimizations opens the system battery optimization
// exemption dialog for the app (the helper row under the keep-alive switch).
func (a *App) requestIgnoreBatteryOptimizations() {
	if !a.keepAliveSupported() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), keepAliveOpTimeout)
	defer cancel()
	if err := a.keepAlive.RequestIgnoreBatteryOptimizations(ctx); err != nil {
		a.flash("打开电池优化设置失败：" + err.Error())
		return
	}
	a.mu.Lock()
	home := a.home
	a.mu.Unlock()
	if home == nil {
		return
	}
	home.Update(func() {})
	a.watchBatteryExemption()
}

// watchBatteryExemption re-reads the battery-optimization exemption for a
// while after the system dialog opens. Returning from that dialog does not
// always fire the app's resume event (it may close with a plain onPause), so
// the helper row would otherwise keep its old hint until the next real
// background-to-foreground switch.
func (a *App) watchBatteryExemption() {
	go func() {
		for i := 0; i < 40; i++ {
			time.Sleep(1500 * time.Millisecond)
			if !a.notifyPrefsSnapshot().KeepAlive || !a.keepAliveSupported() {
				return
			}
			ctx, cancel := context.WithTimeout(context.Background(), keepAliveOpTimeout)
			st, err := a.keepAlive.State(ctx)
			cancel()
			if err != nil || !st.IgnoringBattery {
				continue // the user has not answered yet
			}
			changed := !a.keepAliveIgnoringBattery.Swap(true)
			a.mu.Lock()
			home := a.home
			a.mu.Unlock()
			if home != nil && changed {
				home.Update(func() {})
			}
			return
		}
	}()
}
