package app

import (
	"context"
	"errors"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/kingchen95272025/cursor-bridge-app/internal/bridgeclient"
	"github.com/kingchen95272025/cursor-bridge-app/internal/profiles"
)

// runtimeMachine is the in-memory state for one machine while the app runs.
type runtimeMachine struct {
	client  *bridgeclient.Client
	baseURL string
	mode    bridgeclient.AuthMode
	etag    string

	status     string
	lastErr    string
	active     int
	waiting    int
	checkedAt  time.Time
	retryAfter time.Time
	busy       bool
}

// machineItem is one row of the machine list.
type machineItem struct {
	Machine   profiles.Machine
	Status    string
	LastError string
	Active    int
	Waiting   int
	IsDefault bool
}

const (
	refreshTimeout     = 15 * time.Second
	refreshMinGap      = 4 * time.Second
	refreshConcurrency = 4
)

// startRefresh refreshes all machines in the background (no-op when a refresh
// is already running).
func (a *App) startRefresh(force bool) {
	a.mu.Lock()
	if a.refreshing {
		a.mu.Unlock()
		return
	}
	a.refreshing = true
	home := a.home
	a.mu.Unlock()
	go func() {
		a.refreshAll(force)
		if home != nil {
			home.Update(func() {
				a.mu.Lock()
				a.refreshing = false
				a.lastRefresh = time.Now()
				a.mu.Unlock()
				a.refresh.Refreshing = false
			})
		} else {
			a.mu.Lock()
			a.refreshing = false
			a.mu.Unlock()
		}
	}()
}

func (a *App) refreshAll(force bool) {
	a.mu.Lock()
	repo := a.repo
	a.mu.Unlock()
	if repo == nil {
		return
	}
	machines := repo.List()
	sem := make(chan struct{}, refreshConcurrency)
	var wg sync.WaitGroup
	for _, m := range machines {
		if a.suspended.Load() {
			break
		}
		wg.Add(1)
		sem <- struct{}{}
		go func(m profiles.Machine) {
			defer wg.Done()
			defer func() { <-sem }()
			a.refreshOne(m, force)
		}(m)
	}
	wg.Wait()
}

func (a *App) refreshOne(m profiles.Machine, force bool) {
	now := time.Now()
	a.mu.Lock()
	rt := a.ensureRuntimeLocked(m)
	if rt == nil || rt.client == nil {
		a.mu.Unlock()
		return
	}
	if rt.busy {
		a.mu.Unlock()
		return
	}
	if !force && !rt.checkedAt.IsZero() && now.Sub(rt.checkedAt) < refreshMinGap {
		a.mu.Unlock()
		return
	}
	if !force && rt.retryAfter.After(now) {
		a.mu.Unlock()
		return
	}
	rt.busy = true
	rt.checkedAt = now
	client := rt.client
	etag := rt.etag
	repo := a.repo
	home := a.home
	a.mu.Unlock()

	ctx, cancel := context.WithTimeout(context.Background(), refreshTimeout)
	defer cancel()

	// Pick up a session cookie set by a WebView login for this machine.
	if rec, ok := readWebViewCookie(m.BaseURL); ok {
		client.SetCookie(rec)
		_ = repo.SetCookie(m.ID, rec)
	}

	ov, err := client.Overview(ctx, etag)
	if err != nil {
		status, message, retry := classifyStatus(m, err, now)
		_ = repo.MarkStatus(m.ID, status, message, bridgeclient.Host{}, 0)
		a.finishRefresh(m.ID, status, message, -1, "", retry)
		if home != nil {
			home.Update(func() {})
		}
		return
	}

	host := ov.Host
	active := -1
	newETag := ""
	if !ov.Unchanged {
		newETag = ov.ETag
		active = len(ov.Active)
	}
	seen := time.Now().UnixMilli()
	_ = repo.MarkStatus(m.ID, profiles.StatusOnline, "", host, seen)
	a.finishRefresh(m.ID, profiles.StatusOnline, "", active, newETag, time.Time{})
	if home != nil {
		home.Update(func() {})
	}
}

// finishRefresh applies a refresh outcome to the runtime map. active of -1
// keeps the previous value; newETag == "" keeps the previous ETag. The waiting
// count is maintained by the notification feed (pollNotifyMachine).
func (a *App) finishRefresh(id, status, message string, active int, newETag string, retryAfter time.Time) {
	a.mu.Lock()
	defer a.mu.Unlock()
	rt := a.runtimes[id]
	if rt == nil {
		return
	}
	rt.busy = false
	rt.status = status
	rt.lastErr = message
	if active >= 0 {
		rt.active = active
	}
	if newETag != "" {
		rt.etag = newETag
	}
	rt.retryAfter = retryAfter
}

// classifyStatus maps a client error to a machine status and a short message.
func classifyStatus(m profiles.Machine, err error, now time.Time) (status, message string, retryAfter time.Time) {
	var ae *bridgeclient.APIError
	if errors.As(err, &ae) {
		switch ae.Status {
		case 429:
			secs := ae.RetryAfter
			if secs < 15 {
				secs = 15
			}
			return profiles.StatusRateLimited, bridgeclient.FriendlyError(err), now.Add(time.Duration(secs) * time.Second)
		case 401:
			msg := bridgeclient.FriendlyError(err)
			if m.AuthMode.NeedsTOTP() && (ae.Code == "access_key_required" || ae.Code == "totp_required" || ae.Code == "totp_invalid") {
				msg = "登录已失效，请重新验证（输入连接密钥或动态密码）"
			}
			return profiles.StatusNeedsAuth, msg, time.Time{}
		case 403:
			return profiles.StatusNeedsAuth, bridgeclient.FriendlyError(err), time.Time{}
		case 421:
			return profiles.StatusOffline, bridgeclient.FriendlyError(err), time.Time{}
		default:
			return profiles.StatusOffline, bridgeclient.FriendlyError(err), time.Time{}
		}
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return profiles.StatusOffline, "连接超时，请检查网络与地址", time.Time{}
	}
	var ne net.Error
	if errors.As(err, &ne) && ne.Timeout() {
		return profiles.StatusOffline, "连接超时，请检查网络与地址", time.Time{}
	}
	msg := strings.TrimSpace(err.Error())
	if msg == "" {
		msg = "无法连接"
	}
	if len(msg) > 160 {
		msg = msg[:160]
	}
	return profiles.StatusOffline, "无法连接：" + msg, time.Time{}
}
