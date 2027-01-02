package app

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// NotifyKind identifies one kind of system notification. Each kind is a
// switch of the settings page, a feed pending / event category and the <kind>
// part of a notification id.
type NotifyKind string

const (
	NotifyDone     NotifyKind = "done"
	NotifyFailed   NotifyKind = "failed"
	NotifyApproval NotifyKind = "approval"
	NotifyQuestion NotifyKind = "question"
	// Bot mode notifications (Bot automation done / failed, Bot conversation
	// waiting for an answer / a tool approval). The bridge labels Bot items in
	// the feed and filters them while Bot mode is off.
	NotifyBotDone     NotifyKind = "bot_done"
	NotifyBotFailed   NotifyKind = "bot_failed"
	NotifyBotAsk      NotifyKind = "bot_ask"
	NotifyBotApproval NotifyKind = "bot_approval"
	// NotifyLive is the live activity notification (live.go). It is not one
	// of the switchable event kinds: validNotifyKind excludes it and it
	// has its own switch (NotifyPrefs.Live), but it shares the notification
	// id shape and the click path.
	NotifyLive NotifyKind = "live"
)

// notifyKinds is the settings page order and the test-notification order: the
// four ordinary kinds followed by the four Bot kinds.
var notifyKinds = []NotifyKind{
	NotifyDone, NotifyFailed, NotifyApproval, NotifyQuestion,
	NotifyBotDone, NotifyBotFailed, NotifyBotAsk, NotifyBotApproval,
}

func validNotifyKind(kind NotifyKind) bool {
	switch kind {
	case NotifyDone, NotifyFailed, NotifyApproval, NotifyQuestion,
		NotifyBotDone, NotifyBotFailed, NotifyBotAsk, NotifyBotApproval:
		return true
	}
	return false
}

// NotifyPrefs is the global switch of each notification kind (one set shared
// by every machine, as the settings page presents it). The Bot kinds default
// on like the ordinary kinds; a notifications.json saved before Bot mode has
// no keys for them and falls back to these defaults. Live is the live
// activity notification switch (实况通知): an ongoing, silently updating
// notification shown while a task runs; it is separate from the switchable
// event kinds. KeepAlive is the background keep-alive switch: when on, the
// Android foreground service keeps polling in the background; when off the
// app only polls in the foreground and catches up on resume.
type NotifyPrefs struct {
	Done        bool `json:"done"`
	Failed      bool `json:"failed"`
	Approval    bool `json:"approval"`
	Question    bool `json:"question"`
	BotDone     bool `json:"botDone"`
	BotFailed   bool `json:"botFailed"`
	BotAsk      bool `json:"botAsk"`
	BotApproval bool `json:"botApproval"`
	Live        bool `json:"live"`
	KeepAlive   bool `json:"keepAlive"`
}

func defaultNotifyPrefs() NotifyPrefs {
	return NotifyPrefs{
		Done: true, Failed: true, Approval: true, Question: true,
		BotDone: true, BotFailed: true, BotAsk: true, BotApproval: true,
	}
}

// enabled reports whether notifications of kind are switched on.
func (p NotifyPrefs) enabled(kind NotifyKind) bool {
	switch kind {
	case NotifyDone:
		return p.Done
	case NotifyFailed:
		return p.Failed
	case NotifyApproval:
		return p.Approval
	case NotifyQuestion:
		return p.Question
	case NotifyBotDone:
		return p.BotDone
	case NotifyBotFailed:
		return p.BotFailed
	case NotifyBotAsk:
		return p.BotAsk
	case NotifyBotApproval:
		return p.BotApproval
	}
	return false
}

// anyEnabled reports whether at least one switchable event kind is on.
func (p NotifyPrefs) anyEnabled() bool {
	return p.Done || p.Failed || p.Approval || p.Question ||
		p.BotDone || p.BotFailed || p.BotAsk || p.BotApproval
}

// pollWanted reports whether anything the poller fetches is switched on: a
// notification kind or the live activity notification.
func (p NotifyPrefs) pollWanted() bool {
	return p.anyEnabled() || p.Live
}

// set updates one kind; it reports whether the value changed.
func (p *NotifyPrefs) set(kind NotifyKind, on bool) bool {
	var field *bool
	switch kind {
	case NotifyDone:
		field = &p.Done
	case NotifyFailed:
		field = &p.Failed
	case NotifyApproval:
		field = &p.Approval
	case NotifyQuestion:
		field = &p.Question
	case NotifyBotDone:
		field = &p.BotDone
	case NotifyBotFailed:
		field = &p.BotFailed
	case NotifyBotAsk:
		field = &p.BotAsk
	case NotifyBotApproval:
		field = &p.BotApproval
	default:
		return false
	}
	old := *field
	*field = on
	return old != on
}

const notifyPrefsFile = "notifications.json"

// notifyPrefsFilePayload is what the JSON file holds. Types is a map so a
// partial or older file cannot turn the missing kinds off. Live and KeepAlive
// default to false when an older file does not have them; a file written
// before Bot mode has no Bot keys, which load() fills from the defaults (on).
type notifyPrefsFilePayload struct {
	Version   int             `json:"version"`
	Types     map[string]bool `json:"types"`
	Live      bool            `json:"live"`
	KeepAlive bool            `json:"keepAlive"`
}

// notifyPrefsStore keeps the global notification type switches in
// userDataDir/notifications.json (0600, atomic replace). A missing or corrupt
// file falls back to the defaults (all on) without failing the app.
type notifyPrefsStore struct {
	mu    sync.Mutex
	path  string
	prefs NotifyPrefs
}

func newNotifyPrefsStore(dir string) *notifyPrefsStore {
	s := &notifyPrefsStore{path: filepath.Join(dir, notifyPrefsFile), prefs: defaultNotifyPrefs()}
	s.load()
	return s
}

func (s *notifyPrefsStore) load() {
	raw, err := os.ReadFile(s.path)
	if err != nil || len(raw) == 0 {
		return
	}
	var payload notifyPrefsFilePayload
	if err := json.Unmarshal(raw, &payload); err != nil {
		return
	}
	prefs := defaultNotifyPrefs()
	for key, on := range payload.Types {
		kind := NotifyKind(key)
		if validNotifyKind(kind) {
			prefs.set(kind, on)
		}
	}
	prefs.Live = payload.Live
	prefs.KeepAlive = payload.KeepAlive
	s.prefs = prefs
}

// snapshot returns the current switches.
func (s *notifyPrefsStore) snapshot() NotifyPrefs {
	if s == nil {
		return defaultNotifyPrefs()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.prefs
}

// set updates one kind, persists the file and reports whether it changed.
func (s *notifyPrefsStore) set(kind NotifyKind, on bool) (bool, error) {
	if s == nil || !validNotifyKind(kind) {
		return false, errors.New("无效的通知类型")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.prefs.set(kind, on) {
		return false, nil
	}
	if err := s.saveLocked(); err != nil {
		return true, err
	}
	return true, nil
}

// setLive flips the live activity notification switch, persists the file and
// reports whether it changed.
func (s *notifyPrefsStore) setLive(on bool) (bool, error) {
	if s == nil {
		return false, errors.New("通知设置不可用")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.prefs.Live == on {
		return false, nil
	}
	s.prefs.Live = on
	if err := s.saveLocked(); err != nil {
		return true, err
	}
	return true, nil
}

// setKeepAlive flips the background keep-alive switch, persists the file and
// reports whether it changed.
func (s *notifyPrefsStore) setKeepAlive(on bool) (bool, error) {
	if s == nil {
		return false, errors.New("通知设置不可用")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.prefs.KeepAlive == on {
		return false, nil
	}
	s.prefs.KeepAlive = on
	if err := s.saveLocked(); err != nil {
		return true, err
	}
	return true, nil
}

func (s *notifyPrefsStore) saveLocked() error {
	dir := filepath.Dir(s.path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建配置目录失败: %w", err)
	}
	payload := notifyPrefsFilePayload{
		Version: 1,
		// Every kind must be written back: a missing key loads as the default
		// (on), so a kind turned off would come back on after a restart.
		Types: map[string]bool{
			string(NotifyDone):        s.prefs.Done,
			string(NotifyFailed):      s.prefs.Failed,
			string(NotifyApproval):    s.prefs.Approval,
			string(NotifyQuestion):    s.prefs.Question,
			string(NotifyBotDone):     s.prefs.BotDone,
			string(NotifyBotFailed):   s.prefs.BotFailed,
			string(NotifyBotAsk):      s.prefs.BotAsk,
			string(NotifyBotApproval): s.prefs.BotApproval,
		},
		KeepAlive: s.prefs.KeepAlive,
		Live:      s.prefs.Live,
	}
	raw, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".notifications-*.json")
	if err != nil {
		return fmt.Errorf("保存通知设置失败: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(raw); err != nil {
		cleanup()
		return fmt.Errorf("保存通知设置失败: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("保存通知设置失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("保存通知设置失败: %w", err)
	}
	_ = os.Chmod(tmpName, 0o600)
	if err := os.Rename(tmpName, s.path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("保存通知设置失败: %w", err)
	}
	return nil
}
