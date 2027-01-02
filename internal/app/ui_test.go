package app

import (
	"bytes"
	"image"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/kingchen95272025/cursor-bridge-app/internal/bridgeclient"
	"github.com/kingchen95272025/cursor-bridge-app/internal/profiles"
)

func testAppWithRepo(t *testing.T) (*App, *profiles.Repo) {
	t.Helper()
	repo, err := profiles.NewRepo(profiles.NewMemoryStore(), profiles.NewMemorySecrets())
	if err != nil {
		t.Fatal(err)
	}
	a := New()
	a.repo = repo
	a.runtimes = map[string]*runtimeMachine{}
	return a, repo
}

func TestRootViewEmptyStateAndSettingsTab(t *testing.T) {
	a, _ := testAppWithRepo(t)
	tt := ui.NewTester(a.view, 390, 800)
	if !tt.HasText("还没有设备") {
		t.Fatalf("empty state missing; texts=%v", tt.Texts())
	}
	if !tt.HasText("添加设备") {
		t.Fatalf("add button missing; texts=%v", tt.Texts())
	}
	if err := tt.Click("设置"); err != nil {
		t.Fatalf("click settings tab: %v (texts=%v)", err, tt.Texts())
	}
	if a.tab != 1 {
		t.Fatalf("tab = %d, want 1", a.tab)
	}
	if !tt.HasText("清除全部已保存凭据") || !tt.HasText("刷新全部状态") {
		t.Fatalf("settings content missing; texts=%v", tt.Texts())
	}
	if !tt.HasText("Cursor Bridge") {
		t.Fatalf("about row missing; texts=%v", tt.Texts())
	}
}

func TestMachineListShowsStatusAndDeleteModal(t *testing.T) {
	a, repo := testAppWithRepo(t)
	m, err := repo.Add(profiles.Machine{Label: "书房电脑", BaseURL: "https://cursor.example.com", LastStatus: profiles.StatusOnline})
	if err != nil {
		t.Fatal(err)
	}
	a.runtimes[m.ID] = &runtimeMachine{status: profiles.StatusOnline, active: 2, waiting: 1}
	tt := ui.NewTester(a.view, 390, 800)
	for _, want := range []string{"书房电脑", "在线", "1 个等待输入", "下拉刷新状态 · 向左滑动设备可编辑或删除"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q in %v", want, tt.Texts())
		}
	}
	a.askDelete(m.ID)
	tt.Frame()
	for _, want := range []string{"删除设备", "取消", "删除"} {
		if !tt.HasText(want) {
			t.Errorf("delete modal missing %q in %v", want, tt.Texts())
		}
	}
}

func TestEditorViewRendersModeFields(t *testing.T) {
	a, _ := testAppWithRepo(t)
	e := &editor{app: a, modeCh: authModeLabels[0], setDefault: true}
	tt := ui.NewTester(e.view, 390, 800)
	for _, want := range []string{"设备地址（HTTPS）", "认证方式", "连接密钥", "验证并保存", "设为默认设备", "打开 App 时直接进入此设备"} {
		if !tt.HasText(want) {
			t.Errorf("key-mode editor missing %q in %v", want, tt.Texts())
		}
	}
	if e.setDefault != true {
		t.Error("first device should default to set-default on")
	}
	e2 := &editor{app: a, modeCh: authModeLabels[1]}
	tt2 := ui.NewTester(e2.view, 390, 800)
	for _, want := range []string{"动态密码", "验证并保存"} {
		if !tt2.HasText(want) {
			t.Errorf("totp-mode editor missing %q in %v", want, tt2.Texts())
		}
	}
	e3 := &editor{app: a, modeCh: authModeLabels[2], busy: true}
	tt3 := ui.NewTester(e3.view, 390, 800)
	for _, want := range []string{"连接密钥", "动态密码", "正在验证…"} {
		if !tt3.HasText(want) {
			t.Errorf("key+totp editor missing %q in %v", want, tt3.Texts())
		}
	}
}

func TestMachineRowSubtitleRendered(t *testing.T) {
	a, repo := testAppWithRepo(t)
	m, _ := repo.Add(profiles.Machine{Label: "书房电脑", BaseURL: "https://cursor.example.com", LastStatus: profiles.StatusOffline})
	a.runtimes[m.ID] = &runtimeMachine{status: profiles.StatusOffline, lastErr: "连接超时，请检查网络与地址"}
	tt := ui.NewTester(a.view, 390, 800)
	for _, want := range []string{"离线", "连接超时，请检查网络与地址"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q in %v", want, tt.Texts())
		}
	}
}

func TestListFooterCounts(t *testing.T) {
	a, repo := testAppWithRepo(t)
	online, _ := repo.Add(profiles.Machine{Label: "书房电脑", BaseURL: "https://a.example.com", LastStatus: profiles.StatusOnline})
	_, _ = repo.Add(profiles.Machine{Label: "办公室电脑", BaseURL: "https://b.example.com", LastStatus: profiles.StatusOffline})
	a.runtimes[online.ID] = &runtimeMachine{status: profiles.StatusOnline}
	tt := ui.NewTester(a.view, 390, 800)
	for _, want := range []string{"共 2 台设备", "1 在线", "下拉刷新状态 · 向左滑动设备可编辑或删除"} {
		if !tt.HasText(want) {
			t.Errorf("footer missing %q in %v", want, tt.Texts())
		}
	}
	if err := repo.SetDefaultID(online.ID); err != nil {
		t.Fatal(err)
	}
	tt.Frame()
	if !tt.HasText("默认") {
		t.Errorf("default marker missing in %v", tt.Texts())
	}
	// All offline shows the muted "全部离线" pill.
	a.runtimes[online.ID] = &runtimeMachine{status: profiles.StatusOffline}
	tt.Frame()
	if !tt.HasText("全部离线") {
		t.Errorf("offline pill missing in %v", tt.Texts())
	}
}

func TestMachinePageIsFullscreenWithoutNativeHeader(t *testing.T) {
	a, _ := testAppWithRepo(t)
	a.machineView = &machinePage{id: "x", name: "Windows"}
	tt := ui.NewTester(a.view, 390, 800)
	for _, unwanted := range []string{"返回设备列表", "刷新页面", "‹ 列表", "Windows"} {
		if tt.HasText(unwanted) {
			t.Errorf("full-screen page still renders native header text %q in %v", unwanted, tt.Texts())
		}
	}
}

func TestCookieSeedScript(t *testing.T) {
	a, repo := testAppWithRepo(t)
	m, _ := repo.Add(profiles.Machine{BaseURL: "https://cursor.example.com", AuthMode: bridgeclient.AuthKey})
	if err := repo.SetCookie(m.ID, bridgeclient.CookieRecord{
		Value:     "ek_abc123.hmac_value-1",
		ExpiresAt: time.Now().Add(24 * time.Hour).UnixMilli(),
		Origin:    "https://cursor.example.com",
	}); err != nil {
		t.Fatal(err)
	}
	script := a.cookieSeedScript(m)
	for _, want := range []string{"document.cookie", "bridge_exec_session=ek_abc123.hmac_value-1", "Path=/", "SameSite=Lax", "Max-Age=", "Secure"} {
		if !strings.Contains(script, want) {
			t.Errorf("seed script missing %q: %s", want, script)
		}
	}
	// A cookie value with characters outside the cookie token set is rejected.
	if err := repo.SetCookie(m.ID, bridgeclient.CookieRecord{Value: `x";alert(1)//`, Origin: "https://cursor.example.com"}); err != nil {
		t.Fatal(err)
	}
	if s := a.cookieSeedScript(m); s != "" {
		t.Errorf("unsafe cookie value should not be seeded: %s", s)
	}
	// A cookie for another origin is not seeded.
	if err := repo.SetCookie(m.ID, bridgeclient.CookieRecord{Value: "ok.value", Origin: "https://other.example.com"}); err != nil {
		t.Fatal(err)
	}
	if s := a.cookieSeedScript(m); s != "" {
		t.Errorf("cookie of another origin should not be seeded: %s", s)
	}
}

func TestSettingsNotifyTypeSwitchesAndHints(t *testing.T) {
	a, _ := testAppWithRepo(t)
	dir := t.TempDir()
	a.notifyCapable = true
	a.notifyPrefs = newNotifyPrefsStore(dir)
	a.tab = 1
	tt := ui.NewTester(a.view, 390, 800)
	for _, want := range []string{
		"任务完成", "会话回复完成时提醒",
		"任务失败", "工具授权（审批）", "等待回答（问答）",
		"Bot 自动任务完成", "仅 Bot 模式开启时会出现",
		"Bot 自动任务失败", "Bot 自动唤醒运行失败或超时时提醒",
		"Bot 等待你的回答", "Bot 会话向你提问时提醒",
		"Bot 等待工具授权", "Bot 会话等待你批准操作时提醒",
		"发送测试通知",
	} {
		if !tt.HasText(want) {
			t.Errorf("notify switch row missing %q in %v", want, tt.Texts())
		}
	}
	// The four Bot switches sit after the ordinary notification switches and
	// before the live / keep-alive rows and the test notification button.
	texts := tt.Texts()
	indexOf := func(s string) int {
		for i, text := range texts {
			if text == s {
				return i
			}
		}
		return -1
	}
	order := []string{"等待回答（问答）", "Bot 自动任务完成", "Bot 自动任务失败", "Bot 等待你的回答", "Bot 等待工具授权", "发送测试通知"}
	last := -1
	for _, title := range order {
		idx := indexOf(title)
		if idx < 0 {
			t.Fatalf("missing %q in %v", title, texts)
		}
		if idx <= last {
			t.Fatalf("%q out of order in %v", title, texts)
		}
		last = idx
	}
	if tt.HasText("当前环境不支持系统通知") {
		t.Error("capable runtime should not show the unsupported hint")
	}
	// Flipping a Bot switch persists all eight kind keys to notifications.json.
	a.setNotifyPref(NotifyBotAsk, false)
	if p := a.notifyPrefsSnapshot(); p.BotAsk || !p.BotDone || !p.BotFailed || !p.BotApproval {
		t.Fatalf("prefs after toggling bot ask = %+v", p)
	}
	tt.Frame()
	if !tt.HasText("Bot 等待你的回答") {
		t.Errorf("bot switch row missing after toggle: %v", tt.Texts())
	}
	raw, err := os.ReadFile(filepath.Join(dir, "notifications.json"))
	if err != nil {
		t.Fatalf("read prefs file: %v", err)
	}
	for _, key := range []string{`"bot_done": true`, `"bot_failed": true`, `"bot_ask": false`, `"bot_approval": true`} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("prefs file missing %s: %s", key, raw)
		}
	}
	if reloaded := newNotifyPrefsStore(dir).snapshot(); reloaded.BotAsk || !reloaded.BotApproval || !reloaded.Done {
		t.Fatalf("reloaded prefs = %+v", reloaded)
	}
	// A failed delivery shows the permission hint in the group.
	a.setNotifyIssue("通知发送失败：mygo: notifications are not allowed")
	tt.Frame()
	for _, want := range []string{"系统通知权限未开启或发送失败", "mygo: notifications are not allowed"} {
		if !tt.HasText(want) {
			t.Errorf("permission hint missing %q in %v", want, tt.Texts())
		}
	}

	// Without a capable runtime the group explains system notifications are App-only.
	a2, _ := testAppWithRepo(t)
	a2.tab = 1
	tt2 := ui.NewTester(a2.view, 390, 800)
	for _, want := range []string{"当前环境不支持系统通知", "网页与浏览器环境不会发送系统通知"} {
		if !tt2.HasText(want) {
			t.Errorf("unsupported hint missing %q in %v", want, tt2.Texts())
		}
	}
	if tt2.HasText("Bot 自动任务完成") {
		t.Error("unsupported runtime should not render the Bot switches")
	}
}

func TestSettingsToggleRowWholeRowTap(t *testing.T) {
	a, _ := testAppWithRepo(t)
	dir := t.TempDir()
	a.notifyCapable = true
	a.notifyPrefs = newNotifyPrefsStore(dir)
	a.tab = 1
	tt := ui.NewTester(a.view, 390, 800)
	if !a.notifyPrefsSnapshot().Done {
		t.Fatal("done switch should start on")
	}
	if !tt.HasText("任务完成") {
		t.Fatalf("missing done row title in %v", tt.Texts())
	}
	row, ok := tt.AccessByRole(ui.RoleButton, "任务完成, 会话回复完成时提醒")
	if !ok || !row.Checked {
		t.Fatalf("done row should read checked: %+v ok=%v", row, ok)
	}
	// A tap on the row's title text toggles the switch and persists the file.
	if err := tt.Click("任务完成"); err != nil {
		t.Fatalf("click row title: %v", err)
	}
	if a.notifyPrefsSnapshot().Done {
		t.Fatal("row tap did not toggle the switch off")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "notifications.json"))
	if err != nil || !strings.Contains(string(raw), `"done": false`) {
		t.Fatalf("prefs after row tap = %s (err=%v)", raw, err)
	}
	row, ok = tt.AccessByRole(ui.RoleButton, "任务完成, 会话回复完成时提醒")
	if !ok || row.Checked {
		t.Fatalf("done row should read unchecked after the tap: %+v ok=%v", row, ok)
	}
	// A second row tap turns it back on.
	if err := tt.Click("任务完成"); err != nil {
		t.Fatalf("click row title again: %v", err)
	}
	if !a.notifyPrefsSnapshot().Done {
		t.Fatal("second row tap did not toggle the switch back on")
	}
	// A tap on the switch itself toggles once: the row must not flip it a
	// second time. The row is a leaf button in the accessibility tree (its
	// children are presentational), so locate the row and tap where the
	// switch sits at its right end: 14dp row padding + half of the 36dp
	// switch.
	row, ok = tt.AccessByRole(ui.RoleButton, "任务完成, 会话回复完成时提醒")
	if !ok {
		t.Fatal("switch row not found in the accessibility tree")
	}
	if row.Bounds.W <= 0 || row.Bounds.H <= 0 {
		t.Fatalf("switch row has no visible bounds: %+v", row.Bounds)
	}
	tt.ClickAt(row.Bounds.X+row.Bounds.W-14-18, row.Bounds.Y+row.Bounds.H/2)
	if a.notifyPrefsSnapshot().Done {
		t.Fatal("switch tap did not toggle the switch off exactly once")
	}
	// The row still reads its state on screen after the switch tap.
	if err := tt.Click("任务完成"); err != nil {
		t.Fatalf("click row title after switch tap: %v", err)
	}
	if !a.notifyPrefsSnapshot().Done {
		t.Fatal("row tap after switch tap did not toggle the switch back on")
	}
}

func TestSettingsKeepAliveRow(t *testing.T) {
	a, _ := testAppWithRepo(t)
	a.notifyCapable = true
	a.notifyPrefs = newNotifyPrefsStore(t.TempDir())
	a.keepAlive = &fakeKeepAlive{available: true, notificationOK: true}
	a.tab = 1
	tt := ui.NewTester(a.view, 390, 800)
	const keepAliveSub = "退到后台或锁屏时继续检查通知；关闭则仅前台提醒、回前台补发"
	if !tt.HasText("后台保活") || !tt.HasText(keepAliveSub) {
		t.Fatalf("keep-alive row missing in %v", tt.Texts())
	}
	if tt.HasText("允许后台运行") {
		t.Error("battery helper row should hide while keep-alive is off")
	}
	// Turning the switch on shows the running status and the battery helper.
	if _, err := a.notifyPrefs.setKeepAlive(true); err != nil {
		t.Fatal(err)
	}
	a.keepAliveOn.Store(true)
	a.keepAliveIgnoringBattery.Store(false)
	tt.Frame()
	for _, want := range []string{"已开启 · 后台监听中，常驻通知会显示在通知栏", "允许后台运行", "点击允许本应用忽略电池优化，提高后台存活率"} {
		if !tt.HasText(want) {
			t.Errorf("enabled keep-alive row missing %q in %v", want, tt.Texts())
		}
	}
	a.keepAliveIgnoringBattery.Store(true)
	tt.Frame()
	if !tt.HasText("已忽略电池优化；部分机型还需在系统设置中允许自启动") {
		t.Errorf("battery exemption hint missing: %v", tt.Texts())
	}

	// A denied notification permission shows the hint under the switch.
	a3, _ := testAppWithRepo(t)
	a3.notifyCapable = true
	a3.notifyPrefs = newNotifyPrefsStore(t.TempDir())
	a3.keepAlive = &fakeKeepAlive{available: true, notificationOK: false}
	a3.tab = 1
	a3.setKeepAlive(true)
	tt3 := ui.NewTester(a3.view, 390, 900)
	if !tt3.HasText(keepAlivePermHint) {
		t.Errorf("keep-alive permission hint missing: %v", tt3.Texts())
	}

	// Without the native plugin the keep-alive row stays hidden.
	a2, _ := testAppWithRepo(t)
	a2.notifyCapable = true
	a2.notifyPrefs = newNotifyPrefsStore(t.TempDir())
	a2.keepAlive = &fakeKeepAlive{available: false}
	a2.tab = 1
	tt2 := ui.NewTester(a2.view, 390, 800)
	if tt2.HasText(keepAliveSub) {
		t.Error("keep-alive row should be hidden without the native plugin")
	}
}

func TestSortReorderTarget(t *testing.T) {
	cases := []struct {
		index, count int
		off          float32
		want         int
	}{
		{0, 4, 0, 0},
		{0, 4, 20, 0},
		{0, 4, 40, 1},
		{0, 4, -100, 0},
		{3, 4, 100, 3},
		{2, 4, -40, 1},
		{1, 1, 0, 0},
		{0, 0, 10, 0},
	}
	for _, tc := range cases {
		if got := sortReorderTarget(tc.index, tc.count, tc.off); got != tc.want {
			t.Errorf("sortReorderTarget(%d,%d,%v) = %d, want %d", tc.index, tc.count, tc.off, got, tc.want)
		}
	}
}

func TestSortModeViewAndMove(t *testing.T) {
	a, repo := testAppWithRepo(t)
	for _, name := range []string{"甲机", "乙机", "丙机"} {
		if _, err := repo.Add(profiles.Machine{Label: name, BaseURL: "https://cursor.example.com", LastStatus: profiles.StatusOnline}); err != nil {
			t.Fatal(err)
		}
	}
	tt := ui.NewTester(a.view, 390, 800)
	if !tt.HasText("排序") {
		t.Fatalf("sort toggle missing with devices: %v", tt.Texts())
	}
	if err := tt.Click("排序"); err != nil {
		t.Fatalf("click sort: %v", err)
	}
	if !a.sortMode {
		t.Fatal("sort mode not entered")
	}
	tt.Frame()
	for _, want := range []string{"完成", "按住设备卡片上下拖动调整顺序，松手后自动保存", "甲机", "乙机", "丙机"} {
		if !tt.HasText(want) {
			t.Errorf("sort view missing %q in %v", want, tt.Texts())
		}
	}
	if err := tt.Click("完成"); err != nil {
		t.Fatalf("click done: %v", err)
	}
	if a.sortMode {
		t.Fatal("sort mode not left")
	}
	// Releasing a dragged card commits the move to the saved list.
	a.moveMachine(0, 2)
	got := repo.List()
	if got[0].Label != "乙机" || got[1].Label != "丙机" || got[2].Label != "甲机" {
		t.Fatalf("order after move = %q,%q,%q", got[0].Label, got[1].Label, got[2].Label)
	}
}

func TestEditorPlatformAndLogoSections(t *testing.T) {
	a, repo := testAppWithRepo(t)
	a.logoDir = t.TempDir()
	a.logoCache = map[string]ui.ImageSource{}
	e := &editor{app: a, modeCh: authModeLabels[0], platformCh: platformLabels[0], setDefault: true}
	tt := ui.NewTester(e.view, 390, 1000)
	for _, want := range []string{"设备平台类型", "macOS", "设备图标", "macOS 默认图标", "选择图片", "随设备平台自动带出，也可上传图片自定义"} {
		if !tt.HasText(want) {
			t.Errorf("editor missing %q in %v", want, tt.Texts())
		}
	}
	// The platform selector drives the default badge label.
	e.platformCh = "Windows"
	tt.Frame()
	if !tt.HasText("Windows 默认图标") {
		t.Errorf("platform switch did not update the logo label: %v", tt.Texts())
	}
	if !tt.HasText("设备图标") {
		t.Fatal("logo section disappeared")
	}
	// Custom preview: the label and reset action switch over.
	e.logoChanged = true
	e.logoBytes = []byte("png")
	e.logoSource = defaultLogoSVG("")
	tt.Frame()
	if !tt.HasText("自定义图标") || !tt.HasText("恢复默认") {
		t.Errorf("custom logo state missing: %v", tt.Texts())
	}
	if !e.customLogoActive() {
		t.Error("custom logo should be active")
	}
	e.resetLogo()
	tt.Frame()
	if e.customLogoActive() || !tt.HasText("Windows 默认图标") {
		t.Errorf("reset did not return to the platform badge: active=%v texts=%v", e.customLogoActive(), tt.Texts())
	}
	if tt.HasText("恢复默认") {
		t.Error("reset button should hide once the default is active")
	}

	// Editing a machine that has a saved custom logo shows it until cleared.
	m, err := repo.Add(profiles.Machine{Label: "书房电脑", BaseURL: "https://cursor.example.com", Platform: profiles.PlatformLinux})
	if err != nil {
		t.Fatal(err)
	}
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := range img.Pix {
		img.Pix[i] = 120
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	if err := a.setMachineLogo(m.ID, buf.Bytes()); err != nil {
		t.Fatal(err)
	}
	e2 := &editor{app: a, editID: m.ID, hasExisting: true, existing: m, modeCh: authModeLabels[0], platformCh: labelForPlatform(m.Platform)}
	if !e2.customLogoActive() || e2.logoPreview() == nil {
		t.Error("existing custom logo should be previewed")
	}
	e2.resetLogo()
	if e2.customLogoActive() {
		t.Error("cleared logo should no longer be active")
	}
	if e2.logoPreview() != defaultLogoSVG(profiles.PlatformLinux) {
		t.Error("cleared logo should preview the platform default")
	}
	if e2.logoLabel() != "Linux 默认图标" {
		t.Errorf("label after clear = %q", e2.logoLabel())
	}
}
