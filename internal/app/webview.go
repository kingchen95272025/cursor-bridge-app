package app

import (
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/kingchen95272025/cursor-bridge-app/internal/bridgeclient"
)

// machinePage is the machine currently shown as an embedded WebView inside the
// root native-UI window.
//
// Why an embedded WebView instead of a pushed web window: on Android, Mygo's
// back handling pops a pushed window before the page's own history (see
// Navigation.back in the Mygo host), which would close the machine page even
// when the page has a modal or an in-page pane to go back from. An embedded
// WebView inside the single root window lets us handle the system back
// ourselves: if the page can go back (page history: modals, list -> detail),
// call Page.GoBack(); otherwise return to the machine list.
type machinePage struct {
	id      string
	name    string
	baseURL string
	origin  string
	web     *mygo.WebView
}

// openMachine shows a machine's own remote-control page (with ?shell=1) in the
// root window. The page is untrusted in Mygo terms: it gets no Go bindings and
// needs explicit handlers for permissions, downloads and navigation.
func (a *App) openMachine(id string) {
	a.mu.Lock()
	repo := a.repo
	home := a.home
	a.mu.Unlock()
	if repo == nil || home == nil {
		return
	}
	m, ok := repo.Get(id)
	if !ok {
		return
	}
	web, err := home.NewWebView(mygo.WebViewOptions{})
	if err != nil {
		a.flash("打开页面失败：" + err.Error())
		return
	}
	mp := &machinePage{
		id:      id,
		name:    m.DisplayName(),
		baseURL: m.BaseURL,
		origin:  bridgeclient.OriginOf(m.BaseURL),
		web:     web,
	}
	a.configureMachinePage(mp, m)
	a.mu.Lock()
	prev := a.machineView
	a.machineView = mp
	a.mu.Unlock()
	if prev != nil && prev.web != nil {
		go prev.web.Destroy()
	}
	if err := web.Page().LoadURL(bridgeclient.PageURL(m.BaseURL)); err != nil {
		a.closeMachine()
		a.flash("打开页面失败：" + err.Error())
		return
	}
	home.Update(func() {})
}

func (a *App) configureMachinePage(mp *machinePage, m machineProfile) {
	pg := mp.web.Page()

	// Keep the app's own window title instead of letting the page's <title>
	// rename it.
	pg.OnPageTitleUpdated(func(e *mygo.TitleEvent) { e.PreventDefault() })

	// Seed the session cookie obtained by the shell's own login (if any) so
	// the page skips its login gate. If it is stale the page shows its own
	// access gate as a fallback.
	if rec, ok := a.webCookieFor(m); ok {
		host := bridgeclient.HostNameOf(m.BaseURL)
		if host != "" {
			_ = mygo.Cookies.Set(mygo.Cookie{
				Name:     bridgeclient.CookieName,
				Value:    rec.Value,
				Domain:   host,
				Path:     "/",
				Expires:  rec.Expires(),
				Secure:   bridgeclient.IsHTTPS(m.BaseURL),
				HTTPOnly: true,
				SameSite: mygo.CookieSameSiteLax,
			})
		}
	}

	// Microphone (and camera) for the page's voice input / voice call, only
	// for this machine's origin. Mygo still asks Android for RECORD_AUDIO /
	// CAMERA at runtime the first time.
	pg.SetPermissionHandler(func(req mygo.PermissionRequest) bool {
		if bridgeclient.OriginOf(req.Origin) != mp.origin {
			return false
		}
		for _, p := range req.Permissions {
			switch p {
			case mygo.PermissionMicrophone, mygo.PermissionCamera:
			default:
				return false
			}
		}
		return true
	})

	// Let downloads go to the default Downloads directory (an untrusted page
	// downloads nothing without a listener).
	pg.OnWillDownload(func(e *mygo.DownloadEvent) {})

	// The page opens no windows; refuse window.open instead of leaving the
	// page.
	pg.SetWindowOpenHandler(func(req mygo.WindowOpenRequest) *mygo.WindowOptions {
		return nil
	})

	// Keep navigation inside the machine's origin (the page itself is
	// same-origin; a stray external link is blocked instead of replacing the
	// remote-control page).
	pg.OnWillNavigate(func(e *mygo.NavigateEvent) {
		raw := strings.TrimSpace(e.URL)
		if raw == "" {
			return
		}
		lower := strings.ToLower(raw)
		if strings.HasPrefix(lower, "about:") || strings.HasPrefix(lower, "data:") || strings.HasPrefix(lower, "blob:") {
			return
		}
		if bridgeclient.OriginOf(raw) != mp.origin {
			e.PreventDefault()
		}
	})

	// After a navigation finishes, pick up a session cookie the page may have
	// obtained from its own login gate.
	pg.OnDidFinishLoad(func() {
		go a.syncCookieFromWebView(mp.id, m.BaseURL)
	})
}

// webCookieFor returns the saved cookie of a machine when it is still valid
// and belongs to the machine's current origin.
func (a *App) webCookieFor(m machineProfile) (bridgeclient.CookieRecord, bool) {
	a.mu.Lock()
	repo := a.repo
	a.mu.Unlock()
	if repo == nil {
		return bridgeclient.CookieRecord{}, false
	}
	rec, ok := repo.Cookie(m.ID)
	if !ok || rec.Value == "" || rec.Expired(time.Now()) {
		return bridgeclient.CookieRecord{}, false
	}
	if rec.Origin != "" && rec.Origin != bridgeclient.OriginOf(m.BaseURL) {
		return bridgeclient.CookieRecord{}, false
	}
	return rec, true
}

// handleMachineBack handles the system back / Escape while a machine page is
// open: go back in the page's history when it has one (closing its modal or
// returning from a conversation to its list), otherwise return to the machine
// list.
func (a *App) handleMachineBack() {
	a.mu.Lock()
	mp := a.machineView
	a.mu.Unlock()
	if mp == nil || mp.web == nil {
		return
	}
	pg := mp.web.Page()
	if pg.CanGoBack() {
		pg.GoBack()
		return
	}
	a.closeMachine()
}

// closeMachine closes the machine page (destroying its WebView) and returns to
// the machine list.
func (a *App) closeMachine() {
	a.mu.Lock()
	mp := a.machineView
	a.machineView = nil
	home := a.home
	a.mu.Unlock()
	if mp != nil && mp.web != nil {
		go mp.web.Destroy()
	}
	if home != nil {
		home.Update(func() {})
	}
	a.startRefresh(false)
}

// readWebViewCookie reads the bridge session cookie for a machine address from
// the shared WebView cookie store (Mygo's default session). It is used to
// learn the cookie after the user signs in inside the page.
func readWebViewCookie(baseURL string) (bridgeclient.CookieRecord, bool) {
	origin := bridgeclient.OriginOf(baseURL)
	if origin == "" {
		return bridgeclient.CookieRecord{}, false
	}
	cookies, err := mygo.Cookies.List(mygo.CookieFilter{
		URL:  strings.TrimRight(baseURL, "/") + "/",
		Name: bridgeclient.CookieName,
	})
	if err != nil {
		return bridgeclient.CookieRecord{}, false
	}
	for _, ck := range cookies {
		if ck.Name != bridgeclient.CookieName || ck.Value == "" {
			continue
		}
		rec := bridgeclient.CookieRecord{Value: ck.Value, Origin: origin}
		if !ck.Expires.IsZero() {
			rec.ExpiresAt = ck.Expires.UnixMilli()
		}
		if rec.Expired(time.Now()) {
			continue
		}
		return rec, true
	}
	return bridgeclient.CookieRecord{}, false
}

// syncCookieFromWebView saves the WebView's session cookie for a machine and
// hands it to the runtime client so status polling and the page share the same
// session.
func (a *App) syncCookieFromWebView(id, baseURL string) {
	rec, ok := readWebViewCookie(baseURL)
	if !ok {
		return
	}
	a.mu.Lock()
	repo := a.repo
	rt := a.runtimes[id]
	a.mu.Unlock()
	if repo == nil {
		return
	}
	_ = repo.SetCookie(id, rec)
	if rt != nil && rt.client != nil {
		rt.client.SetCookie(rec)
	}
}

// clearWebViewCookie deletes the bridge session cookie for an address from
// the shared WebView cookie store (used when removing a machine).
func clearWebViewCookie(baseURL string) {
	host := bridgeclient.HostNameOf(baseURL)
	if host == "" {
		return
	}
	_ = mygo.Cookies.Delete(mygo.Cookie{
		Name:   bridgeclient.CookieName,
		Domain: host,
		Path:   "/",
	})
}
