package bridgeclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	maxResponseBytes = 16 << 20
	defaultTimeout   = 20 * time.Second
)

// Config configures a Client for one machine.
type Config struct {
	// BaseURL is a normalized machine address (see NormalizeBaseURL).
	BaseURL string
	// AuthMode is the machine's saved login mode.
	AuthMode AuthMode
	// Key is the saved connection key (key / key+totp modes). Empty for
	// totp-only machines.
	Key string
	// Cookie fields hold a persisted bridge_exec_session cookie. The cookie
	// is only injected when CookieOrigin matches BaseURL's origin (or is
	// empty).
	CookieValue   string
	CookieExpires time.Time
	CookieOrigin  string
	// HTTPClient is optional; its Transport/Timeout are reused with a
	// private cookie jar. The default has a 20s timeout.
	HTTPClient *http.Client
}

// Client talks to one machine's execution service. It is safe for concurrent
// use; token refresh is serialized.
type Client struct {
	base   *url.URL
	origin string
	mode   AuthMode
	http   *http.Client
	jar    http.CookieJar

	mu        sync.Mutex
	key       string
	token     string
	cookieExp time.Time // expiration of the bridge_exec_session cookie in the jar
}

// New creates a client. BaseURL must already be normalized (or is normalized
// here allowing http, since callers validate the user-facing policy).
func New(cfg Config) (*Client, error) {
	baseStr, err := NormalizeBaseURL(cfg.BaseURL, true)
	if err != nil {
		return nil, err
	}
	base, err := url.Parse(baseStr)
	if err != nil {
		return nil, err
	}
	jar, err := cookiejar.New(nil)
	if err != nil {
		return nil, err
	}
	mode := cfg.AuthMode
	if !mode.Valid() {
		mode = AuthKey
	}
	c := &Client{
		base:   base,
		origin: OriginOf(baseStr),
		mode:   mode,
		jar:    jar,
		key:    strings.TrimSpace(cfg.Key),
	}
	hc := cfg.HTTPClient
	if hc == nil {
		hc = &http.Client{Timeout: defaultTimeout}
	}
	timeout := hc.Timeout
	if timeout <= 0 {
		timeout = defaultTimeout
	}
	c.http = &http.Client{
		Transport:     hc.Transport,
		CheckRedirect: hc.CheckRedirect,
		Timeout:       timeout,
		Jar:           jar,
	}
	if cfg.CookieValue != "" && (cfg.CookieOrigin == "" || cfg.CookieOrigin == c.origin) {
		expires := cfg.CookieExpires
		if expires.IsZero() || time.Now().Before(expires) {
			c.jar.SetCookies(base, []*http.Cookie{{
				Name:     CookieName,
				Value:    cfg.CookieValue,
				Path:     "/",
				Expires:  expires,
				HttpOnly: true,
				Secure:   base.Scheme == "https",
			}})
			c.cookieExp = expires
		}
	}
	return c, nil
}

// BaseURL returns the normalized base URL.
func (c *Client) BaseURL() string { return c.base.String() }

// Origin returns the scheme://host[:port] origin.
func (c *Client) Origin() string { return c.origin }

// Mode returns the auth mode.
func (c *Client) Mode() AuthMode { return c.mode }

// SetKey updates the saved connection key (used after editing a machine).
func (c *Client) SetKey(key string) {
	c.mu.Lock()
	c.key = strings.TrimSpace(key)
	c.mu.Unlock()
}

// HasKey reports whether a connection key is set.
func (c *Client) HasKey() bool {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.key != ""
}

// Token returns the current in-memory page token ("" when not signed in).
func (c *Client) Token() string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.token
}

// Cookie returns the current bridge_exec_session cookie from the jar.
func (c *Client) Cookie() (CookieRecord, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.cookieLocked()
}

func (c *Client) cookieLocked() (CookieRecord, bool) {
	cookies := c.jar.Cookies(c.base)
	for _, ck := range cookies {
		if ck.Name != CookieName {
			continue
		}
		rec := CookieRecord{Value: ck.Value, Origin: c.origin}
		switch {
		case !c.cookieExp.IsZero():
			rec.ExpiresAt = c.cookieExp.UnixMilli()
		case !ck.Expires.IsZero():
			rec.ExpiresAt = ck.Expires.UnixMilli()
		}
		return rec, true
	}
	return CookieRecord{}, false
}

// SetCookie injects a known bridge_exec_session cookie (for example synced
// from the WebView's cookie store) for this machine's origin.
func (c *Client) SetCookie(rec CookieRecord) {
	if rec.Value == "" || (rec.Origin != "" && rec.Origin != c.origin) {
		return
	}
	expires := rec.Expires()
	if !expires.IsZero() && time.Now().After(expires) {
		return
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.jar.SetCookies(c.base, []*http.Cookie{{
		Name:     CookieName,
		Value:    rec.Value,
		Path:     "/",
		Expires:  expires,
		HttpOnly: true,
		Secure:   c.base.Scheme == "https",
	}})
	c.cookieExp = expires
}

// ClearCookie drops the in-memory cookie (and the saved jar entry).
func (c *Client) ClearCookie() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.cookieExp = time.Time{}
	c.jar.SetCookies(c.base, []*http.Cookie{{
		Name:   CookieName,
		Value:  "",
		Path:   "/",
		MaxAge: -1,
	}})
}

// ClearSession drops the token and cookie (when the user removes credentials
// or switches address).
func (c *Client) ClearSession() {
	c.mu.Lock()
	c.token = ""
	c.mu.Unlock()
	c.ClearCookie()
}

// ResetForURL rebuilds the client's base URL (used after editing a machine).
// Existing token and cookie are dropped if the origin changed.
func (c *Client) ResetForURL(baseURL string, key string) error {
	baseStr, err := NormalizeBaseURL(baseURL, true)
	if err != nil {
		return err
	}
	base, err := url.Parse(baseStr)
	if err != nil {
		return err
	}
	newOrigin := OriginOf(baseStr)
	c.mu.Lock()
	defer c.mu.Unlock()
	changed := newOrigin != c.origin
	c.base = base
	c.origin = newOrigin
	c.key = strings.TrimSpace(key)
	if changed {
		c.token = ""
		c.cookieExp = time.Time{}
		jar, jerr := cookiejar.New(nil)
		if jerr == nil {
			c.jar = jar
			c.http.Jar = jar
		}
	}
	return nil
}

// Auth signs in explicitly with a connection key and/or a 6-digit dynamic code
// (or one-time recovery code). Empty fields fall back to the saved key.
//
// The server returns the per-process page token, and a bridge_exec_session
// cookie on success. The cookie is stored in the client's jar and returned in
// AuthResult so the caller can persist it in a secret store.
func (c *Client) Auth(ctx context.Context, key, totp string) (AuthResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	key = strings.TrimSpace(key)
	if key == "" {
		key = c.key
	}
	res, err := c.authenticateLocked(ctx, key, strings.TrimSpace(totp))
	if err != nil {
		return AuthResult{}, err
	}
	c.key = key
	return res, nil
}

// Logout expires the session cookie server-side and clears local state.
func (c *Client) Logout(ctx context.Context) error {
	req, err := c.newRequest(ctx, http.MethodPost, "/api/execution/auth/logout", nil, nil, false)
	if err != nil {
		return err
	}
	resp, body, err := c.send(req)
	if err != nil {
		return err
	}
	_ = body
	if resp.StatusCode >= 400 {
		return parseAPIError(resp, body)
	}
	c.ClearSession()
	return nil
}

// Healthz probes GET /healthz. It returns nil when the address is reachable
// and allowed by the server's Host allow-list; it does not authenticate.
func (c *Client) Healthz(ctx context.Context) error {
	req, err := c.newRequest(ctx, http.MethodGet, "/healthz", nil, nil, false)
	if err != nil {
		return err
	}
	resp, body, err := c.send(req)
	if err != nil {
		return err
	}
	if resp.StatusCode >= 400 {
		return parseAPIError(resp, body)
	}
	return nil
}

// Overview calls GET /api/execution/overview with an optional ETag.
func (c *Client) Overview(ctx context.Context, etag string) (Overview, error) {
	q := url.Values{}
	if etag != "" {
		q.Set("etag", etag)
	}
	var out Overview
	if err := c.do(ctx, http.MethodGet, "/api/execution/overview", q, nil, &out); err != nil {
		return Overview{}, err
	}
	return out, nil
}

// Live calls GET /api/execution/live for one conversation (empty conversation
// lets the server pick overview.selected).
func (c *Client) Live(ctx context.Context, conversation, etag string) (Live, error) {
	q := url.Values{}
	if conversation != "" {
		q.Set("conversation", conversation)
	}
	if etag != "" {
		q.Set("etag", etag)
	}
	var out Live
	if err := c.do(ctx, http.MethodGet, "/api/execution/live", q, nil, &out); err != nil {
		return Live{}, err
	}
	return out, nil
}

// Notifications calls GET /api/execution/notifications with the cursor the
// previous poll returned (empty for a baseline poll: the server then only
// reports the cursor and the current pending interactions).
func (c *Client) Notifications(ctx context.Context, since string) (NotifyFeed, error) {
	q := url.Values{}
	if since != "" {
		q.Set("since", since)
	}
	var out NotifyFeed
	if err := c.do(ctx, http.MethodGet, "/api/execution/notifications", q, nil, &out); err != nil {
		return NotifyFeed{}, err
	}
	return out, nil
}

// do sends an authenticated request, injects the page token, and retries once
// after re-authenticating when the per-process token went stale (403 控制口令无效,
// e.g. after the execution service restarted).
func (c *Client) do(ctx context.Context, method, path string, q url.Values, body, out any) error {
	if err := c.ensureToken(ctx); err != nil {
		return err
	}
	for attempt := 0; ; attempt++ {
		req, err := c.newRequest(ctx, method, path, q, body, true)
		if err != nil {
			return err
		}
		resp, respBody, err := c.send(req)
		if err != nil {
			return err
		}
		if resp.StatusCode == http.StatusForbidden && attempt == 0 && tokenInvalid(respBody) {
			c.mu.Lock()
			c.token = ""
			c.mu.Unlock()
			if err := c.ensureToken(ctx); err != nil {
				return err
			}
			continue
		}
		if resp.StatusCode >= 400 {
			return parseAPIError(resp, respBody)
		}
		if out != nil {
			if err := json.Unmarshal(respBody, out); err != nil {
				return fmt.Errorf("解析服务端响应失败: %w", err)
			}
		}
		return nil
	}
}

// ensureToken obtains a page token if none is cached: first with the cookie
// session, then (only for plain key mode) with the saved connection key.
// totp / key+totp machines without a valid cookie need a fresh dynamic code,
// so they surface as 401 access_key_required (needs_auth).
func (c *Client) ensureToken(ctx context.Context) error {
	c.mu.Lock()
	if c.token != "" {
		c.mu.Unlock()
		return nil
	}
	mode := c.mode
	key := c.key
	c.mu.Unlock()

	if _, err := c.authCookieOnly(ctx); err == nil {
		return nil
	} else if !IsNeedsAuth(err) {
		return err
	}
	if mode == AuthKey && key != "" {
		c.mu.Lock()
		_, err := c.authenticateLocked(ctx, key, "")
		c.mu.Unlock()
		return err
	}
	return &APIError{Status: http.StatusUnauthorized, Code: "access_key_required", Message: "需要连接密钥"}
}

func (c *Client) authCookieOnly(ctx context.Context) (AuthResult, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	// Do not send the key header here: on a totp-bound key the server only
	// accepts the cookie session when no key header is present.
	return c.authenticateLocked(ctx, "", "")
}

// authenticateLocked performs POST /api/execution/auth. Caller holds c.mu.
func (c *Client) authenticateLocked(ctx context.Context, key, totp string) (AuthResult, error) {
	payload := map[string]string{}
	if totp != "" {
		payload["totp"] = totp
	}
	raw, err := json.Marshal(payload)
	if err != nil {
		return AuthResult{}, err
	}
	// The key header is only meaningful for key / key+totp modes.
	sendKey := key
	if c.mode == AuthTOTP {
		sendKey = ""
	}
	req, err := buildRequest(ctx, *c.base, http.MethodPost, "/api/execution/auth", nil, raw)
	if err != nil {
		return AuthResult{}, err
	}
	if sendKey != "" {
		req.Header.Set(HeaderKey, sendKey)
	}
	resp, body, err := c.send(req)
	if err != nil {
		return AuthResult{}, err
	}
	if resp.StatusCode >= 400 {
		return AuthResult{}, parseAPIError(resp, body)
	}
	var parsed struct {
		OK             bool   `json:"ok"`
		Token          string `json:"token"`
		AccessRequired bool   `json:"accessRequired"`
		Code           string `json:"code"`
		Error          string `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return AuthResult{}, fmt.Errorf("解析登录响应失败: %w", err)
	}
	if !parsed.OK || parsed.Token == "" {
		return AuthResult{}, &APIError{Status: resp.StatusCode, Code: parsed.Code, Message: parsed.Error}
	}
	c.token = parsed.Token
	res := AuthResult{Token: parsed.Token, AccessRequired: parsed.AccessRequired}
	for _, ck := range resp.Cookies() {
		if ck.Name != CookieName {
			continue
		}
		res.CookieValue = ck.Value
		switch {
		case !ck.Expires.IsZero():
			res.CookieExpires = ck.Expires
		case ck.MaxAge > 0:
			res.CookieExpires = time.Now().Add(time.Duration(ck.MaxAge) * time.Second)
		}
		// Make sure the jar has the cookie even if a custom transport did
		// not process Set-Cookie (the standard jar already stored it).
		if _, ok := c.cookieLocked(); !ok {
			c.jar.SetCookies(c.base, []*http.Cookie{{
				Name:     ck.Name,
				Value:    ck.Value,
				Path:     "/",
				Expires:  res.CookieExpires,
				HttpOnly: true,
				Secure:   c.base.Scheme == "https",
			}})
		}
		break
	}
	if res.CookieValue == "" {
		if rec, ok := c.cookieLocked(); ok {
			res.CookieValue = rec.Value
			res.CookieExpires = rec.Expires()
		}
	}
	c.cookieExp = res.CookieExpires
	return res, nil
}

func (c *Client) newRequest(ctx context.Context, method, path string, q url.Values, body any, withAuth bool) (*http.Request, error) {
	var raw []byte
	if body != nil {
		var err error
		raw, err = json.Marshal(body)
		if err != nil {
			return nil, err
		}
	}
	c.mu.Lock()
	key := c.key
	token := c.token
	mode := c.mode
	base := *c.base
	c.mu.Unlock()
	req, err := buildRequest(ctx, base, method, path, q, raw)
	if err != nil {
		return nil, err
	}
	if withAuth {
		if token != "" {
			req.Header.Set(HeaderToken, token)
		}
		// Only plain key mode may send the key header on ordinary requests:
		// for totp / key+totp keys the server ignores the cookie when a key
		// header is present and requires the code again.
		if mode == AuthKey && key != "" {
			req.Header.Set(HeaderKey, key)
		}
	}
	return req, nil
}

func buildRequest(ctx context.Context, base url.URL, method, path string, q url.Values, raw []byte) (*http.Request, error) {
	u := base
	u.Path = path
	u.RawPath = ""
	u.Fragment = ""
	u.RawQuery = ""
	if len(q) > 0 {
		u.RawQuery = q.Encode()
	}
	var reader io.Reader
	if raw != nil {
		reader = bytes.NewReader(raw)
	}
	req, err := http.NewRequestWithContext(ctx, method, u.String(), reader)
	if err != nil {
		return nil, err
	}
	if raw != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Accept", "application/json")
	return req, nil
}

func (c *Client) send(req *http.Request) (*http.Response, []byte, error) {
	resp, err := c.http.Do(req)
	if err != nil {
		if errors.Is(err, context.Canceled) {
			return nil, nil, err
		}
		return nil, nil, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
	if err != nil {
		return nil, nil, err
	}
	if len(body) > maxResponseBytes {
		return nil, nil, errors.New("服务端响应过大")
	}
	return resp, body, nil
}

func tokenInvalid(body []byte) bool {
	// 403 {ok:false, error:'控制口令无效'} — the per-process token is stale.
	if bytes.Contains(body, []byte("控制口令无效")) {
		return true
	}
	// Tolerate an English/structured variant.
	var payload struct {
		Code string `json:"code"`
	}
	if json.Unmarshal(body, &payload) == nil && payload.Code == "token_invalid" {
		return true
	}
	return false
}

// RetryAfterSeconds parses a Retry-After header; kept for callers that want to
// reuse the helper without importing net/http themselves.
func RetryAfterSeconds(v string) int {
	n, _ := strconv.Atoi(strings.TrimSpace(v))
	return n
}
