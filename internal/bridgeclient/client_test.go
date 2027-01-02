package bridgeclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestNormalizeBaseURL(t *testing.T) {
	cases := []struct {
		in      string
		allow   bool
		want    string
		wantErr bool
	}{
		{"tunnel.example.com", false, "https://tunnel.example.com", false},
		{"https://Tunnel.Example.com/", false, "https://tunnel.example.com", false},
		{"https://example.com:8443", false, "https://example.com:8443", false},
		{"http://192.168.1.5:3590", false, "", true},
		{"http://192.168.1.5:3590/", true, "http://192.168.1.5:3590", false},
		{"https://user:pass@example.com", false, "", true},
		{"https://example.com/path", false, "", true},
		{"https://example.com/?a=1", false, "", true},
		{"https://example.com/#k=x", false, "", true},
		{"", false, "", true},
		{"ftp://example.com", false, "", true},
		{"https://example.com:99999", false, "", true},
		{"https://[::1]:3590", true, "https://[::1]:3590", false},
	}
	for _, tc := range cases {
		got, err := NormalizeBaseURL(tc.in, tc.allow)
		if tc.wantErr {
			if err == nil {
				t.Errorf("NormalizeBaseURL(%q,%v) = %q, want error", tc.in, tc.allow, got)
			}
			continue
		}
		if err != nil {
			t.Errorf("NormalizeBaseURL(%q,%v) error: %v", tc.in, tc.allow, err)
			continue
		}
		if got != tc.want {
			t.Errorf("NormalizeBaseURL(%q,%v) = %q, want %q", tc.in, tc.allow, got, tc.want)
		}
	}
	if got := PageURL("https://example.com/"); got != "https://example.com/?shell=1" {
		t.Errorf("PageURL = %q", got)
	}
	if got := PageURLWithConversation("https://example.com/", "conv-1:abc"); got != "https://example.com/?shell=1&conversation=conv-1%3Aabc" {
		t.Errorf("PageURLWithConversation = %q", got)
	}
	if got := PageURLWithConversation("https://example.com", "bad id"); got != "https://example.com/?shell=1" {
		t.Errorf("invalid conversation should fall back: %q", got)
	}
	if !ValidConversationID("conv_1.2:3-4") || ValidConversationID("") || ValidConversationID("a|b") || ValidConversationID(strings.Repeat("a", 161)) {
		t.Error("ValidConversationID rule mismatch")
	}
	if got := OriginOf("https://example.com:8443/"); got != "https://example.com:8443" {
		t.Errorf("OriginOf = %q", got)
	}
}

// fakeExec is a small stand-in for control/execution-server.js with the same
// auth contract (key / totp / key+totp, per-process token, cookie, 421/429).
type fakeExec struct {
	mu          sync.Mutex
	required    bool
	mode        string
	key         string
	token       string
	cookie      string
	code        string
	srv         *httptest.Server
	authN       int
	seq         int
	notifySince string
}

func newFakeExec(t *testing.T, mode string, required bool) *fakeExec {
	f := &fakeExec{required: required, mode: mode, key: "k-0123456789abcdef", code: "123456"}
	f.token = "token-1"
	f.cookie = "ek_test.hmac"
	f.srv = httptest.NewServer(http.HandlerFunc(f.handle))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeExec) url() string { return f.srv.URL }

func (f *fakeExec) newTokenLocked() string {
	f.seq++
	f.token = "token-" + string(rune('1'+f.seq))
	return f.token
}

func (f *fakeExec) handle(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if r.Header.Get("Origin") != "" {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte("origin not allowed"))
		return
	}
	switch r.URL.Path {
	case "/healthz":
		writeJSON(w, 200, map[string]any{"ok": true})
		return
	case "/api/execution/auth":
		f.authN++
		if !f.required {
			writeJSON(w, 200, map[string]any{"ok": true, "token": f.token, "accessRequired": false})
			return
		}
		keyHdr := r.Header.Get(HeaderKey)
		var body struct {
			TOTP string `json:"totp"`
		}
		_ = json.NewDecoder(r.Body).Decode(&body)
		// Existing cookie session with no key header.
		if keyHdr == "" && cookieMatches(r, f.cookie) {
			writeJSON(w, 200, map[string]any{"ok": true, "token": f.token, "accessRequired": true})
			return
		}
		switch f.mode {
		case "key":
			if keyHdr == f.key {
				http.SetCookie(w, &http.Cookie{Name: CookieName, Value: f.cookie, Path: "/", MaxAge: 3600, HttpOnly: true})
				writeJSON(w, 200, map[string]any{"ok": true, "token": f.token, "accessRequired": true})
				return
			}
		case "key+totp":
			if keyHdr == f.key {
				if body.TOTP == "" {
					writeJSON(w, 401, map[string]any{"ok": false, "code": "totp_required", "mode": "key+totp", "error": "需要动态密码"})
					return
				}
				if body.TOTP == f.code {
					http.SetCookie(w, &http.Cookie{Name: CookieName, Value: f.cookie, Path: "/", MaxAge: 3600, HttpOnly: true})
					writeJSON(w, 200, map[string]any{"ok": true, "token": f.token, "accessRequired": true})
					return
				}
				writeJSON(w, 401, map[string]any{"ok": false, "code": "totp_invalid", "error": "动态码不正确或已过期"})
				return
			}
		case "totp":
			if keyHdr == "" && body.TOTP == f.code {
				http.SetCookie(w, &http.Cookie{Name: CookieName, Value: f.cookie, Path: "/", MaxAge: 3600, HttpOnly: true})
				writeJSON(w, 200, map[string]any{"ok": true, "token": f.token, "accessRequired": true})
				return
			}
		}
		writeJSON(w, 401, map[string]any{"ok": false, "code": "access_key_required", "error": "需要连接密钥"})
		return
	}

	// Everything else is guarded: access (cookie / plain key) then token.
	if f.required {
		keyHdr := r.Header.Get(HeaderKey)
		authorized := false
		if keyHdr == "" {
			authorized = cookieMatches(r, f.cookie)
		} else if f.mode == "key" && keyHdr == f.key {
			authorized = true
		}
		if !authorized {
			writeJSON(w, 401, map[string]any{"ok": false, "code": "access_key_required", "error": "需要连接密钥"})
			return
		}
	}
	if r.Header.Get(HeaderToken) != f.token {
		writeJSON(w, 403, map[string]any{"ok": false, "error": "控制口令无效"})
		return
	}
	switch r.URL.Path {
	case "/api/execution/overview":
		if r.URL.Query().Get("etag") == "e1" {
			writeJSON(w, 200, map[string]any{"ok": true, "unchanged": true, "etag": "e1", "host": map[string]any{"name": "书房电脑", "system": "desk", "custom": true}})
			return
		}
		writeJSON(w, 200, map[string]any{
			"ok": true, "etag": "e1", "mode": "default", "settingsVersion": 3,
			"host":     map[string]any{"name": "书房电脑", "system": "desk", "custom": true},
			"exists":   true,
			"selected": "c1",
			"projects": []map[string]any{{
				"key": "p1", "name": "proj", "sessions": []map[string]any{{"id": "c1", "title": "会话一", "running": true, "updatedAt": 10}},
			}},
			"active": []map[string]any{{"id": "c1", "title": "会话一", "running": true, "updatedAt": 10}},
		})
	case "/api/execution/live":
		writeJSON(w, 200, map[string]any{
			"ok": true, "etag": "l1", "host": map[string]any{"name": "书房电脑", "system": "desk", "custom": true},
			"conversationId": "c1", "exists": true,
			"live":         map[string]any{"state": "waiting", "label": "等待客户端响应"},
			"interactions": []map[string]any{{"interactionId": "i1", "kind": "ask_question"}},
		})
	case "/api/execution/notifications":
		f.notifySince = r.URL.Query().Get("since")
		writeJSON(w, 200, map[string]any{
			"ok": true, "now": 1790000000000, "cursor": "1789999998500",
			"host": map[string]any{"name": "书房电脑", "system": "desk", "custom": true},
			"pending": []map[string]any{{
				"interactionId": "turn-1:q-1", "kind": "exec_approval", "conversationId": "c1",
				"conversationTitle": "修复登录", "projectName": "demo/proj", "subagent": true,
				"operation": "shell", "command": "npm run build",
				"botId": "b1", "botName": "issue 值班",
			}},
			"events": []map[string]any{{
				"id": "run-1:completed", "type": "done", "runId": "run-1", "conversationId": "c1",
				"title": "修复登录", "projectName": "demo/proj", "at": 1789999990000,
				"botId": "b1", "botName": "issue 值班",
			}},
			"active": []map[string]any{{
				"conversationId": "c1", "conversationTitle": "修复登录", "projectName": "demo/proj",
				"state": "tool", "label": "等待客户端返回工具结果",
				"tools": []string{"Shell"}, "startedAt": 1789999991000,
			}},
		})
	default:
		http.NotFound(w, r)
	}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func cookieMatches(r *http.Request, want string) bool {
	ck, err := r.Cookie(CookieName)
	return err == nil && ck.Value == want
}

func TestKeyModeAuthAndRequests(t *testing.T) {
	f := newFakeExec(t, "key", true)
	c, err := New(Config{BaseURL: f.url(), AuthMode: AuthKey})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	// No key and no cookie: needs auth.
	if _, err := c.Overview(ctx, ""); !IsNeedsAuth(err) {
		t.Fatalf("Overview without credentials error = %v, want 401", err)
	}
	res, err := c.Auth(ctx, f.key, "")
	if err != nil {
		t.Fatalf("Auth: %v", err)
	}
	if res.Token == "" || res.CookieValue != f.cookie || !res.AccessRequired {
		t.Fatalf("Auth result = %+v", res)
	}
	ov, err := c.Overview(ctx, "")
	if err != nil {
		t.Fatalf("Overview: %v", err)
	}
	if ov.Host.Name != "书房电脑" || !ov.Host.Custom || ov.RunningCount() != 1 || ov.ETag != "e1" {
		t.Fatalf("Overview = %+v", ov)
	}
	// ETag hit keeps host on the unchanged response.
	ov2, err := c.Overview(ctx, "e1")
	if err != nil || !ov2.Unchanged || ov2.Host.Name != "书房电脑" {
		t.Fatalf("Overview etag = %+v err=%v", ov2, err)
	}
	rec, ok := c.Cookie()
	if !ok || rec.Value != f.cookie || rec.Origin != OriginOf(f.url()) || rec.ExpiresAt == 0 {
		t.Fatalf("Cookie = %+v ok=%v", rec, ok)
	}
}

func TestNotificationsFeed(t *testing.T) {
	f := newFakeExec(t, "key", true)
	c, err := New(Config{BaseURL: f.url(), AuthMode: AuthKey})
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := c.Auth(ctx, f.key, ""); err != nil {
		t.Fatalf("Auth: %v", err)
	}
	feed, err := c.Notifications(ctx, "")
	if err != nil {
		t.Fatalf("Notifications: %v", err)
	}
	if feed.Cursor != "1789999998500" || feed.Host.Name != "书房电脑" {
		t.Fatalf("feed = %+v", feed)
	}
	if len(feed.Pending) != 1 {
		t.Fatalf("pending = %+v", feed.Pending)
	}
	p := feed.Pending[0]
	if p.Kind != "exec_approval" || p.ConversationID != "c1" || p.ConversationTitle != "修复登录" || p.ProjectName != "demo/proj" || !p.Subagent || p.Operation != "shell" || p.Command != "npm run build" {
		t.Fatalf("pending item = %+v", p)
	}
	if p.BotID != "b1" || p.BotName != "issue 值班" {
		t.Fatalf("pending bot fields = %+v", p)
	}
	if len(feed.Events) != 1 || feed.Events[0].ID != "run-1:completed" || feed.Events[0].Type != "done" || feed.Events[0].RunID != "run-1" || feed.Events[0].At != 1789999990000 {
		t.Fatalf("events = %+v", feed.Events)
	}
	if feed.Events[0].BotID != "b1" || feed.Events[0].BotName != "issue 值班" || feed.Events[0].AutomationName != "" {
		t.Fatalf("event bot fields = %+v", feed.Events[0])
	}
	if !feed.ActiveSupported || len(feed.Active) != 1 {
		t.Fatalf("active = %+v supported=%v", feed.Active, feed.ActiveSupported)
	}
	if a := feed.Active[0]; a.ConversationID != "c1" || a.ConversationTitle != "修复登录" || a.ProjectName != "demo/proj" || a.State != "tool" || a.Label != "等待客户端返回工具结果" || len(a.Tools) != 1 || a.Tools[0] != "Shell" || a.StartedAt != 1789999991000 {
		t.Fatalf("active item = %+v", a)
	}
	f.mu.Lock()
	baselineSince := f.notifySince
	f.mu.Unlock()
	if baselineSince != "" {
		t.Fatalf("baseline since = %q, want empty", baselineSince)
	}
	if _, err := c.Notifications(ctx, feed.Cursor); err != nil {
		t.Fatalf("Notifications with cursor: %v", err)
	}
	f.mu.Lock()
	since := f.notifySince
	f.mu.Unlock()
	if since != "1789999998500" {
		t.Fatalf("since = %q", since)
	}
}

// The feed's active field only exists from bridge 0.3.84: a missing field
// (an older bridge) must read as "not supported", not as "nothing runs".
func TestNotifyFeedActiveFieldPresence(t *testing.T) {
	var older NotifyFeed
	if err := json.Unmarshal([]byte(`{"ok":true,"pending":[],"events":[]}`), &older); err != nil {
		t.Fatal(err)
	}
	if older.ActiveSupported || older.Active != nil {
		t.Fatalf("older feed = %+v supported=%v", older.Active, older.ActiveSupported)
	}
	var empty NotifyFeed
	if err := json.Unmarshal([]byte(`{"ok":true,"pending":[],"events":[],"active":[]}`), &empty); err != nil {
		t.Fatal(err)
	}
	if !empty.ActiveSupported || len(empty.Active) != 0 {
		t.Fatalf("empty active feed = %+v supported=%v", empty.Active, empty.ActiveSupported)
	}
	var full NotifyFeed
	if err := json.Unmarshal([]byte(`{"ok":true,"active":[{"conversationId":"c1","state":"model","model":"Opus","tools":[],"startedAt":7}]}`), &full); err != nil {
		t.Fatal(err)
	}
	if !full.ActiveSupported || len(full.Active) != 1 || full.Active[0].State != "model" || full.Active[0].Model != "Opus" || full.Active[0].StartedAt != 7 {
		t.Fatalf("full = %+v", full)
	}
}

// Bot mode extends the feed with optional Bot fields and bot_done / bot_failed
// event types (a synthesized Bot event carries an id like botrun:<runId>). An
// older bridge omits them and must still decode cleanly.
func TestNotifyFeedBotFields(t *testing.T) {
	var feed NotifyFeed
	if err := json.Unmarshal([]byte(`{
		"ok": true, "now": 1790000000000, "cursor": "1789999998500",
		"pending": [
			{"interactionId": "i-bot", "kind": "ask_question", "conversationId": "c-bot", "conversationTitle": "Home Chat", "question": "要使用哪种方案？", "questionCount": 2, "botId": "b1", "botName": "issue 值班"}
		],
		"events": [
			{"id": "botrun:r-1", "type": "bot_done", "runId": "r-1", "conversationId": "c-bot", "title": "Home Chat", "at": 100, "botId": "b1", "botName": "issue 值班", "automationName": "Issue 巡检"},
			{"id": "run-2:failed", "type": "bot_failed", "runId": "r-2", "conversationId": "c-bot", "title": "Home Chat", "at": 200, "failure": "gateway: HTTP 401", "botId": "b1", "botName": "issue 值班", "automationName": "Issue 巡检"},
			{"id": "run-3:completed", "type": "done", "runId": "run-3", "conversationId": "c-bot", "title": "Home Chat", "at": 300, "botId": "b1", "botName": "issue 值班"}
		],
		"active": []
	}`), &feed); err != nil {
		t.Fatal(err)
	}
	if len(feed.Pending) != 1 {
		t.Fatalf("bot pending = %+v", feed.Pending)
	}
	if p := feed.Pending[0]; p.BotID != "b1" || p.BotName != "issue 值班" || p.Question != "要使用哪种方案？" || p.QuestionCount != 2 || p.ConversationTitle != "Home Chat" {
		t.Fatalf("bot pending item = %+v", p)
	}
	if len(feed.Events) != 3 {
		t.Fatalf("bot events = %+v", feed.Events)
	}
	if done := feed.Events[0]; done.ID != "botrun:r-1" || done.Type != "bot_done" || done.RunID != "r-1" || done.ConversationID != "c-bot" || done.BotID != "b1" || done.BotName != "issue 值班" || done.AutomationName != "Issue 巡检" {
		t.Fatalf("bot done event = %+v", done)
	}
	if failed := feed.Events[1]; failed.Type != "bot_failed" || failed.RunID != "r-2" || failed.Failure != "gateway: HTTP 401" || failed.BotID != "b1" || failed.BotName != "issue 值班" || failed.AutomationName != "Issue 巡检" {
		t.Fatalf("bot failed event = %+v", failed)
	}
	if manual := feed.Events[2]; manual.Type != "done" || manual.BotID != "b1" || manual.BotName != "issue 值班" || manual.AutomationName != "" {
		t.Fatalf("manual bot event = %+v", manual)
	}

	// An older bridge without Bot fields decodes to the zero values.
	var older NotifyFeed
	if err := json.Unmarshal([]byte(`{
		"ok": true,
		"pending": [{"interactionId": "i-1", "kind": "exec_approval", "conversationId": "c1"}],
		"events": [{"id": "run-1:completed", "type": "done", "runId": "run-1", "conversationId": "c1"}]
	}`), &older); err != nil {
		t.Fatal(err)
	}
	if older.Pending[0].BotID != "" || older.Pending[0].BotName != "" {
		t.Fatalf("older pending = %+v", older.Pending[0])
	}
	if older.Events[0].BotID != "" || older.Events[0].BotName != "" || older.Events[0].AutomationName != "" {
		t.Fatalf("older event = %+v", older.Events[0])
	}
}

func TestTOTPModes(t *testing.T) {
	ctx := context.Background()

	t.Run("key+totp", func(t *testing.T) {
		f := newFakeExec(t, "key+totp", true)
		c, _ := New(Config{BaseURL: f.url(), AuthMode: AuthKeyTOTP})
		_, err := c.Auth(ctx, f.key, "")
		ae, ok := AsAPIError(err)
		if !ok || ae.Code != "totp_required" || ae.Mode != "key+totp" {
			t.Fatalf("Auth without code = %v", err)
		}
		if msg := FriendlyError(err); !strings.Contains(msg, "动态密码") {
			t.Fatalf("FriendlyError = %q", msg)
		}
		_, err = c.Auth(ctx, f.key, "000000")
		ae, ok = AsAPIError(err)
		if !ok || ae.Code != "totp_invalid" || !ae.NeedsAuth() {
			t.Fatalf("Auth wrong code = %v", err)
		}
		res, err := c.Auth(ctx, f.key, f.code)
		if err != nil || res.CookieValue != f.cookie {
			t.Fatalf("Auth ok = %+v err=%v", res, err)
		}
		// Normal requests must not send the key header for a totp-bound key.
		orig := f.srv.Config.Handler
		f.srv.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.URL.Path != "/api/execution/auth" && r.Header.Get(HeaderKey) != "" {
				t.Errorf("key header sent on %s for totp-bound key", r.URL.Path)
			}
			orig.ServeHTTP(w, r)
		})
		if _, err := c.Overview(ctx, ""); err != nil {
			t.Fatalf("Overview: %v", err)
		}
	})

	t.Run("totp only", func(t *testing.T) {
		f := newFakeExec(t, "totp", true)
		c, _ := New(Config{BaseURL: f.url(), AuthMode: AuthTOTP})
		// No cookie, no code: cannot sign in silently.
		if _, err := c.Overview(ctx, ""); !IsNeedsAuth(err) {
			t.Fatalf("Overview error = %v, want 401", err)
		}
		if _, err := c.Auth(ctx, "", f.code); err != nil {
			t.Fatalf("Auth: %v", err)
		}
		if _, err := c.Overview(ctx, ""); err != nil {
			t.Fatalf("Overview: %v", err)
		}
		// A new client with the persisted cookie signs in silently.
		rec, _ := c.Cookie()
		c2, _ := New(Config{BaseURL: f.url(), AuthMode: AuthTOTP, CookieValue: rec.Value, CookieExpires: rec.Expires(), CookieOrigin: rec.Origin})
		if _, err := c2.Overview(ctx, ""); err != nil {
			t.Fatalf("Overview with persisted cookie: %v", err)
		}
	})
}

func TestTokenRotationReauthenticates(t *testing.T) {
	ctx := context.Background()
	f := newFakeExec(t, "key", true)
	c, _ := New(Config{BaseURL: f.url(), AuthMode: AuthKey, Key: f.key})
	if _, err := c.Overview(ctx, ""); err != nil {
		t.Fatalf("first Overview: %v", err)
	}
	// Simulate the execution service restarting: new per-process token.
	f.mu.Lock()
	f.token = "token-after-restart"
	f.mu.Unlock()
	if _, err := c.Overview(ctx, ""); err != nil {
		t.Fatalf("Overview after token rotation: %v", err)
	}
	// Same for a totp-bound machine using its cookie session only.
	f2 := newFakeExec(t, "totp", true)
	c2, _ := New(Config{BaseURL: f2.url(), AuthMode: AuthTOTP})
	if _, err := c2.Auth(ctx, "", f2.code); err != nil {
		t.Fatal(err)
	}
	f2.mu.Lock()
	f2.token = "token-after-restart"
	f2.mu.Unlock()
	if _, err := c2.Overview(ctx, ""); err != nil {
		t.Fatalf("totp Overview after token rotation: %v", err)
	}
}

func TestRevokedCredentialsNeedAuth(t *testing.T) {
	ctx := context.Background()
	f := newFakeExec(t, "key", true)
	c, _ := New(Config{BaseURL: f.url(), AuthMode: AuthKey, Key: f.key})
	if _, err := c.Overview(ctx, ""); err != nil {
		t.Fatal(err)
	}
	// Key rotated and cookie no longer accepted.
	f.mu.Lock()
	f.key = "k-rotated"
	f.cookie = "ek_new.hmac"
	f.mu.Unlock()
	_, err := c.Overview(ctx, "")
	if !IsNeedsAuth(err) {
		t.Fatalf("Overview after revoke error = %v, want 401", err)
	}
	if msg := FriendlyError(err); !strings.Contains(msg, "连接密钥") {
		t.Fatalf("FriendlyError = %q", msg)
	}
}

func TestErrorClassification(t *testing.T) {
	ctx := context.Background()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/healthz":
			w.WriteHeader(421)
			_, _ = w.Write([]byte("misdirected request"))
		case "/api/execution/auth":
			writeJSON(w, 200, map[string]any{"ok": true, "token": "t", "accessRequired": false})
		case "/api/execution/overview":
			w.Header().Set("Retry-After", "30")
			writeJSON(w, 429, map[string]any{"ok": false, "error": "尝试过于频繁，请稍后再试"})
		default:
			writeJSON(w, 503, map[string]any{"ok": false, "error": "读取访问控制配置失败，请稍后重试"})
		}
	}))
	defer srv.Close()
	c, _ := New(Config{BaseURL: srv.URL, AuthMode: AuthKey})
	err := c.Healthz(ctx)
	ae, ok := AsAPIError(err)
	if !ok || ae.Status != 421 {
		t.Fatalf("Healthz err = %v", err)
	}
	if msg := FriendlyError(err); !strings.Contains(msg, "地址未被服务端允许") {
		t.Fatalf("FriendlyError(421) = %q", msg)
	}
	_, err = c.Overview(ctx, "")
	ae, ok = AsAPIError(err)
	if !ok || ae.Status != 429 || ae.RetryAfter != 30 || !IsRateLimited(err) {
		t.Fatalf("Overview 429 = %#v err=%v", ae, err)
	}
	if msg := FriendlyError(err); !strings.Contains(msg, "30 秒") {
		t.Fatalf("FriendlyError(429) = %q", msg)
	}
	_, err = c.Live(ctx, "c1", "")
	ae, ok = AsAPIError(err)
	if !ok || ae.Status != 503 {
		t.Fatalf("Live 503 = %#v err=%v", ae, err)
	}
}

func TestLiveWaiting(t *testing.T) {
	ctx := context.Background()
	f := newFakeExec(t, "key", true)
	c, _ := New(Config{BaseURL: f.url(), AuthMode: AuthKey, Key: f.key})
	live, err := c.Live(ctx, "c1", "")
	if err != nil {
		t.Fatal(err)
	}
	if !live.Waiting() || len(live.Interactions) != 1 || live.Live.State != "waiting" {
		t.Fatalf("Live = %+v", live)
	}
}

func TestUnchangedOverviewKeepsData(t *testing.T) {
	ctx := context.Background()
	f := newFakeExec(t, "key", true)
	c, _ := New(Config{BaseURL: f.url(), AuthMode: AuthKey, Key: f.key})
	ov, err := c.Overview(ctx, "")
	if err != nil || len(ov.Active) != 1 {
		t.Fatalf("Overview = %+v err=%v", ov, err)
	}
	ov2, err := c.Overview(ctx, ov.ETag)
	if err != nil || !ov2.Unchanged || len(ov2.Active) != 0 {
		t.Fatalf("Unchanged overview should be empty: %+v err=%v", ov2, err)
	}
}

func TestCookieRecordExpiry(t *testing.T) {
	now := time.Now()
	if (CookieRecord{}).Expired(now) != true {
		t.Fatal("empty cookie must be expired")
	}
	future := CookieRecord{Value: "v", ExpiresAt: now.Add(time.Hour).UnixMilli()}
	if future.Expired(now) {
		t.Fatal("future cookie should not be expired")
	}
	past := CookieRecord{Value: "v", ExpiresAt: now.Add(-time.Hour).UnixMilli()}
	if !past.Expired(now) {
		t.Fatal("past cookie should be expired")
	}
	var err error
	_, err = New(Config{BaseURL: "not a url"})
	if err == nil {
		t.Fatal("expected invalid URL error")
	}
	_ = errors.Is(err, context.Canceled)
}
