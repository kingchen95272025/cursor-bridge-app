package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/kingchen95272025/cursor-bridge-app/internal/bridgeclient"
)

// shellDeviceListPath is the same-origin sentinel the shell-mode page's
// "back to device list" entry navigates to. The navigation is never sent:
// configureMachinePage's OnWillNavigate cancels it and closes the machine
// page (see shellDeviceListScript / isShellDeviceListNav).
const shellDeviceListPath = "/__bridge_shell__/device-list"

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
// root window. A notification tap uses openMachineTarget to land directly on
// one conversation.
func (a *App) openMachine(id string) { a.openMachineTarget(id, "") }

// openMachineTarget shows a machine's remote-control page, opened directly at
// one conversation when conversationID is set (?shell=1&conversation=<id>, the
// page's deep link: the page selects that conversation and its back gesture
// still returns to the list). The page is untrusted in Mygo terms: it gets no
// Go bindings and needs explicit handlers for permissions, downloads and
// navigation.
func (a *App) openMachineTarget(id, conversationID string) {
	a.mu.Lock()
	repo := a.repo
	home := a.home
	prev := a.machineView
	a.mu.Unlock()
	if repo == nil || home == nil {
		return
	}
	m, ok := repo.Get(id)
	if !ok {
		return
	}
	target := bridgeclient.PageURLWithConversation(m.BaseURL, conversationID)
	// The same device is already open: navigate that page in place instead of
	// rebuilding the WebView. A notification whose target is already on screen
	// (the same conversation, or the device home page for a multi-task live
	// notification) must not reload the page.
	if prev != nil && prev.id == id && prev.web != nil && !prev.web.IsDestroyed() {
		if samePageTarget(prev.web.Page().URL(), conversationID) {
			return
		}
		if err := prev.web.Page().LoadURL(target); err != nil {
			a.flash("打开页面失败：" + err.Error())
		}
		return
	}
	// Every page load gets these document-start scripts:
	//  1. the saved shell session cookie (so opening a device does not ask to
	//     sign in again),
	//  2. a safe-area neutralizer: Mygo's Android host keeps the embedded
	//     WebView itself inside the system bars, while the WebView still
	//     reports env(safe-area-inset-top/bottom) to the page, so the page's
	//     own safe-area paddings would be applied a second time (a blank band
	//     above its header and below the composer). The script fetches the
	//     page's stylesheet, replaces those env() values with 0px and appends
	//     the copy last, so the page fills the space it is actually given, and
	//  3. the shell-mode "back to device list" hook the page's sidebar entry
	//     calls (window.__bridgeShellOpenDeviceList()).
	opts := mygo.WebViewOptions{}
	scripts := make([]string, 0, 3)
	if s := a.cookieSeedScript(m); s != "" {
		scripts = append(scripts, s)
	}
	scripts = append(scripts, safeAreaOverrideScript())
	scripts = append(scripts, shellDeviceListScript())
	opts.Page.PreloadScript = strings.Join(scripts, "\n")
	web, err := home.NewWebView(opts)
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
	previous := a.machineView
	a.machineView = mp
	a.mu.Unlock()
	if previous != nil && previous.web != nil {
		go previous.web.Destroy()
	}
	if err := web.Page().LoadURL(target); err != nil {
		a.closeMachine()
		a.flash("打开页面失败：" + err.Error())
		return
	}
	// Paint the window/bars with the page's background color, and keep
	// following it while the page is open (the page can switch its own light
	// / dark theme without reloading).
	go a.syncPageBackground(mp)
	go a.watchPageBackground(mp)
	home.Update(func() {})
}

func (a *App) configureMachinePage(mp *machinePage, m machineProfile) {
	pg := mp.web.Page()

	// Keep the app's own window title instead of letting the page's <title>
	// rename it.
	pg.OnPageTitleUpdated(func(e *mygo.TitleEvent) { e.PreventDefault() })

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
		// The page's sidebar "back to device list" entry (shell mode) navigates
		// to the sentinel path; cancel it and return to the native device list
		// instead of requesting it.
		if isShellDeviceListNav(raw, mp.origin) {
			e.PreventDefault()
			go a.closeMachine()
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
	// obtained from its own login gate and align the window background with
	// the page's theme.
	pg.OnDidFinishLoad(func() {
		go a.syncCookieFromWebView(mp.id, m.BaseURL)
		go a.syncPageBackground(mp)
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

// cookieSeedScript builds a document-start script that sets the saved
// bridge_exec_session cookie (not HttpOnly) for the page's origin, so the page
// skips its login gate after the device was verified in the shell. The value
// is strictly validated and JSON-quoted, so only a cookie token can be
// injected.
func (a *App) cookieSeedScript(m machineProfile) string {
	rec, ok := a.webCookieFor(m)
	if !ok || !validCookieToken(rec.Value) {
		return ""
	}
	parts := []string{bridgeclient.CookieName + "=" + rec.Value, "Path=/", "SameSite=Lax"}
	if exp := rec.Expires(); !exp.IsZero() {
		secs := int(time.Until(exp).Seconds())
		if secs <= 0 {
			return ""
		}
		parts = append(parts, fmt.Sprintf("Max-Age=%d", secs))
	}
	if bridgeclient.IsHTTPS(m.BaseURL) {
		parts = append(parts, "Secure")
	}
	quoted, err := json.Marshal(strings.Join(parts, "; "))
	if err != nil {
		return ""
	}
	return fmt.Sprintf("(function(){try{if(!/(?:^|;\\s*)bridge_exec_session=/.test(document.cookie)){document.cookie=%s;}}catch(e){}})();", quoted)
}

// validCookieToken reports whether v is a plain cookie token (letters, digits
// and a few punctuation characters — what the execution service issues).
func validCookieToken(v string) bool {
	if v == "" || len(v) > 512 {
		return false
	}
	for _, r := range v {
		if !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' || r == '~') {
			return false
		}
	}
	return true
}

// safeAreaOverrideScript returns a document-start script that neutralizes the
// page's env(safe-area-inset-*) paddings: the embedded WebView is already laid
// out inside the system bars by Mygo, so the page's own safe-area padding
// would add a second blank band above the header and below the composer.
// It re-appends the page's stylesheet with those env() values replaced by
// 0px (same rules, later in the cascade), so the page fills the WebView.
// The appended composer rules keep the outer dock strip on the page
// background, keep the dock's bottom inset equal to its top inset, and give
// the input card large bottom corners so they nest inside the phone's
// rounded display corners.
func safeAreaOverrideScript() string {
	return `(function(){function apply(){function inject(css){if(!css||document.getElementById("mygo-safe-override"))return;var st=document.createElement("style");st.id="mygo-safe-override";var extra=".cx-composer{background:var(--bg)!important;border-top-color:transparent!important;border-radius:0!important;padding-left:14px!important;padding-right:14px!important;padding-bottom:8px!important}.cx-composer-box{border-bottom-left-radius:36px!important;border-bottom-right-radius:36px!important}";st.textContent=css.replace(/env\(\s*safe-area-inset-(?:top|right|bottom|left)[^)]*\)/g,"0px")+extra;var host=document.head||document.documentElement;if(host)host.appendChild(st);}function go(){if(!document.documentElement){document.addEventListener("DOMContentLoaded",go,{once:true});return;}fetch("/execution.css",{cache:"force-cache"}).then(function(r){return r.ok?r.text():"";}).then(inject).catch(function(){});}go();}if(document.readyState==="loading")document.addEventListener("DOMContentLoaded",apply,{once:true});else apply();window.addEventListener("load",apply,{once:true});})();`
}

// shellDeviceListScript returns the document-start script that exposes
// window.__bridgeShellOpenDeviceList() to the page. New execution pages
// (?shell=1) show their sidebar "back to device list" button only when this
// function exists and call it on click; it starts a same-origin navigation to
// shellDeviceListPath, which OnWillNavigate cancels and turns into
// closeMachine(). Older pages without the button ignore the hook, and pages
// under older app versions do not see it, so the button stays hidden.
func shellDeviceListScript() string {
	return `(function(){try{window.__bridgeShellOpenDeviceList=function(){location.href="` + shellDeviceListPath + `";};}catch(e){}})();`
}

// isShellDeviceListNav reports whether a main-frame navigation targets the
// samePageTarget reports whether rawURL already shows the requested target:
// the conversation detail when conversationID is set, or the device home page
// (no conversation parameter) when conversationID is empty. A notification
// tap that targets what is already on screen is a no-op instead of a reload.
func samePageTarget(rawURL, conversationID string) bool {
	if rawURL == "" {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	current := strings.TrimSpace(u.Query().Get("conversation"))
	if strings.TrimSpace(conversationID) == "" {
		return current == ""
	}
	return current == strings.TrimSpace(conversationID)
}

// shell's "back to device list" sentinel on the machine's own origin.
func isShellDeviceListNav(rawURL, origin string) bool {
	if origin == "" || bridgeclient.OriginOf(rawURL) != origin {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	return u.Path == shellDeviceListPath
}

// handleMachineBack handles the system back / Escape while a machine page is
// open.
//
// New pages (?shell=1) expose window.__bridgeShellBack(), which closes the top
// overlay, closes the sidebar drawer or returns from a conversation detail to
// the in-page list, answering true when it handled the back and false when the
// page is at its home with no overlay. Old pages (without the helper) are
// inspected through their history state: an open overlay, a conversation
// detail or the home guard entry means "go back in the page"; otherwise the
// machine page closes back to the machine list.
func (a *App) handleMachineBack() {
	a.mu.Lock()
	mp := a.machineView
	a.mu.Unlock()
	if mp == nil || mp.web == nil {
		return
	}
	pg := mp.web.Page()
	ctx, cancel := context.WithTimeout(context.Background(), 4*time.Second)
	defer cancel()

	v, err := pg.EvalContext(ctx, "typeof window.__bridgeShellBack === 'function' ? window.__bridgeShellBack() : null")
	if err == nil {
		if handled, ok := v.(bool); ok {
			if handled {
				return
			}
			a.closeMachine()
			return
		}
		// Old execution page (no __bridgeShellBack): decide from its history
		// state. A guard entry / overlay entry / detail pane means the page
		// has something to go back to; base home means return to the list.
		// Note: WebView.goBack() did not traverse same-document (pushState)
		// entries on the device, so trigger the page's own history.back().
		legacy, lerr := pg.EvalContext(ctx, `(() => { const s = history.state || {}; return !!(s.cxHomeGuard === true || Number(s.cxOverlayDepth || 0) > 0 || s.cxPane === 'detail'); })()`)
		if lerr == nil {
			if hasBack, ok := legacy.(bool); ok {
				if hasBack {
					_, _ = pg.EvalContext(ctx, "history.back(); true")
				} else {
					a.closeMachine()
				}
				return
			}
		}
	}
	// Fallback when script evaluation is unavailable: go back in the page's
	// history if it has one, else return to the machine list.
	if pg.CanGoBack() {
		_, _ = pg.EvalContext(ctx, "history.back(); true")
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
	a.bgColor = "" // force the next frame to repaint the window/bars background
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

// pageBackgroundExpr evaluates the page's background color (its --bg custom
// property, or the body background as a fallback) and returns it as #rrggbb.
const pageBackgroundExpr = `(() => { try { const root = document.documentElement; const bg = getComputedStyle(root).getPropertyValue("--bg").trim(); if (/^#[0-9a-fA-F]{6}$/.test(bg)) return bg; const m = getComputedStyle(document.body).backgroundColor.match(/\d+/g); if (!m || m.length < 3) return ""; return "#" + m.slice(0, 3).map(n => (+n).toString(16).padStart(2, "0")).join(""); } catch (e) { return ""; } })()`

// syncPageBackground aligns the window background (and with it the Android
// status/navigation bar areas) to the open page's background color, so the
// system bars blend into the page.
func (a *App) syncPageBackground(mp *machinePage) {
	if mp == nil || mp.web == nil || mp.web.IsDestroyed() {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	v, err := mp.web.Page().EvalContext(ctx, pageBackgroundExpr)
	if err != nil {
		return
	}
	if s, ok := v.(string); ok {
		a.setWindowBackground(s)
	}
}

// watchPageBackground follows the page's background while it stays open: the
// page can switch its own light/dark theme (for example from its display
// settings) without navigating.
func (a *App) watchPageBackground(mp *machinePage) {
	ticker := time.NewTicker(3 * time.Second)
	defer ticker.Stop()
	for range ticker.C {
		a.mu.Lock()
		cur := a.machineView
		a.mu.Unlock()
		if cur != mp {
			return
		}
		if mp.web == nil || mp.web.IsDestroyed() {
			return
		}
		a.syncPageBackground(mp)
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
