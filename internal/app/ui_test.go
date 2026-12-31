package app

import (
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
