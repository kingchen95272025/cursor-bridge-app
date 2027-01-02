package app

import (
	"context"
	"encoding/json"
	"fmt"
	"net/url"
	"strings"
	"sync"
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
	// bg is the background last set on the web view (its empty-page color
	// until the page paints); guarded by App.mu.
	bg string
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
	if repo == nil {
		return
	}
	m, ok := repo.Get(id)
	if !ok {
		return
	}
	// Remember the device the user opened last so the next launch returns to
	// it (Repo.StartupID); a notification deep link counts as opening it.
	a.rememberLastUsedMachine(id)
	if home == nil {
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
		} else {
			// The page navigated in place; the freshness check starts over.
			a.pageRefresh.mark(time.Now().UnixMilli())
		}
		return
	}
	// Every page load gets these document-start scripts:
	//  1. the saved shell session cookie (so opening a device does not ask to
	//     sign in again),
	//  1b. the page's background painted before its stylesheet loads: the page
	//     declares <meta name="color-scheme" content="light dark">, so under a
	//     dark system theme the web view's first canvas is dark (#121212)
	//     until the page applies its own (saved, light) theme — the dark flash
	//     while the page loads. The rule has no !important and the page's own
	//     :root background / inline colorScheme replace it once applied, and
	//  2. the safe-area source: the embedded WebView fills the whole screen
	//     and an Android WebView reports env(safe-area-inset-*) as 0, so the
	//     host pushes the covered room in window.__mygoSafeArea and this
	//     script re-appends the page's stylesheet with each env() replaced by
	//     that value — the page's header and dock keep clear of the bars, and
	//  3. the shell-mode "back to device list" hook the page's sidebar entry
	//     calls (window.__bridgeShellOpenDeviceList()).
	// Paint the window (the areas around the embedded web view, under the
	// system bars included) and the web view's own empty-page background with
	// the execution page's last known background before it loads: opening a
	// device must not flash the native shell's color (dark under a dark system
	// theme) or a white web view while the page renders. syncPageBackground
	// aligns both with the page's real background once it paints.
	pageBg := a.machinePageBackground()
	a.setWindowBackground(pageBg)
	opts := mygo.WebViewOptions{BackgroundColor: pageBg}
	scripts := make([]string, 0, 5)
	if s := a.cookieSeedScript(m); s != "" {
		scripts = append(scripts, s)
	}
	scripts = append(scripts, bootBackgroundScript(pageBg))
	scripts = append(scripts, safeAreaBootScript())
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
		bg:      pageBg,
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
	// The document was just loaded from the server (the page's index HTML is
	// served no-store and its assets carry a version stamp), so it starts
	// fresh: restart the freshness-check throttle from now.
	a.pageRefresh.mark(time.Now().UnixMilli())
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

// bootBackgroundScript returns a document-start script that paints the page
// with the execution page's background, and tells the browser the matching
// color scheme, before the page's stylesheet loads. The page declares
// <meta name="color-scheme" content="light dark">, so under a dark system
// theme the web view draws its first canvas dark (#121212) until the page's
// own theme (its saved choice, light) is applied — a dark flash while the
// page loads. The injected rule carries no !important: the page's own :root
// background (higher specificity, loaded later) and its inline colorScheme
// replace it as soon as they apply.
func bootBackgroundScript(bg string) string {
	hex := normalizeHexColor(bg)
	if hex == "" {
		hex = lightPageBackground
	}
	scheme := "light only"
	if hexIsDark(hex) {
		scheme = "dark"
	}
	return `(function(){function add(){if(document.getElementById("mygo-boot-bg"))return true;var d=document.documentElement;if(!d)return false;var st=document.createElement("style");st.id="mygo-boot-bg";st.textContent="html{background:` + hex + `;color-scheme:` + scheme + `}";(document.head||d).appendChild(st);return true;}if(!add()){try{new MutationObserver(function(m,o){if(add())o.disconnect();}).observe(document,{childList:true,subtree:true});}catch(e){}}})();`
}

// safeAreaBootScript returns a document-start script that lays the page's
// first screen out with the safe-area insets from the very first frame: the
// page's own stylesheet reads env(safe-area-inset-*), which an Android WebView
// reports as 0, so without this the header sits at the top edge and the dock
// at the bottom edge until safeAreaOverrideScript's copy of the stylesheet
// arrives (a second or more later on a slow link) and both jump into place.
// The header rows (topbar, sidebar head) and the composer dock take the insets
// from CSS variables filled from window.__mygoSafeArea; the override
// stylesheet, once it loads, carries the same rules with the same values.
func safeAreaBootScript() string {
	return `(function(){var extra=".cx-composer{background:var(--bg)!important;border-top-color:transparent!important;border-radius:0!important;padding-left:14px!important;padding-right:14px!important}.cx-composer-box{border-bottom-left-radius:36px!important;border-bottom-right-radius:36px!important}";function css(){var sa=window.__mygoSafeArea||{};var t=Number(sa.top);if(!(t>0))t=0;var b=Number(sa.bottom);if(!(b>0))b=0;return "html{--mygo-safe-top:"+t+"px;--mygo-safe-bottom:"+b+"px}"+".cx-topbar{padding-top:calc((6px + var(--mygo-safe-top)) / var(--cx-zoom, 1))!important}"+".cx-side-head{padding-top:calc((12px + var(--mygo-safe-top)) / var(--cx-zoom, 1))!important}"+".cx-composer{padding-bottom:calc((8px + var(--mygo-safe-bottom)) / var(--cx-zoom, 1))!important}"+extra;}var last="";function render(){if(!document.documentElement)return false;var c=css();if(c===last)return true;last=c;var st=document.getElementById("mygo-safe-boot");if(!st){st=document.createElement("style");st.id="mygo-safe-boot";(document.head||document.documentElement).appendChild(st);}st.textContent=c;return true;}window.addEventListener("mygo-safe-area",function(){render();});if(!render()){try{new MutationObserver(function(m,o){if(render())o.disconnect();}).observe(document,{childList:true,subtree:true});}catch(e){}}})();`
}

// safeAreaOverrideScript returns a document-start script that gives the page
// the room the system's bars cover, which an Android WebView does not report
// through env(safe-area-inset-*): the embedded web view now fills the whole
// screen (see WebWindow.insetsChanged in the mygo host patch), so the page's
// own safe-area paddings are what keep its header clear of the status bar and
// its dock clear of the gesture bar. The host tells the page those insets in
// window.__mygoSafeArea (DIPs; pushed on every insets change and navigation).
//
// The script re-appends the page's stylesheet with each env() replaced by the
// matching value from window.__mygoSafeArea (same rules, later in the
// cascade), and re-renders it whenever the host pushes new insets (keyboard,
// rotation). The appended composer rules keep the outer dock strip on the
// page background, drop its top edge, and give the input card large bottom
// corners so they nest inside the phone's rounded display corners; the dock's
// bottom padding stays the page's own (8px + the bottom inset).
//
// The stylesheet is fetched from the same versioned URL the page itself links
// (the bridge's index HTML stamps its /execution.css link with ?v=<stamp>) and
// with cache:"no-store": a bare /execution.css fetch with force-cache could be
// answered from an older cached copy, letting stale rules override the newly
// deployed stylesheet. Without a stamped link it falls back to a timestamp
// query so the request still bypasses caches.
func safeAreaOverrideScript() string {
	return `(function(){var raw="",started=false,extra=".cx-composer{background:var(--bg)!important;border-top-color:transparent!important;border-radius:0!important;padding-left:14px!important;padding-right:14px!important}.cx-composer-box{border-bottom-left-radius:36px!important;border-bottom-right-radius:36px!important}";function safeCss(css){var sa=window.__mygoSafeArea||{};var px=function(k){var v=Number(sa[k]);return (isFinite(v)&&v>0?v:0)+"px";};var v={top:px("top"),right:px("right"),bottom:px("bottom"),left:px("left")};return css.replace(/env\(\s*safe-area-inset-(top|right|bottom|left)[^)]*\)/g,function(_,k){return v[k];});}var last="";function render(){if(!raw)return;var c=safeCss(raw)+extra;if(c===last)return;last=c;var st=document.getElementById("mygo-safe-override");if(!st){st=document.createElement("style");st.id="mygo-safe-override";var host=document.head||document.documentElement;if(!host)return;host.appendChild(st);}st.textContent=c;}function go(){if(started)return;started=true;var q="";try{var link=document.querySelector('link[href*="execution.css"]');var m=link?/[?&]v=([^&#]*)/.exec(link.getAttribute("href")||""):null;if(m&&m[1])q="v="+m[1]+"&";}catch(e){}fetch("/execution.css?"+q+"ts="+Date.now(),{cache:"no-store"}).then(function(r){return r.ok?r.text():"";}).then(function(css){raw=css;render();}).catch(function(){});}window.addEventListener("mygo-safe-area",render);function start(){if(started)return;if(!document.documentElement){document.addEventListener("DOMContentLoaded",start,{once:true});return;}go();}if(document.readyState==="loading")document.addEventListener("DOMContentLoaded",start,{once:true});else start();window.addEventListener("load",start,{once:true});})();`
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
// A transparent body background (the document before its stylesheet paints:
// rgba(0, 0, 0, 0)) is not a color and answers "" — reading it as #000000 made
// the window and the system bar areas turn black while the page loaded.
const pageBackgroundExpr = `(() => { try { const root = document.documentElement; const bg = getComputedStyle(root).getPropertyValue("--bg").trim(); if (/^#[0-9a-fA-F]{6}$/.test(bg)) return bg; const m = getComputedStyle(document.body).backgroundColor.match(/\d+/g); if (!m || m.length < 3) return ""; if (m.length >= 4 && +m[3] === 0) return ""; return "#" + m.slice(0, 3).map(n => (+n).toString(16).padStart(2, "0")).join(""); } catch (e) { return ""; } })()`

// syncPageBackground aligns the window background (and with it the Android
// status/navigation bar areas) and the web view's own empty-page background
// to the open page's background color, so the system bars and any moment
// without page content (a reload, a theme switch) share one color instead of
// flashing. The color is also remembered for the next page open / launch.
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
	hex := ""
	if s, ok := v.(string); ok {
		hex = normalizeHexColor(s)
	}
	if hex == "" {
		return
	}
	a.mu.Lock()
	if a.machineView != mp {
		a.mu.Unlock()
		return
	}
	needWeb := mp.bg != hex
	needWin := a.bgColor != hex
	if needWeb {
		mp.bg = hex
	}
	a.mu.Unlock()
	if !needWeb && !needWin {
		return
	}
	if needWin {
		a.rememberPageBackground(hex)
		a.setWindowBackground(hex)
	}
	if needWeb {
		_ = mp.web.SetBackgroundColor(hex)
	}
}

// watchPageBackground follows the page's background while it stays open: the
// page can switch its own light/dark theme (for example from its display
// settings) without navigating. Its tick also re-checks the page's front-end
// assets now and then (see schedulePageRefresh), which covers an app that
// stayed in the foreground across a bridge deployment and a snapshot restore
// that delivered no lifecycle event at all.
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
		a.schedulePageRefresh(pageRefreshIdleGap)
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

// rememberLastUsedMachine persists the device just opened so the next launch
// returns to it (Repo.StartupID). Best effort: a failed write keeps the
// previous record.
func (a *App) rememberLastUsedMachine(id string) {
	if id == "" {
		return
	}
	a.mu.Lock()
	repo := a.repo
	a.mu.Unlock()
	if repo == nil {
		return
	}
	_ = repo.SetLastUsedID(id)
}

// ---------- page freshness on resume / snapshot restore ----------

const (
	// pageRefreshResumeGap is how long the wall clock must have moved on
	// since the last check before returning to the app checks the open device
	// page for newer front-end assets.
	pageRefreshResumeGap = 30 * time.Second
	// pageRefreshIdleGap is how often the page watcher re-checks the open
	// device page while it stays in the foreground (for example across a
	// bridge deployment that happened while the app was open).
	pageRefreshIdleGap = 5 * time.Minute
	// pageRefreshTimeout bounds the in-page freshness probe (the HTML fetch
	// included).
	pageRefreshTimeout = 8 * time.Second
)

// pageRefreshGate throttles the page freshness check. It compares the wall
// clock (Unix milliseconds) instead of a monotonic elapsed time: after an
// emulator snapshot restore the wall clock jumps forward while a monotonic
// clock may not, and that jump is exactly when a stale page has to be
// noticed.
type pageRefreshGate struct {
	mu     sync.Mutex
	lastMs int64
}

// pageCheckDue reports whether a check is due at nowMs for a minimum
// wall-clock gap of gapMs: a missing last time (first use), a clock that
// moved backwards, or the gap elapsed.
func pageCheckDue(lastMs, nowMs, gapMs int64) bool {
	if lastMs <= 0 || nowMs < lastMs || gapMs <= 0 {
		return true
	}
	return nowMs-lastMs >= gapMs
}

// take reports whether a check is due at nowMs for a minimum wall-clock gap
// of gapMs and, when it is, marks nowMs as the last check.
func (g *pageRefreshGate) take(nowMs, gapMs int64) bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if !pageCheckDue(g.lastMs, nowMs, gapMs) {
		return false
	}
	g.lastMs = nowMs
	return true
}

// mark records nowMs as the moment the open page was loaded or reloaded
// fresh, resetting the throttle.
func (g *pageRefreshGate) mark(nowMs int64) {
	g.mu.Lock()
	g.lastMs = nowMs
	g.mu.Unlock()
}

// schedulePageRefresh checks the open device page for newer front-end assets
// in the background when the gate allows it. It is called when the app
// resumes (mygo.Power.OnResume), when the app becomes active again (an
// Activity resumed without a background transition, as after a snapshot
// restore saved with the app on screen, may deliver no resume at all), and
// from the page watcher's tick; those callers pass pageRefreshResumeGap or
// pageRefreshIdleGap. It is a no-op without an open device page or while the
// app is suspended.
//
// The check never reloads blindly: refreshStaleMachinePage runs an in-page
// probe that reloads only when the server serves newer assets and the page
// has no user state in progress. A freshly opened page is loaded from the
// server anyway (index HTML no-store, assets version-stamped), so a cold
// start needs no extra reload; openMachineTarget marks the gate instead.
func (a *App) schedulePageRefresh(gap time.Duration) {
	if a.suspended.Load() {
		return
	}
	a.mu.Lock()
	mp := a.machineView
	a.mu.Unlock()
	if mp == nil || mp.web == nil || mp.web.IsDestroyed() {
		return
	}
	if !a.pageRefresh.take(time.Now().UnixMilli(), gap.Milliseconds()) {
		return
	}
	go a.refreshStaleMachinePage(mp)
}

// refreshStaleMachinePage runs the in-page freshness probe and reloads the
// page when the server serves newer front-end assets than the loaded document
// and the page has no user state in progress. The probe (see
// pageFreshnessProbeScript) decides what "busy" means and only the "stale"
// verdict reloads; every other verdict leaves the page alone until the next
// due check.
func (a *App) refreshStaleMachinePage(mp *machinePage) {
	if mp == nil || mp.web == nil || mp.web.IsDestroyed() {
		return
	}
	pg := mp.web.Page()
	ctx, cancel := context.WithTimeout(context.Background(), pageRefreshTimeout)
	defer cancel()
	v, err := pg.EvalContext(ctx, pageFreshnessProbeScript())
	if err != nil || !pageFreshnessStale(v) {
		return
	}
	// The user may have left the page or switched devices while the probe
	// ran: only reload the page still on screen.
	a.mu.Lock()
	cur := a.machineView
	a.mu.Unlock()
	if cur != mp || mp.web == nil || mp.web.IsDestroyed() {
		return
	}
	pg.Reload()
	a.pageRefresh.mark(time.Now().UnixMilli())
}

// pageFreshnessStale reports whether the in-page probe asks for a reload.
// Only the exact "stale" verdict does; "fresh", "busy:…" and "error:…"
// leave the page alone.
func pageFreshnessStale(v any) bool {
	s, ok := v.(string)
	return ok && s == "stale"
}

// pageFreshnessProbeScript returns the in-page expression that decides
// whether the loaded document runs older front-end assets than the server
// serves now. It returns one short verdict string:
//
//	"stale"          the server's execution-ui.js / execution.css URLs differ
//	                 from the ones the loaded document uses
//	"fresh"          the loaded assets match what the server serves
//	"busy:<reason>"  a reload would lose user state: composer draft, focused
//	                 text field, pending attachments, voice input or call, a
//	                 running task, an open overlay or sidebar drawer, a page
//	                 still booting or loading, or a page shell it does not
//	                 know
//	"error:<reason>" the check could not decide (network failure, unexpected
//	                 markup)
//
// Only "stale" reloads. The page shell is the bridge execution page (another
// repository): its asset links carry a ?v=<version-size-mtime> stamp and its
// index HTML is served with Cache-Control: no-store, so comparing the
// path+query of the loaded script/link against a no-store fetch of "/" tells
// whether the loaded page is older than a deployment. An old page without a
// stamp differs from the stamped URL too, so it is refreshed as well. The
// fetch runs inside the page so it shares the page's origin, cookies and the
// host's allowed-Host rules.
func pageFreshnessProbeScript() string {
	return `(async () => {
  try {
    const app = document.getElementById('app');
    if (!app) return 'busy:unknown';
    if (app.dataset && app.dataset.booting) return 'busy:booting';
    if (document.readyState !== 'complete') return 'busy:loading';
    if (app.dataset && app.dataset.drawer === 'shown') return 'busy:drawer';
    const draft = (id) => { const el = document.getElementById(id); return Boolean(el && String(el.value || '').trim()); };
    if (draft('composerInput') || draft('composerFullscreenInput')) return 'busy:draft';
    const active = document.activeElement;
    if (active && (active.tagName === 'INPUT' || active.tagName === 'TEXTAREA' || active.isContentEditable)
        && active.id !== 'composerInput' && active.id !== 'composerFullscreenInput') return 'busy:editing';
    const attachments = (id) => { const el = document.getElementById(id); return Boolean(el && !el.hidden && el.childElementCount > 0); };
    if (attachments('composerAttachments') || attachments('composerFullscreenAttachments')) return 'busy:attachments';
    const shown = (id) => { const el = document.getElementById(id); return Boolean(el && !el.hidden); };
    if (shown('voiceCallPanel') || shown('voiceInputPanel')) return 'busy:voice';
    if (shown('composerStop')) return 'busy:running';
    const hs = history.state && typeof history.state === 'object' ? history.state : {};
    if (Number(hs.cxOverlayDepth || 0) > 0) return 'busy:overlay';
    const assetURL = (attr) => {
      if (!attr) return '';
      try { const u = new URL(attr, location.href); return u.pathname + u.search; } catch (e) { return ''; }
    };
    const jsEl = document.querySelector('script[src*="execution-ui.js"]');
    const cssEl = document.querySelector('link[href*="execution.css"]');
    const currentJs = assetURL(jsEl ? jsEl.getAttribute('src') : '');
    const currentCss = assetURL(cssEl ? cssEl.getAttribute('href') : '');
    if (!currentJs || !currentCss) return 'error:shell';
    const res = await fetch(location.origin + '/', {cache: 'no-store', credentials: 'same-origin'});
    if (!res.ok) return 'error:http';
    const html = await res.text();
    const latestJs = /(?:src|href)="([^"]*execution-ui\.js[^"]*)"/.exec(html);
    const latestCss = /(?:src|href)="([^"]*execution\.css[^"]*)"/.exec(html);
    if (!latestJs || !latestCss) return 'error:markup';
    const serverJs = assetURL(latestJs[1]);
    const serverCss = assetURL(latestCss[1]);
    if (!serverJs || !serverCss) return 'error:markup';
    if (serverJs !== currentJs || serverCss !== currentCss) return 'stale';
    return 'fresh';
  } catch (e) {
    return 'error:exception';
  }
})()`
}

