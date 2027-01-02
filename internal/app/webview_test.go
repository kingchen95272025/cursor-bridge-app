package app

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kingchen95272025/cursor-bridge-app/internal/profiles"
)

func TestShellDeviceListScript(t *testing.T) {
	script := shellDeviceListScript()
	if !strings.Contains(script, "window.__bridgeShellOpenDeviceList=function()") {
		t.Fatalf("script does not expose the page hook: %s", script)
	}
	if !strings.Contains(script, `location.href="`+shellDeviceListPath+`"`) {
		t.Fatalf("script does not navigate to the sentinel path: %s", script)
	}
}

func TestIsShellDeviceListNav(t *testing.T) {
	const origin = "https://cursor.example.com"
	cases := []struct {
		url  string
		want bool
	}{
		{origin + shellDeviceListPath, true},
		{origin + shellDeviceListPath + "?x=1", true},
		{origin + "/?shell=1", false},
		{origin + "/", false},
		{origin + "/some/other/path", false},
		{"https://other.example.com" + shellDeviceListPath, false},
		{"http://cursor.example.com" + shellDeviceListPath, false},
		{"https://cursor.example.com.evil.test" + shellDeviceListPath, false},
		{"about:blank", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isShellDeviceListNav(tc.url, origin); got != tc.want {
			t.Errorf("isShellDeviceListNav(%q, %q) = %v, want %v", tc.url, origin, got, tc.want)
		}
	}
	if isShellDeviceListNav(origin+shellDeviceListPath, "") {
		t.Error("empty origin must never match the sentinel")
	}
}

func TestSamePageTarget(t *testing.T) {
	cases := []struct {
		url  string
		id   string
		want bool
	}{
		{"https://cursor.example.com/?shell=1&conversation=conv-1", "conv-1", true},
		{"https://cursor.example.com/?shell=1&conversation=conv-1&theme=dark", "conv-1", true},
		{"https://cursor.example.com/?shell=1&conversation=conv-2", "conv-1", false},
		{"https://cursor.example.com/?shell=1", "conv-1", false},
		{"https://cursor.example.com/?shell=1&conversation=conv-1", "", false},
		{"https://cursor.example.com/?shell=1", "", true},
		{"", "", false},
		{"", "conv-1", false},
		{"not a url", "conv-1", false},
	}
	for _, tc := range cases {
		if got := samePageTarget(tc.url, tc.id); got != tc.want {
			t.Errorf("sameConversationURL(%q, %q) = %v, want %v", tc.url, tc.id, got, tc.want)
		}
	}
}

func TestOpenMachineRemembersLastUsed(t *testing.T) {
	a, repo := testAppWithRepo(t)
	first, _ := repo.Add(profiles.Machine{Label: "甲机", BaseURL: "https://a.example.com"})
	second, _ := repo.Add(profiles.Machine{Label: "乙机", BaseURL: "https://b.example.com"})
	if err := repo.SetDefaultID(first.ID); err != nil {
		t.Fatal(err)
	}
	if got := repo.StartupID(); got != first.ID {
		t.Fatalf("startup before any open = %q, want default %q", got, first.ID)
	}
	// Opening (switching to) a device records it; the next launch picks it
	// over the default device.
	a.openMachineTarget(second.ID, "")
	if got := repo.LastUsedID(); got != second.ID {
		t.Fatalf("lastUsed after open = %q, want %q", got, second.ID)
	}
	if got := repo.StartupID(); got != second.ID {
		t.Fatalf("startup after open = %q, want %q", got, second.ID)
	}
	// A notification deep link into a conversation counts as opening too.
	a.openMachineTarget(first.ID, "conv-1")
	if got := repo.LastUsedID(); got != first.ID {
		t.Fatalf("lastUsed after deep link = %q, want %q", got, first.ID)
	}
	// Unknown devices and empty ids leave the record alone.
	a.openMachineTarget("missing-id", "")
	a.rememberLastUsedMachine("")
	if got := repo.LastUsedID(); got != first.ID || repo.StartupID() != first.ID {
		t.Fatalf("lastUsed after ignored opens = %q (startup %q), want %q", repo.LastUsedID(), repo.StartupID(), first.ID)
	}
}

func TestPageCheckDue(t *testing.T) {
	const gap = int64(30_000)
	cases := []struct {
		name string
		last int64
		now  int64
		gap  int64
		want bool
	}{
		{"no previous check", 0, 1_000, gap, true},
		{"negative last", -5, 1_000, gap, true},
		{"clock moved backwards", 2_000, 1_000, gap, true},
		{"just under the gap", 1_000, 1_000 + gap - 1, gap, false},
		{"exactly the gap", 1_000, 1_000 + gap, gap, true},
		{"long after a snapshot restore", 1_000, 1_000 + 6*3600*1000, gap, true},
		{"zero gap", 1_000, 1_000, 0, true},
		{"negative gap", 1_000, 1_000, -1, true},
	}
	for _, tc := range cases {
		if got := pageCheckDue(tc.last, tc.now, tc.gap); got != tc.want {
			t.Errorf("%s: pageCheckDue(%d,%d,%d) = %v, want %v", tc.name, tc.last, tc.now, tc.gap, got, tc.want)
		}
	}
}

func TestPageRefreshGateThrottle(t *testing.T) {
	const (
		resume = int64(30_000)
		idle   = int64(300_000)
	)
	var g pageRefreshGate
	now := int64(1_000_000)
	if !g.take(now, resume) {
		t.Fatal("first take should be due")
	}
	if g.take(now+resume-1, resume) {
		t.Fatal("take inside the resume gap should be throttled")
	}
	// The longer idle gap throttles the watcher tick as well.
	if g.take(now+idle-1, idle) {
		t.Fatal("take inside the idle gap should be throttled")
	}
	if !g.take(now+idle, idle) {
		t.Fatal("take after the idle gap should be due")
	}
	// A fresh page load resets the throttle window.
	g.mark(now + idle + 100_000)
	if g.take(now+idle+100_001, resume) {
		t.Fatal("take right after mark should be throttled")
	}
	if !g.take(now+idle+100_000+resume, resume) {
		t.Fatal("take after the resume gap since mark should be due")
	}
	// A wall-clock jump (snapshot restore) makes the check due at once.
	if !g.take(now+idle+100_000+resume+6*3600*1000, idle) {
		t.Fatal("take after a wall-clock jump should be due")
	}
	// A clock set back is due too, instead of stalling until the old time.
	if !g.take(now, resume) {
		t.Fatal("take after the clock moved backwards should be due")
	}
}

func TestPageFreshnessStale(t *testing.T) {
	for _, tc := range []struct {
		v    any
		want bool
	}{
		{"stale", true},
		{"fresh", false},
		{"busy:draft", false},
		{"busy:voice", false},
		{"error:http", false},
		{"", false},
		{nil, false},
		{42, false},
		{map[string]any{"state": "stale"}, false},
	} {
		if got := pageFreshnessStale(tc.v); got != tc.want {
			t.Errorf("pageFreshnessStale(%#v) = %v, want %v", tc.v, got, tc.want)
		}
	}
}

func TestSafeAreaOverrideScript(t *testing.T) {
	script := safeAreaOverrideScript()
	for _, want := range []string{
		`id="mygo-safe-override"`,
		`window.__mygoSafeArea`,
		`window.addEventListener("mygo-safe-area",render)`,
		`link[href*="execution.css"]`,
		`/[?&]v=([^&#]*)/`,
		`fetch("/execution.css?"+q+"ts="+Date.now(),{cache:"no-store"})`,
		`env\(\s*safe-area-inset-(top|right|bottom|left)[^)]*\)`,
		`.cx-composer{background:var(--bg)!important`,
		`window.addEventListener("load",start,{once:true})`,
		`.catch(function(){})`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("override script missing %q", want)
		}
	}
	if strings.Contains(script, "force-cache") {
		t.Error("override script must not force-cache execution.css")
	}
	if strings.Contains(script, "`") {
		t.Error("override script must not contain backticks")
	}
	// The body now fills the screen, so the dock keeps the page's own bottom
	// padding (8px + the bottom inset); forcing it to 8px put the composer
	// inside the gesture bar.
	if strings.Contains(script, "padding-bottom:8px") {
		t.Error("override script must not pin the composer's bottom padding")
	}
}

func TestPageFreshnessProbeScript(t *testing.T) {
	script := pageFreshnessProbeScript()
	for _, want := range []string{
		"(async () => {",
		"execution-ui.js", "execution.css",
		"fetch(location.origin + '/'", "cache: 'no-store'",
		"composerInput", "composerFullscreenInput",
		"composerAttachments", "composerFullscreenAttachments",
		"voiceCallPanel", "voiceInputPanel",
		"composerStop", "cxOverlayDepth", "dataset.drawer", "dataset.booting",
		"return 'stale'", "return 'fresh'",
		"busy:", "error:",
	} {
		if !strings.Contains(script, want) {
			t.Errorf("probe script missing %q", want)
		}
	}
	if strings.Contains(script, "`") {
		t.Error("probe script must not contain backticks")
	}
	if !strings.HasSuffix(strings.TrimSpace(script), "})()") {
		t.Error("probe script should be one async IIFE expression")
	}
}

func TestSchedulePageRefreshGuards(t *testing.T) {
	a, _ := testAppWithRepo(t)
	// No open page: nothing is checked and the gate stays unmarked.
	a.schedulePageRefresh(pageRefreshResumeGap)
	if got := a.pageRefresh.lastMs; got != 0 {
		t.Fatalf("gate marked without a page: %d", got)
	}
	a.machineView = &machinePage{id: "x"}
	// Suspended (in the background): the check is skipped.
	a.suspended.Store(true)
	a.schedulePageRefresh(pageRefreshResumeGap)
	if got := a.pageRefresh.lastMs; got != 0 {
		t.Fatalf("gate marked while suspended: %d", got)
	}
	// A page without a live WebView (headless tests) is skipped safely.
	a.suspended.Store(false)
	a.schedulePageRefresh(pageRefreshResumeGap)
	if got := a.pageRefresh.lastMs; got != 0 {
		t.Fatalf("gate marked without a webview: %d", got)
	}
}

func TestPageBackgroundExprIgnoresTransparentBody(t *testing.T) {
	// A body with no stylesheet yet computes rgba(0, 0, 0, 0): the expression
	// must answer "" for it instead of #000000 (which turned the window and
	// the system bar areas black while the page loaded).
	if !strings.Contains(pageBackgroundExpr, "m.length >= 4 && +m[3] === 0") {
		t.Error("page background expression must skip a fully transparent body background")
	}
	if !strings.Contains(pageBackgroundExpr, `getPropertyValue("--bg")`) {
		t.Error("page background expression must read the page's --bg property first")
	}
}

func TestReadPageBackground(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "page-background")
	if got := readPageBackground(path); got != lightPageBackground {
		t.Fatalf("missing file: got %q, want %q", got, lightPageBackground)
	}
	if err := os.WriteFile(path, []byte("#101217\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readPageBackground(path); got != darkPageBackground {
		t.Fatalf("saved dark: got %q, want %q", got, darkPageBackground)
	}
	if err := os.WriteFile(path, []byte("not-a-color"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got := readPageBackground(path); got != lightPageBackground {
		t.Fatalf("invalid file: got %q, want %q", got, lightPageBackground)
	}
}

func TestBootBackgroundScript(t *testing.T) {
	light := bootBackgroundScript("#f5f5f5")
	for _, want := range []string{
		`id="mygo-boot-bg"`,
		`html{background:#f5f5f5;color-scheme:light only}`,
		`MutationObserver`,
		`document.documentElement`,
	} {
		if !strings.Contains(light, want) {
			t.Errorf("light boot script missing %q", want)
		}
	}
	// No !important: the page's own :root background and inline colorScheme
	// must take over once its stylesheet and script apply.
	if strings.Contains(light, "!important") {
		t.Error("boot script must not use !important")
	}
	dark := bootBackgroundScript("#101217")
	if !strings.Contains(dark, `html{background:#101217;color-scheme:dark}`) {
		t.Errorf("dark boot script wrong: %s", dark)
	}
	if got := bootBackgroundScript(""); !strings.Contains(got, "#f5f5f5") {
		t.Errorf("empty background should fall back to light, got %s", got)
	}
	if strings.Contains(light, "`") {
		t.Error("boot script must not contain backticks")
	}
}

func TestSafeAreaBootScript(t *testing.T) {
	script := safeAreaBootScript()
	for _, want := range []string{
		`id="mygo-safe-boot"`,
		`window.__mygoSafeArea`,
		`--mygo-safe-top`,
		`--mygo-safe-bottom`,
		`.cx-topbar{padding-top:calc((6px + var(--mygo-safe-top)) / var(--cx-zoom, 1))!important}`,
		`.cx-side-head{padding-top:calc((12px + var(--mygo-safe-top)) / var(--cx-zoom, 1))!important}`,
		`.cx-composer{padding-bottom:calc((8px + var(--mygo-safe-bottom)) / var(--cx-zoom, 1))!important}`,
		`window.addEventListener("mygo-safe-area",function(){render();})`,
		`MutationObserver`,
	} {
		if !strings.Contains(script, want) {
			t.Errorf("safe area boot script missing %q", want)
		}
	}
	if strings.Contains(script, "`") {
		t.Error("safe area boot script must not contain backticks")
	}
}
