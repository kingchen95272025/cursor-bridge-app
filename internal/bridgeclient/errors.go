// Package bridgeclient is the pure-Go client for the bridge execution service
// (control/execution-server.js, default port 3590). It has no Mygo or
// platform imports so it can be shared by the Android shell, a future desktop
// client and tests.
package bridgeclient

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"
	"strings"
)

// Header and cookie names used by the execution service
// (control/execution-server.js).
const (
	HeaderToken = "X-MagpieBridge-Token"
	HeaderKey   = "X-MagpieBridge-Key"
	CookieName  = "bridge_exec_session"
)

// AuthMode is how a connection key authenticates (lib/bridge-settings.js
// EXECUTION_AUTH_MODES).
type AuthMode string

const (
	AuthKey     AuthMode = "key"
	AuthTOTP    AuthMode = "totp"
	AuthKeyTOTP AuthMode = "key+totp"
)

// Valid reports whether m is one of the three server modes.
func (m AuthMode) Valid() bool {
	return m == AuthKey || m == AuthTOTP || m == AuthKeyTOTP
}

// NeedsKey reports whether the mode needs a connection key.
func (m AuthMode) NeedsKey() bool { return m == AuthKey || m == AuthKeyTOTP }

// NeedsTOTP reports whether the mode needs a 6-digit code (or recovery code).
func (m AuthMode) NeedsTOTP() bool { return m == AuthTOTP || m == AuthKeyTOTP }

// ParseAuthMode normalizes a stored/UI auth mode, defaulting to key.
func ParseAuthMode(s string) AuthMode {
	m := AuthMode(strings.TrimSpace(strings.ToLower(s)))
	if !m.Valid() {
		return AuthKey
	}
	return m
}

// Label returns the Chinese label shown in the app.
func (m AuthMode) Label() string {
	switch m {
	case AuthTOTP:
		return "仅动态密码"
	case AuthKeyTOTP:
		return "连接密钥 + 动态密码"
	default:
		return "连接密钥"
	}
}

// APIError is an error response from the execution service (or a plain-text
// 421 from the Host allow-list).
type APIError struct {
	Status     int
	Code       string
	Message    string
	RetryAfter int
	Mode       string
}

// Error returns the server's message (already Chinese and redacted by the
// server), or a fallback built from the status.
func (e *APIError) Error() string {
	if e == nil {
		return ""
	}
	if e.Message != "" {
		return e.Message
	}
	if e.Code != "" {
		return e.Code
	}
	if t := http.StatusText(e.Status); t != "" {
		return fmt.Sprintf("服务端返回 %d %s", e.Status, t)
	}
	return fmt.Sprintf("服务端返回 %d", e.Status)
}

// NeedsAuth reports whether the error means the user must enter a key or a
// dynamic code again.
func (e *APIError) NeedsAuth() bool { return e != nil && e.Status == http.StatusUnauthorized }

// RateLimited reports a 429 (too many failed attempts or too many streams).
func (e *APIError) RateLimited() bool { return e != nil && e.Status == http.StatusTooManyRequests }

// IsNeedsAuth reports whether err is a 401 from the execution service.
func IsNeedsAuth(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.NeedsAuth()
}

// IsRateLimited reports whether err is a 429.
func IsRateLimited(err error) bool {
	var ae *APIError
	return errors.As(err, &ae) && ae.RateLimited()
}

// AsAPIError returns the *APIError behind err, if any.
func AsAPIError(err error) (*APIError, bool) {
	var ae *APIError
	if errors.As(err, &ae) {
		return ae, true
	}
	return nil, false
}

// parseAPIError builds an APIError from a non-2xx response.
func parseAPIError(resp *http.Response, body []byte) *APIError {
	e := &APIError{Status: resp.StatusCode}
	var payload struct {
		Code    string `json:"code"`
		Error   string `json:"error"`
		Message string `json:"message"`
		Mode    string `json:"mode"`
	}
	if len(body) > 0 && body[0] == '{' {
		if err := json.Unmarshal(body, &payload); err == nil {
			e.Code = payload.Code
			e.Mode = payload.Mode
			if payload.Error != "" {
				e.Message = payload.Error
			} else if payload.Message != "" {
				e.Message = payload.Message
			}
		}
	}
	if e.Message == "" {
		text := strings.TrimSpace(string(body))
		if len(text) > 200 {
			text = text[:200]
		}
		// HTML error pages are not useful to show as-is.
		if strings.HasPrefix(text, "<") {
			text = ""
		}
		e.Message = text
	}
	if ra := strings.TrimSpace(resp.Header.Get("Retry-After")); ra != "" {
		if n, err := strconv.Atoi(ra); err == nil {
			e.RetryAfter = n
		}
	}
	return e
}
