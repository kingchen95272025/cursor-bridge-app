package app

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/kingchen95272025/cursor-bridge-app/internal/bridgeclient"
	"github.com/kingchen95272025/cursor-bridge-app/internal/profiles"
)

func TestParsePairingText(t *testing.T) {
	cases := []struct {
		in        string
		allowHTTP bool
		wantBase  string
		wantKey   string
		wantOK    bool
	}{
		{"https://cursor.example.com", false, "https://cursor.example.com", "", true},
		{"  https://cursor.example.com/  ", false, "https://cursor.example.com", "", true},
		{"https://cursor.example.com:8443/?theme=dark", false, "https://cursor.example.com:8443", "", true},
		{"https://cursor.example.com/#k=secret_key_12345678", false, "https://cursor.example.com", "secret_key_12345678", true},
		{"cursor.example.com", false, "https://cursor.example.com", "", true},
		{"http://192.168.1.5:3590", false, "", "", false},
		{"http://192.168.1.5:3590", true, "http://192.168.1.5:3590", "", true},
		{"http://127.0.0.1:13590/", true, "http://127.0.0.1:13590", "", true},
		{"not a url", false, "", "", false},
		{"", false, "", "", false},
		{"ftp://example.com", false, "", "", false},
		{"https://example.com/some/path", false, "", "", false},
	}
	for _, tc := range cases {
		base, key, ok := ParsePairingText(tc.in, tc.allowHTTP)
		if ok != tc.wantOK || base != tc.wantBase || key != tc.wantKey {
			t.Errorf("ParsePairingText(%q,%v) = (%q,%q,%v), want (%q,%q,%v)", tc.in, tc.allowHTTP, base, key, ok, tc.wantBase, tc.wantKey, tc.wantOK)
		}
	}
}

func TestAuthModeLabels(t *testing.T) {
	for _, m := range []bridgeclient.AuthMode{bridgeclient.AuthKey, bridgeclient.AuthTOTP, bridgeclient.AuthKeyTOTP} {
		if got := modeFromLabel(labelForMode(m)); got != m {
			t.Errorf("label round trip: %q -> %q", m, got)
		}
	}
	if got := modeFromLabel("unknown"); got != bridgeclient.AuthKey {
		t.Errorf("unknown mode = %q", got)
	}
}

func TestAuthFailureMessage(t *testing.T) {
	ae := &bridgeclient.APIError{Status: 401, Code: "access_key_required", Message: "需要连接密钥"}
	if got := authFailureMessage(bridgeclient.AuthTOTP, ae); !strings.Contains(got, "动态密码") {
		t.Errorf("totp message = %q", got)
	}
	if got := authFailureMessage(bridgeclient.AuthKeyTOTP, ae); !strings.Contains(got, "连接密钥和 6 位动态密码") {
		t.Errorf("key+totp message = %q", got)
	}
	if got := authFailureMessage(bridgeclient.AuthKey, ae); !strings.Contains(got, "连接密钥") {
		t.Errorf("key message = %q", got)
	}
	totpReq := &bridgeclient.APIError{Status: 401, Code: "totp_required", Mode: "key+totp", Message: "需要动态密码"}
	if got := authFailureMessage(bridgeclient.AuthKeyTOTP, totpReq); !strings.Contains(got, "动态密码") {
		t.Errorf("totp_required message = %q", got)
	}
}

func TestClassifyStatus(t *testing.T) {
	now := time.Unix(1000, 0)
	keyMachine := profiles.Machine{AuthMode: bridgeclient.AuthKey}
	totpMachine := profiles.Machine{AuthMode: bridgeclient.AuthKeyTOTP}

	status, msg, retry := classifyStatus(keyMachine, &bridgeclient.APIError{Status: 429, RetryAfter: 30, Message: "尝试过于频繁，请稍后再试"}, now)
	if status != profiles.StatusRateLimited || !retry.After(now) || !strings.Contains(msg, "30") {
		t.Errorf("429: status=%q msg=%q retry=%v", status, msg, retry)
	}
	status, _, _ = classifyStatus(keyMachine, &bridgeclient.APIError{Status: 429, RetryAfter: 1, Message: "x"}, now)
	if status != profiles.StatusRateLimited {
		t.Errorf("429 short retry status=%q", status)
	}
	status, msg, _ = classifyStatus(keyMachine, &bridgeclient.APIError{Status: 401, Code: "access_key_required", Message: "需要连接密钥"}, now)
	if status != profiles.StatusNeedsAuth || !strings.Contains(msg, "连接密钥") {
		t.Errorf("401 key: status=%q msg=%q", status, msg)
	}
	status, msg, _ = classifyStatus(totpMachine, &bridgeclient.APIError{Status: 401, Code: "access_key_required", Message: "需要连接密钥"}, now)
	if status != profiles.StatusNeedsAuth || !strings.Contains(msg, "重新验证") {
		t.Errorf("401 totp: status=%q msg=%q", status, msg)
	}
	status, msg, _ = classifyStatus(keyMachine, &bridgeclient.APIError{Status: 421, Message: "misdirected request"}, now)
	if status != profiles.StatusOffline || !strings.Contains(msg, "地址未被服务端允许") {
		t.Errorf("421: status=%q msg=%q", status, msg)
	}
	status, msg, _ = classifyStatus(keyMachine, errors.New("dial tcp: connection refused"), now)
	if status != profiles.StatusOffline || !strings.Contains(msg, "无法连接") {
		t.Errorf("network: status=%q msg=%q", status, msg)
	}
}

func TestRowSubtitleAndStatus(t *testing.T) {
	if statusText(profiles.StatusOnline) != "在线" || statusText(profiles.StatusNeedsAuth) != "需验证" || statusText("weird") != "未知" {
		t.Fatal("statusText mismatch")
	}
	m := profiles.Machine{Label: "书房电脑", BaseURL: "https://cursor.example.com", HostSystem: "desk"}
	it := machineItem{Machine: m, Status: profiles.StatusOffline, LastError: "连接超时"}
	if got := rowSubtitle(it); got != "连接超时" {
		t.Errorf("subtitle error = %q", got)
	}
	it.LastError = ""
	if got := rowSubtitle(it); !strings.Contains(got, "desk") || !strings.Contains(got, "cursor.example.com") {
		t.Errorf("subtitle normal = %q", got)
	}
}

func TestAutoSwitchAuthMode(t *testing.T) {
	// Key-only attempt on a key+totp key: the server names the real mode.
	next, hint, ok := autoSwitchAuthMode(bridgeclient.AuthKey, &bridgeclient.APIError{Status: 401, Code: "totp_required", Mode: "key+totp"})
	if !ok || next != bridgeclient.AuthKeyTOTP || !strings.Contains(hint, "动态密码") {
		t.Errorf("key+totp: next=%q hint=%q ok=%v", next, hint, ok)
	}
	// Key-only attempt on a totp-only key.
	next, _, ok = autoSwitchAuthMode(bridgeclient.AuthKey, &bridgeclient.APIError{Status: 401, Code: "totp_required", Mode: "totp"})
	if !ok || next != bridgeclient.AuthTOTP {
		t.Errorf("totp: next=%q ok=%v", next, ok)
	}
	// Totp-only attempt when no totp-only key is enabled.
	next, hint, ok = autoSwitchAuthMode(bridgeclient.AuthTOTP, &bridgeclient.APIError{Status: 401, Code: "totp_not_configured"})
	if !ok || next != bridgeclient.AuthKeyTOTP || !strings.Contains(hint, "连接密钥") {
		t.Errorf("not configured: next=%q hint=%q ok=%v", next, hint, ok)
	}
	// Other errors stay as they are.
	for _, tc := range []struct {
		mode bridgeclient.AuthMode
		err  error
	}{
		{bridgeclient.AuthKey, &bridgeclient.APIError{Status: 401, Code: "totp_invalid"}},
		{bridgeclient.AuthKeyTOTP, &bridgeclient.APIError{Status: 401, Code: "totp_required", Mode: "key+totp"}},
		{bridgeclient.AuthKey, &bridgeclient.APIError{Status: 429}},
		{bridgeclient.AuthKey, errors.New("network")},
	} {
		if _, _, ok := autoSwitchAuthMode(tc.mode, tc.err); ok {
			t.Errorf("unexpected switch for %s %v", tc.mode, tc.err)
		}
	}
	// totp_required without a usable mode: keep it a plain error.
	if _, _, ok := autoSwitchAuthMode(bridgeclient.AuthKey, &bridgeclient.APIError{Status: 401, Code: "totp_required"}); ok {
		t.Error("missing mode should not switch")
	}
}

func TestLocalOnlyEdit(t *testing.T) {
	existing := profiles.Machine{
		ID:         "m1",
		BaseURL:    "https://cursor.example.com",
		AuthMode:   bridgeclient.AuthKeyTOTP,
		Label:      "旧名字",
		HostName:   "host",
		LastStatus: profiles.StatusNeedsAuth,
	}
	base := func() editor {
		return editor{
			editID:      existing.ID,
			hasExisting: true,
			existing:    existing,
			existingKey: "saved_key",
			hasCookie:   false,
			url:         existing.BaseURL,
			modeCh:      labelForMode(existing.AuthMode),
			label:       "新名字",
			platformCh:  platformLabels[0],
		}
	}
	// 只改名称：地址/模式未变、未输入凭据 → 本地保存（无需动态密码）
	if e := base(); !e.localOnlyEdit(e.mode(), existing.BaseURL) {
		t.Fatal("label-only edit of a device with a saved key should save locally")
	}
	// 填写了动态密码：走验证流程
	e := base()
	e.totp = "123456"
	if e.localOnlyEdit(e.mode(), existing.BaseURL) {
		t.Fatal("typing a dynamic code must go through validation")
	}
	// 填写了连接密钥
	e = base()
	e.key = "new_key"
	if e.localOnlyEdit(e.mode(), existing.BaseURL) {
		t.Fatal("typing a new key must go through validation")
	}
	// 改了地址
	e = base()
	if e.localOnlyEdit(e.mode(), "https://other.example.com") {
		t.Fatal("address change must go through validation")
	}
	// 改了认证方式
	e = base()
	if e.localOnlyEdit(bridgeclient.AuthKey, existing.BaseURL) {
		t.Fatal("auth mode change must go through validation")
	}
	// 设备没有任何已保存凭据（清除了凭据）：必须重新验证
	e = base()
	e.existingKey = ""
	if e.localOnlyEdit(e.mode(), existing.BaseURL) {
		t.Fatal("a device without saved credentials must be validated")
	}
	// 仅动态密码设备、只有 cookie：允许本地保存
	e = base()
	e.existingKey = ""
	e.hasCookie = true
	if !e.localOnlyEdit(e.mode(), existing.BaseURL) {
		t.Fatal("a totp device with a saved cookie should save label-only edits locally")
	}
	// 新建设备不走本地保存
	e = base()
	e.hasExisting = false
	if e.localOnlyEdit(e.mode(), existing.BaseURL) {
		t.Fatal("a new device must never take the local-only path")
	}
}

func TestLocalEditMachineKeepsCredentialsAndStatus(t *testing.T) {
	saved := profiles.Machine{
		ID:         "m1",
		Label:      "旧名字",
		BaseURL:    "https://cursor.example.com",
		AuthMode:   bridgeclient.AuthKeyTOTP,
		Platform:   profiles.PlatformMac,
		HostName:   "host",
		HostSystem: "macOS",
		LastStatus: profiles.StatusNeedsAuth,
		LastError:  "需要动态密码",
	}
	got := localEditMachine(saved, "  新名字  ", profiles.PlatformWindows, "https://cursor.example.com")
	if got.Label != "新名字" || got.Platform != profiles.PlatformWindows {
		t.Fatalf("non-auth fields not applied: %+v", got)
	}
	if got.BaseURL != saved.BaseURL || got.AuthMode != saved.AuthMode || got.HostName != saved.HostName ||
		got.LastStatus != saved.LastStatus || got.LastError != saved.LastError {
		t.Fatalf("credentials/status fields changed: %+v", got)
	}
}
