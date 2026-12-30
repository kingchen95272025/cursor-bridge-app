package app

import (
	"testing"

	"github.com/egoist/mygo/ui"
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
	if !tt.HasText("还没有机器") {
		t.Fatalf("empty state missing; texts=%v", tt.Texts())
	}
	if !tt.HasText("添加机器") {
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
	for _, want := range []string{"书房电脑", "在线", "1 个等待输入", "下拉刷新状态 · 向左滑动机器可编辑或删除"} {
		if !tt.HasText(want) {
			t.Errorf("missing %q in %v", want, tt.Texts())
		}
	}
	a.askDelete(m.ID)
	tt.Frame()
	for _, want := range []string{"删除机器", "取消", "删除"} {
		if !tt.HasText(want) {
			t.Errorf("delete modal missing %q in %v", want, tt.Texts())
		}
	}
}

func TestEditorViewRendersModeFields(t *testing.T) {
	a, _ := testAppWithRepo(t)
	e := &editor{app: a, modeCh: authModeLabels[0]}
	tt := ui.NewTester(e.view, 390, 800)
	for _, want := range []string{"机器地址（HTTPS）", "认证方式", "连接密钥", "验证并保存"} {
		if !tt.HasText(want) {
			t.Errorf("key-mode editor missing %q in %v", want, tt.Texts())
		}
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
