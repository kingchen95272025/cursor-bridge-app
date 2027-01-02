// Package app is the Mygo application: the native shell (machine list, add /
// edit, settings) plus per-machine WebView windows that load the bridge
// execution service's own remote-control page with ?shell=1.
package app

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/kingchen95272025/cursor-bridge-app/internal/app/livenotify"
	"github.com/kingchen95272025/cursor-bridge-app/internal/bridgeclient"
	"github.com/kingchen95272025/cursor-bridge-app/internal/profiles"
)

// machineProfile is the profiles.Machine type used by the app's webview glue.
type machineProfile = profiles.Machine

// App is the whole native shell state.
type App struct {
	mu sync.Mutex

	repo      *profiles.Repo
	runtimes  map[string]*runtimeMachine
	refreshMu sync.Mutex

	startupErr string // shown as a banner when loading the machine list failed

	// Root window and UI state (main thread; also written from Update).
	home        *mygo.Window
	machineView *machinePage // embedded machine WebView page, nil on the list
	pageRefresh pageRefreshGate
	tab         int
	refreshing  bool
	lastRefresh time.Time
	flashText   string
	flashUntil  time.Time

	// Modals on the root window.
	confirmDelete bool
	deleteID      string
	deleteLabel   string
	confirmClear  bool

	refresh ui.RefreshState

	// Settings page update check / download state (see update.go).
	update updateState

	// Release history page and release-notes reader (see release_view.go).
	releaseHistory       releaseHistoryState
	releaseHistoryScroll ui.ScrollState // history page scroll (main thread)
	releaseHistoryWin    *mygo.Window   // pushed history window, nil when closed
	releaseReader        *releaseReader // most recently opened notes reader
	updateNotesScroll    ui.ScrollState // scroll of the update card's notes box
	updateNotesTag       string         // release whose notes the scroll belongs to

	bgColor string // last window background color set (status/navigation bars follow it)

	// pageBg is the execution page's background last seen (its light or dark
	// theme), saved under pageBgPath and remembered across launches: opening a
	// device paints the window, the system bar areas and the web view's empty
	// page with it before the page's first frame, instead of the native
	// shell's (system-theme) color or a white web view flashing through.
	pageBg     string
	pageBgPath string

	suspended atomic.Bool
	stopCh    chan struct{}
	started   atomic.Bool

	// pendingNotifyOpen is the device a notification tap asked for before
	// Start finished (the tap launched the app); empty when none.
	pendingNotifyOpen atomic.Value

	// Device list drag reorder (sort mode, see list.go): whether the list is
	// in reorder mode, which card is being dragged, and each card's live
	// drag offset (Draggable needs one offset per card).
	sortMode    bool
	sortDragID  string
	sortOffsets map[string]*ui.Point

	// Device logos (logo.go): custom logo PNGs under userDataDir/logos,
	// decoded once and cached by machine id.
	logoDir   string
	logoMu    sync.Mutex
	logoCache map[string]ui.ImageSource

	// Notifications (notify.go / notify_prefs.go / live.go).
	notifyPrefs   *notifyPrefsStore
	notifyCapable bool // mygo.NotificationsSupported(), set in Start
	notifySink    notifySink
	notifyMu      sync.Mutex
	notifyStates  map[string]*machineNotify
	notifyPolling bool
	notifyIssue   string

	// Live activity notification (live.go): the ongoing task-running
	// notification through the livenotify plugin (Android only).
	liveCapable bool // livenotify.Available(), set in Start
	liveSink    liveSink

	// Background keep-alive (keepalive.go): the Android foreground service
	// that keeps notifyLoop polling while the app is in the background.
	keepAlive                keepAliveBackend
	keepAliveOn              atomic.Bool  // foreground service running
	keepAliveIgnoringBattery atomic.Bool  // battery optimization exemption granted
	keepAliveHint            atomic.Value // string; last keep-alive outcome shown under the switch
	keepAliveMu              sync.Mutex
}

const (
	lightPageBackground = "#f5f5f5" // execution page --bg in light theme
	darkPageBackground  = "#101217" // execution page --bg in dark theme
)

// New creates the app state (call Start from mygo.App.WhenReady).
func New() *App {
	return &App{
		runtimes:  map[string]*runtimeMachine{},
		stopCh:    make(chan struct{}),
		keepAlive: nativeKeepAlive{},
	}
}

// Start loads the machine profiles, creates the root window and starts the
// status monitor. It is called from mygo.App.WhenReady.
func (a *App) Start() error {
	dir := userDataDir()
	a.pageBgPath = filepath.Join(dir, "page-background")
	a.pageBg = readPageBackground(a.pageBgPath)
	a.logoDir = filepath.Join(dir, "logos")
	a.logoMu.Lock()
	a.logoCache = map[string]ui.ImageSource{}
	a.logoMu.Unlock()
	a.notifyPrefs = newNotifyPrefsStore(dir)
	a.notifyCapable = mygo.NotificationsSupported()
	a.liveCapable = livenotify.Available()
	a.notifyMu.Lock()
	a.notifyStates = map[string]*machineNotify{}
	a.notifyMu.Unlock()
	store := &profiles.FileStore{Path: filepath.Join(dir, "machines.json")}
	repo, err := profiles.NewRepo(store, mygoSecrets{})
	if err != nil {
		// Keep the app usable: show the load error and fall back to an
		// in-memory repo so nothing overwrites the broken file.
		a.startupErr = err.Error()
		repo, _ = profiles.NewRepo(profiles.NewMemoryStore(), profiles.NewMemorySecrets())
	}
	a.mu.Lock()
	a.repo = repo
	a.runtimes = map[string]*runtimeMachine{}
	for _, m := range repo.List() {
		a.ensureRuntimeLocked(m)
	}
	a.mu.Unlock()

	a.home = mygo.NewWindow(mygo.WindowOptions{
		Title:     "Cursor Bridge",
		Width:     420,
		Height:    820,
		MinWidth:  320,
		MinHeight: 480,
		Content:   ui.View(a.view),
	})

	mygo.Power.OnSuspend(func() { a.suspended.Store(true) })
	mygo.Power.OnResume(func() {
		a.suspended.Store(false)
		a.startRefresh(true)
		a.startNotifyPoll()
		go a.resumeKeepAlive()
		a.schedulePageRefresh(pageRefreshResumeGap)
	})
	// An Activity resumed without a background transition in between (for
	// example a snapshot restore saved with the app on screen) still reports
	// the app active: check the open device page there too; the gate drops
	// the duplicate call after Power.OnResume.
	mygo.App.OnDidBecomeActive(func() { a.schedulePageRefresh(pageRefreshResumeGap) })

	a.started.Store(true)
	a.openPendingNotification()
	// The device chosen for launch (the last-used one, else the default) is
	// opened only after a real-time online probe: an online device goes
	// straight to its remote-control home page; an offline one leaves the app
	// on the device list.
	if a.currentMachineID() == "" {
		go a.autoOpenStartup()
	}

	go a.loop()
	go a.notifyLoop()
	go a.startKeepAliveAtStart()
	a.startRefresh(true)
	a.startNotifyPoll()
	return nil
}

// defaultProbeTimeout bounds the real-time online check of the launch device
// done at launch: a device that does not answer in time stays on the list.
const defaultProbeTimeout = 6 * time.Second

// currentMachineID returns the id of the device page currently open, "" when
// the app shows the device list.
func (a *App) currentMachineID() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.machineView == nil {
		return ""
	}
	return a.machineView.id
}

// autoOpenStartup opens the launch device's remote-control home page when a
// real-time Overview probe reports it online. The launch device is the one
// opened last (repo.StartupID), falling back to the default device when no
// usable last-used record exists. A device that is not online (or does not
// answer) leaves the app on the device list.
func (a *App) autoOpenStartup() {
	a.mu.Lock()
	repo := a.repo
	home := a.home
	a.mu.Unlock()
	if repo == nil || home == nil {
		return
	}
	id := repo.StartupID()
	if id == "" {
		return
	}
	m, ok := repo.Get(id)
	if !ok {
		return
	}
	a.mu.Lock()
	rt := a.ensureRuntimeLocked(m)
	a.mu.Unlock()
	if rt == nil || rt.client == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), defaultProbeTimeout)
	defer cancel()
	if _, err := rt.client.Overview(ctx, ""); err != nil {
		return
	}
	// 探测期间用户可能已打开其他设备/通知会话：不覆盖用户的页面。
	home.Update(func() {
		if a.currentMachineID() != "" {
			return
		}
		a.openMachine(id)
	})
}

// loop refreshes machine status periodically while the app is in the
// foreground.
func (a *App) loop() {
	t := time.NewTicker(15 * time.Second)
	defer t.Stop()
	for {
		select {
		case <-a.stopCh:
			return
		case <-t.C:
			if a.suspended.Load() {
				continue
			}
			a.startRefresh(false)
		}
	}
}

// ensureRuntimeLocked creates (or updates) the runtime client of a machine.
// Caller holds a.mu.
func (a *App) ensureRuntimeLocked(m profiles.Machine) *runtimeMachine {
	if a.runtimes == nil {
		a.runtimes = map[string]*runtimeMachine{}
	}
	key := a.repo.Key(m.ID)
	cookie, _ := a.repo.Cookie(m.ID)
	rt := a.runtimes[m.ID]
	if rt != nil && rt.client != nil && rt.baseURL == m.BaseURL && rt.mode == m.AuthMode {
		rt.client.SetKey(key)
		if cookie.Value != "" {
			rt.client.SetCookie(cookie)
		}
		return rt
	}
	client, err := bridgeclient.New(bridgeclient.Config{
		BaseURL:       m.BaseURL,
		AuthMode:      m.AuthMode,
		Key:           key,
		CookieValue:   cookie.Value,
		CookieExpires: cookie.Expires(),
		CookieOrigin:  cookie.Origin,
	})
	if err != nil {
		client = nil
	}
	rt = &runtimeMachine{
		client:  client,
		baseURL: m.BaseURL,
		mode:    m.AuthMode,
		status:  m.LastStatus,
		lastErr: m.LastError,
	}
	a.runtimes[m.ID] = rt
	return rt
}

// replaceRuntime drops and recreates the runtime client of a machine (after
// editing its address or credentials).
func (a *App) replaceRuntime(m profiles.Machine) {
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.runtimes, m.ID)
	a.ensureRuntimeLocked(m)
}

// dropRuntime removes a machine's runtime state.
func (a *App) dropRuntime(id string) {
	a.mu.Lock()
	delete(a.runtimes, id)
	a.mu.Unlock()
}

// pageBackgroundForTheme returns the execution page's background color for
// the light or dark appearance; the native shell uses the same color so the
// status bar and navigation bar areas blend into the page without a seam.
func pageBackgroundForTheme(dark bool) string {
	if dark {
		return darkPageBackground
	}
	return lightPageBackground
}

// readPageBackground returns the execution page's background remembered from
// a previous run, lightPageBackground when none (or an invalid value) is
// saved.
func readPageBackground(path string) string {
	if b, err := os.ReadFile(path); err == nil {
		if hex := normalizeHexColor(string(b)); hex != "" {
			return hex
		}
	}
	return lightPageBackground
}

// machinePageBackground returns the color that stands in for the execution
// page before its own background is known: the last one seen, light by
// default.
func (a *App) machinePageBackground() string {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.pageBg == "" {
		return lightPageBackground
	}
	return a.pageBg
}

// rememberPageBackground saves the execution page's background when it
// changed, for the next page open and the next launch.
func (a *App) rememberPageBackground(hex string) {
	hex = normalizeHexColor(hex)
	if hex == "" {
		return
	}
	a.mu.Lock()
	if a.pageBg == hex {
		a.mu.Unlock()
		return
	}
	a.pageBg = hex
	path := a.pageBgPath
	a.mu.Unlock()
	if path != "" {
		_ = os.WriteFile(path, []byte(hex+"\n"), 0o600)
	}
}

// setWindowBackground paints the window background (which on Android also
// colors the areas behind the status and navigation bars) and keeps the
// status bar icons readable against it. Repeated calls with the same color
// are ignored.
func (a *App) setWindowBackground(hex string) {
	hex = normalizeHexColor(hex)
	if hex == "" {
		return
	}
	a.mu.Lock()
	if a.bgColor == hex {
		a.mu.Unlock()
		return
	}
	a.bgColor = hex
	home := a.home
	a.mu.Unlock()
	if home == nil {
		return
	}
	_ = home.SetBackgroundColor(hex)
	if hexIsDark(hex) {
		mygo.SystemBars.SetStyle(mygo.BarStyleLight)
	} else {
		mygo.SystemBars.SetStyle(mygo.BarStyleDark)
	}
}

func normalizeHexColor(s string) string {
	s = strings.ToLower(strings.TrimSpace(s))
	if len(s) != 7 || s[0] != '#' {
		return ""
	}
	for i := 1; i < 7; i++ {
		c := s[i]
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return ""
		}
	}
	return s
}

func hexIsDark(s string) bool {
	if len(s) != 7 {
		return false
	}
	v := func(i int) int {
		c := s[i]
		if c >= '0' && c <= '9' {
			return int(c - '0')
		}
		return int(c-'a') + 10
	}
	r, g, b := v(1)*16+v(2), v(3)*16+v(4), v(5)*16+v(6)
	lum := (r*299 + g*587 + b*114) / 1000
	return lum < 128
}

// flash shows a transient message on the root window.
func (a *App) flash(msg string) {
	a.mu.Lock()
	a.flashText = msg
	a.flashUntil = time.Now().Add(4 * time.Second)
	home := a.home
	a.mu.Unlock()
	if home != nil {
		home.Update(func() {})
	}
	time.AfterFunc(4*time.Second, func() {
		if home == nil {
			return
		}
		home.Update(func() {
			a.mu.Lock()
			if time.Now().After(a.flashUntil) {
				a.flashText = ""
			}
			a.mu.Unlock()
		})
	})
}

// snapshotMachines returns the machine list with live runtime status for the
// list view.
func (a *App) snapshotMachines() []machineItem {
	a.mu.Lock()
	repo := a.repo
	startupErr := a.startupErr
	a.mu.Unlock()
	_ = startupErr
	if repo == nil {
		return nil
	}
	machines := repo.List()
	defaultID := repo.DefaultID()
	items := make([]machineItem, 0, len(machines))
	a.mu.Lock()
	for _, m := range machines {
		it := machineItem{Machine: m, Status: m.LastStatus, LastError: m.LastError, IsDefault: m.ID == defaultID}
		if rt := a.runtimes[m.ID]; rt != nil {
			if rt.status != "" {
				it.Status = rt.status
			}
			if rt.lastErr != "" {
				it.LastError = rt.lastErr
			}
			it.Active = rt.active
			it.Waiting = rt.waiting
		}
		if it.Status == "" {
			it.Status = profiles.StatusUnknown
		}
		items = append(items, it)
	}
	a.mu.Unlock()
	return items
}
