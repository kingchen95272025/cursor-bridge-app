package app

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kingchen95272025/cursor-bridge-app/internal/app/keepalive"
)

// fakeKeepAlive stands in for the Android foreground-service plugin.
type fakeKeepAlive struct {
	available       bool
	running         bool
	notificationOK  bool
	ignoringBattery bool
	startErr        error
	batteryErr      error
	started         int
	stopped         int
	stateCalls      int
	batteryCalls    int
	requestPerm     bool
}

func (f *fakeKeepAlive) Available() bool { return f.available }

func (f *fakeKeepAlive) Start(ctx context.Context, requestPermission bool) (keepalive.State, error) {
	f.started++
	f.requestPerm = requestPermission
	if f.startErr != nil {
		return keepalive.State{}, f.startErr
	}
	f.running = true
	return keepalive.State{Running: true, NotificationGranted: f.notificationOK, IgnoringBattery: f.ignoringBattery}, nil
}

func (f *fakeKeepAlive) Stop(ctx context.Context) error {
	f.stopped++
	f.running = false
	return nil
}

func (f *fakeKeepAlive) State(ctx context.Context) (keepalive.State, error) {
	f.stateCalls++
	return keepalive.State{Running: f.running, NotificationGranted: f.notificationOK, IgnoringBattery: f.ignoringBattery}, nil
}

func (f *fakeKeepAlive) RequestIgnoreBatteryOptimizations(ctx context.Context) error {
	f.batteryCalls++
	return f.batteryErr
}

func TestKeepAlivePrefPersists(t *testing.T) {
	dir := t.TempDir()
	s := newNotifyPrefsStore(dir)
	if s.snapshot().KeepAlive {
		t.Fatal("keep-alive should be off by default")
	}
	changed, err := s.setKeepAlive(true)
	if err != nil || !changed {
		t.Fatalf("setKeepAlive(true): changed=%v err=%v", changed, err)
	}
	raw, err := os.ReadFile(filepath.Join(dir, "notifications.json"))
	if err != nil {
		t.Fatalf("read prefs: %v", err)
	}
	if !strings.Contains(string(raw), `"keepAlive": true`) {
		t.Fatalf("prefs file missing keepAlive: %s", raw)
	}
	if !newNotifyPrefsStore(dir).snapshot().KeepAlive {
		t.Fatal("keepAlive should survive a reload")
	}
	if changed, err := s.setKeepAlive(true); err != nil || changed {
		t.Fatalf("same value should not report a change: changed=%v err=%v", changed, err)
	}
	// An older file without the field keeps keep-alive off.
	if err := os.WriteFile(filepath.Join(dir, "notifications.json"), []byte(`{"version":1,"types":{"done":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if newNotifyPrefsStore(dir).snapshot().KeepAlive {
		t.Fatal("old prefs file should default keepAlive off")
	}
	var nilStore *notifyPrefsStore
	if changed, err := nilStore.setKeepAlive(true); err == nil || changed {
		t.Fatalf("nil store should fail: changed=%v err=%v", changed, err)
	}
}

func TestSetKeepAliveStartsAndStopsService(t *testing.T) {
	store := newNotifyPrefsStore(t.TempDir())
	a := New()
	a.notifyPrefs = store
	a.notifyCapable = true
	fk := &fakeKeepAlive{available: true, notificationOK: true}
	a.keepAlive = fk

	a.setKeepAlive(true)
	if fk.started != 1 || !fk.running || !fk.requestPerm {
		t.Fatalf("start: started=%d running=%v requestPerm=%v", fk.started, fk.running, fk.requestPerm)
	}
	if !store.snapshot().KeepAlive || !a.keepAliveOn.Load() {
		t.Fatalf("state after on: prefs=%+v on=%v", store.snapshot(), a.keepAliveOn.Load())
	}
	// With keep-alive on, the background gate lets polling run while suspended.
	a.suspended.Store(true)
	if a.notifyPollBlocked() {
		t.Fatal("keep-alive on should allow polling in the background")
	}
	a.suspended.Store(false)

	a.setKeepAlive(false)
	if fk.stopped != 1 || fk.running {
		t.Fatalf("stop: stopped=%d running=%v", fk.stopped, fk.running)
	}
	if store.snapshot().KeepAlive || a.keepAliveOn.Load() {
		t.Fatalf("state after off: prefs=%+v on=%v", store.snapshot(), a.keepAliveOn.Load())
	}
	a.suspended.Store(true)
	if !a.notifyPollBlocked() {
		t.Fatal("keep-alive off should block background polling")
	}
	a.suspended.Store(false)
}

func TestSetKeepAliveFailureRevertsSwitch(t *testing.T) {
	store := newNotifyPrefsStore(t.TempDir())
	a := New()
	a.notifyPrefs = store
	fk := &fakeKeepAlive{available: true, startErr: errors.New("boom")}
	a.keepAlive = fk
	a.setKeepAlive(true)
	if store.snapshot().KeepAlive || a.keepAliveOn.Load() {
		t.Fatalf("failed start should revert the switch: prefs=%+v on=%v", store.snapshot(), a.keepAliveOn.Load())
	}
	flash, _, _ := a.bannerState()
	if !strings.Contains(flash, "后台保活启动失败") {
		t.Fatalf("flash = %q", flash)
	}
	if !strings.Contains(a.keepAliveHintText(), "后台保活启动失败") {
		t.Fatalf("hint = %q", a.keepAliveHintText())
	}
}

func TestSetKeepAliveUnsupported(t *testing.T) {
	store := newNotifyPrefsStore(t.TempDir())
	a := New()
	a.notifyPrefs = store
	fk := &fakeKeepAlive{available: false}
	a.keepAlive = fk
	a.setKeepAlive(true)
	if store.snapshot().KeepAlive || a.keepAliveOn.Load() || fk.started != 0 {
		t.Fatalf("unsupported runtime should not start: prefs=%+v on=%v started=%d", store.snapshot(), a.keepAliveOn.Load(), fk.started)
	}
	flash, _, _ := a.bannerState()
	if !strings.Contains(flash, "不支持后台保活") {
		t.Fatalf("flash = %q", flash)
	}
}

func TestSetKeepAliveWarnsWithoutNotificationPermission(t *testing.T) {
	store := newNotifyPrefsStore(t.TempDir())
	a := New()
	a.notifyPrefs = store
	a.keepAlive = &fakeKeepAlive{available: true, notificationOK: false}
	a.setKeepAlive(true)
	if !store.snapshot().KeepAlive || !a.keepAliveOn.Load() {
		t.Fatal("the service still runs when the notification permission is denied")
	}
	flash, _, _ := a.bannerState()
	if !strings.Contains(flash, "通知权限未开启") {
		t.Fatalf("flash = %q", flash)
	}
	if a.keepAliveHintText() != keepAlivePermHint {
		t.Fatalf("hint = %q", a.keepAliveHintText())
	}
}

func TestStartAndResumeKeepAlive(t *testing.T) {
	store := newNotifyPrefsStore(t.TempDir())
	if _, err := store.setKeepAlive(true); err != nil {
		t.Fatal(err)
	}
	a := New()
	a.notifyPrefs = store
	fk := &fakeKeepAlive{available: true, notificationOK: true}
	a.keepAlive = fk

	a.startKeepAliveAtStart()
	if fk.started != 1 || fk.requestPerm || !a.keepAliveOn.Load() {
		t.Fatalf("startup: started=%d requestPerm=%v on=%v", fk.started, fk.requestPerm, a.keepAliveOn.Load())
	}

	// Resume refreshes the battery-optimization state while the service runs.
	fk.ignoringBattery = true
	a.keepAliveIgnoringBattery.Store(false)
	a.resumeKeepAlive()
	if fk.stateCalls == 0 || !a.keepAliveIgnoringBattery.Load() {
		t.Fatalf("resume refresh: stateCalls=%d ignoring=%v", fk.stateCalls, a.keepAliveIgnoringBattery.Load())
	}

	// A service that is gone while the switch is on is started again on resume.
	fk.running = false
	a.keepAliveOn.Store(false)
	a.resumeKeepAlive()
	if fk.started != 2 || !a.keepAliveOn.Load() {
		t.Fatalf("resume restart: started=%d on=%v", fk.started, a.keepAliveOn.Load())
	}
}

func TestRequestIgnoreBatteryOptimizations(t *testing.T) {
	a := New()
	fk := &fakeKeepAlive{available: true, batteryErr: errors.New("no settings")}
	a.keepAlive = fk
	a.requestIgnoreBatteryOptimizations()
	if fk.batteryCalls != 1 {
		t.Fatalf("batteryCalls = %d", fk.batteryCalls)
	}
	flash, _, _ := a.bannerState()
	if !strings.Contains(flash, "打开电池优化设置失败") {
		t.Fatalf("flash = %q", flash)
	}
	a.keepAlive = &fakeKeepAlive{available: false}
	a.requestIgnoreBatteryOptimizations() // no panic, no call
}
