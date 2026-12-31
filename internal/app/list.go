package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/mobile"
	"github.com/kingchen95272025/cursor-bridge-app/internal/bridgeclient"
	"github.com/kingchen95272025/cursor-bridge-app/internal/profiles"
)

// view builds the root window: a top bar, the current tab (machines or
// settings) and a bottom bar, plus the confirmation modals. While a machine
// page is open it renders that page instead.
func (a *App) view(c *ui.Context) {
	a.mu.Lock()
	mp := a.machineView
	a.mu.Unlock()
	if mp != nil {
		a.machinePageView(c, mp)
		return
	}
	// Match the window background (and the Android bar areas) to the execution
	// page's background so there is no seam at the status bar. The native UI
	// frame paints its own background from the theme, so use a theme whose
	// Background equals the page background (#F5F5F5 / #101217); the window
	// background covers the system bar areas with the same color.
	t := c.Theme()
	bg := pageBackgroundForTheme(t.Dark)
	a.setWindowBackground(bg)
	th := *t
	th.Background = ui.Hex(bg)
	c.SetTheme(&th)
	title := "设备"
	if a.tab == 1 {
		title = "设置"
	}
	ui.Column(c).Fill().Background(ui.Hex(bg)).Children(func() {
		// Compact title row: no reserved leading/trailing slots, so the title
		// starts at the same 16dp inset as the content cards (mobile.TopBar
		// reserves 48dp for a back button, which left a blank on the left).
		ui.Row(c).FillWidth().Height(52).AlignItems(ui.Center).PaddingX(16).Children(func() {
			ui.Text(c, title).FontSize(22).FontWeight(600)
		})
		ui.Box(c).Grow(1).Basis(0).FillWidth().Children(func() {
			if a.tab == 0 {
				a.machinesView(c)
			} else {
				a.settingsView(c)
			}
		})
		a.tabBar(c)
	})
	a.deleteModal(c)
	a.clearModal(c)
}

// tabBar is the compact bottom navigation: a hairline, then two 54dp tabs with
// a small tinted pill behind the active icon (the system Material bar drew
// oversized 80dp buttons with a large indicator).
func (a *App) tabBar(c *ui.Context) {
	t := c.Theme()
	ui.Box(c).FillWidth().Height(0.5).Background(t.Border)
	ui.Row(c).FillWidth().Height(54).AlignItems(ui.Center).Children(func() {
		a.tabButton(c, 0, "设备", machinesIcon)
		a.tabButton(c, 1, "设置", settingsIcon)
	})
}

func (a *App) tabButton(c *ui.Context, idx int, label string, draw func(p *ui.Path, r ui.Rect)) {
	t := c.Theme()
	active := a.tab == idx
	color := t.TextMuted
	if active {
		color = t.Accent
	}
	item := ui.Column(c.Key(idx)).Grow(1).Basis(0).Height(54).AlignItems(ui.Center).Justify(ui.Center).Gap(2).
		Role(ui.RoleTab).Label(label).Checked(active)
	item.Children(func() {
		pill := ui.Row(c).Padding(2, 12).Radius(12)
		if active {
			pill.Background(t.Accent.Alpha(0.12))
		}
		pill.Children(func() {
			ui.Box(c).Size(22, 22).Draw(func(p *ui.Painter, r ui.Rect) {
				strokeIcon(draw)(p, r, color)
			})
		})
		ui.Text(c, label).FontSize(11).TextColor(color).NoWrap()
	})
	if item.Clicked() && !active {
		a.tab = idx
	}
}

func strokeIcon(draw func(p *ui.Path, r ui.Rect)) func(p *ui.Painter, r ui.Rect, color ui.Color) {
	return func(p *ui.Painter, r ui.Rect, color ui.Color) {
		var l ui.Path
		draw(&l, r)
		p.StrokePath(&l, 2, color)
	}
}

func machinesIcon(p *ui.Path, r ui.Rect) {
	p.MoveTo(r.X+4, r.Y+6).LineTo(r.X+20, r.Y+6)
	p.MoveTo(r.X+4, r.Y+12).LineTo(r.X+20, r.Y+12)
	p.MoveTo(r.X+4, r.Y+18).LineTo(r.X+20, r.Y+18)
}

func settingsIcon(p *ui.Path, r ui.Rect) {
	p.MoveTo(r.X+4, r.Y+7).LineTo(r.X+20, r.Y+7)
	p.MoveTo(r.X+4, r.Y+17).LineTo(r.X+20, r.Y+17)
	p.Circle(r.X+9, r.Y+7, 2.5)
	p.Circle(r.X+15, r.Y+17, 2.5)
}

func plusIcon(p *ui.Painter, r ui.Rect, color ui.Color) {
	var l ui.Path
	l.MoveTo(r.X+r.W/2, r.Y+4)
	l.LineTo(r.X+r.W/2, r.Y+r.H-4)
	l.MoveTo(r.X+4, r.Y+r.H/2)
	l.LineTo(r.X+r.W-4, r.Y+r.H/2)
	p.StrokePath(&l, 2.5, color)
}

func (a *App) bannerState() (flash, startupErr string, refreshing bool) {
	a.mu.Lock()
	defer a.mu.Unlock()
	flash = a.flashText
	if flash != "" && !a.flashUntil.IsZero() && time.Now().After(a.flashUntil) {
		flash = ""
	}
	return flash, a.startupErr, a.refreshing
}

func (a *App) machinesView(c *ui.Context) {
	t := c.Theme()
	items := a.snapshotMachines()
	flash, startupErr, refreshing := a.bannerState()

	ui.Column(c).Fill().Children(func() {
		if startupErr != "" {
			ui.Text(c, "设备列表加载失败："+startupErr).FontSize(12).TextColor(t.Danger).Padding(8, 16)
		}
		if flash != "" {
			ui.Text(c, flash).FontSize(12).TextColor(t.Success).Padding(8, 16)
		}
		if refreshing && len(items) > 0 {
			ui.Text(c, "正在刷新状态…").FontSize(12).TextColor(t.TextMuted).Padding(4, 16)
		}
		ui.Box(c).Grow(1).Basis(0).FillWidth().Children(func() {
			if len(items) == 0 {
				ui.Column(c).Fill().Center().Gap(12).Padding(24).Children(func() {
					ui.Text(c, "还没有设备").FontSize(20).Bold()
					ui.Text(c, "点右下角「+」扫描电脑控制台「手机扫码访问」二维码，或手动输入远程控制地址（HTTPS）。").FontSize(13).TextColor(t.TextMuted).TextAlign(ui.Center)
					if ui.PrimaryButton(c, "添加设备").Clicked() {
						a.openEditor("")
					}
				})
			} else {
				list := ui.Scroll(c).Fill()
				if list.PullToRefresh(&a.refresh) {
					a.startRefresh(true)
				}
				list.Children(func() {
					ui.Column(c).Padding(8, 16, 110, 16).Gap(8).Children(func() {
						ui.Column(c).FillWidth().Background(t.Surface).Radius(18).Border(1, t.Border).
							Clip().Dividers(0.5, t.Border).Children(func() {
							for _, it := range items {
								a.machineRow(c, it)
							}
						})
						online := 0
						for _, it := range items {
							if it.Status == profiles.StatusOnline {
								online++
							}
						}
						a.listFooter(c, len(items), online)
					})
				})
			}
			// Circular accent button with a rounded plus and a soft tinted
			// shadow (replaces the boxy 16dp-radius Material FAB).
			fab := ui.Box(c).Key("addDevice").Size(56, 56).Radius(28).Background(t.Accent).
				Shadow(0, 8, 20, 0, t.Accent.Alpha(0.38)).Role(ui.RoleButton).Label("添加设备").
				Absolute().Bottom(22).Right(20)
			fab.Draw(func(p *ui.Painter, r ui.Rect) {
				const armLen, armW = 22.0, 4.6
				cx, cy := r.X+r.W/2, r.Y+r.H/2
				white := ui.RGB(255, 255, 255)
				p.Fill(ui.Rect{X: cx - armW/2, Y: cy - armLen/2, W: armW, H: armLen}, white, armW/2)
				p.Fill(ui.Rect{X: cx - armLen/2, Y: cy - armW/2, W: armLen, H: armW}, white, armW/2)
			})
			if fab.Clicked() {
				a.openEditor("")
			}
		})
	})
}

func (a *App) machineRow(c *ui.Context, it machineItem) {
	t := c.Theme()
	id := it.Machine.ID
	status := it.Status
	label := statusText(status)
	color := statusColor(t, status)
	title := it.Machine.DisplayName()
	subtitle := rowSubtitle(it)

	content := func() {
		row := mobile.ListRow(c, mobile.RowOptions{
			Title:    title,
			Subtitle: subtitle,
			Trailing: func() {
				ui.Column(c).AlignItems(ui.End).Gap(2).Children(func() {
					if it.IsDefault {
						ui.Text(c, "默认").FontSize(10.5).FontWeight(600).TextColor(t.Accent)
					}
					ui.Text(c, label).FontSize(12).TextColor(color)
					if it.Waiting > 0 {
						ui.Textf(c, "%d 个等待输入", it.Waiting).FontSize(11).TextColor(t.Warning)
					} else if it.Active > 0 {
						ui.Textf(c, "%d 个运行中", it.Active).FontSize(11).TextColor(t.Accent)
					}
				})
			},
			Disclosure: true,
		})
		if row.Clicked() {
			a.openMachine(id)
		}
	}
	mobile.SwipeRow(c.Key(id), nil, mobile.SwipeOptions{
		Trailing: []mobile.SwipeAction{
			{Label: "编辑", OnTap: func() { a.openEditor(id) }},
			{Label: "删除", Destructive: true, OnTap: func() { a.askDelete(id) }},
		},
	}, content)
}

// listFooter is the summary card under the device list: total / online count
// and the pull-to-refresh / swipe hint.
func (a *App) listFooter(c *ui.Context, total, online int) {
	t := c.Theme()
	ui.Row(c).FillWidth().Padding(12, 14).Radius(16).Background(t.Surface).
		Border(1, t.Border).AlignItems(ui.Center).Gap(10).Children(func() {
		ui.Column(c).Grow(1).Basis(0).Gap(3).Children(func() {
			ui.Textf(c, "共 %d 台设备", total).FontSize(13).FontWeight(600)
			ui.Text(c, "下拉刷新状态 · 向左滑动设备可编辑或删除").FontSize(12).TextColor(t.TextMuted)
		})
		pillColor := t.TextMuted
		label := "全部离线"
		if online > 0 {
			pillColor = t.Success
			label = fmt.Sprintf("%d 在线", online)
		}
		pill := ui.Row(c).Padding(4, 10).Radius(999).Background(pillColor.Alpha(0.12))
		pill.Children(func() {
			ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(pillColor)
		})
	})
}

func (a *App) askDelete(id string) {
	a.mu.Lock()
	repo := a.repo
	a.mu.Unlock()
	if repo == nil {
		return
	}
	m, ok := repo.Get(id)
	if !ok {
		return
	}
	a.deleteID = id
	a.deleteLabel = m.DisplayName()
	a.confirmDelete = true
}

func (a *App) deleteModal(c *ui.Context) {
	t := c.Theme()
	ui.Modal(c, &a.confirmDelete, func() {
		name := a.deleteLabel
		ui.Text(c, "删除设备").FontSize(18).Bold()
		ui.Textf(c, "确定删除「%s」吗？保存的连接密钥与 Cookie 也会一并删除。", name).TextColor(t.TextMuted)
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c, "取消").Clicked() {
				a.confirmDelete = false
			}
			if ui.PrimaryButton(c, "删除").Clicked() {
				id := a.deleteID
				a.confirmDelete = false
				a.removeMachine(id)
			}
		})
	})
}

func (a *App) removeMachine(id string) {
	a.mu.Lock()
	repo := a.repo
	home := a.home
	a.mu.Unlock()
	if repo == nil {
		return
	}
	m, ok := repo.Get(id)
	if !ok {
		return
	}
	if err := repo.Remove(id); err != nil {
		a.flash("删除失败：" + err.Error())
		return
	}
	clearWebViewCookie(m.BaseURL)
	a.dropRuntime(id)
	a.flash("已删除「" + m.DisplayName() + "」")
	if home != nil {
		home.Update(func() {})
	}
}

func (a *App) settingsView(c *ui.Context) {
	t := c.Theme()
	ui.Scroll(c).Fill().Children(func() {
		ui.Column(c).Padding(8, 0, 24, 0).Gap(16).Children(func() {
			mobile.Section(c, "设备", func() {
				if mobile.ListRow(c.Key("refresh"), mobile.RowOptions{
					Title:    "刷新全部状态",
					Subtitle: "检查每台设备是否在线，并显示运行中 / 等待输入数量",
				}).Clicked() {
					a.startRefresh(true)
					a.flash("正在刷新设备状态…")
				}
				if mobile.ListRow(c.Key("clear"), mobile.RowOptions{
					Title:    "清除全部已保存凭据",
					Subtitle: "删除所有设备的连接密钥与 Cookie，保留设备列表",
				}).Clicked() {
					a.confirmClear = true
				}
			})
			mobile.Section(c, "通知", func() {
				if mobile.ListRow(c.Key("testNotify"), mobile.RowOptions{
					Title:    "发送测试通知",
					Subtitle: "有会话等待你回答时发送系统通知，点击通知进入对应设备",
				}).Clicked() {
					go a.sendTestNotification()
				}
			})
			mobile.Section(c, "关于", func() {
				mobile.ListRow(c.Key("about"), mobile.RowOptions{
					Title:    "Cursor Bridge",
					Subtitle: "版本 " + mygo.App.Version() + " · 远程控制 Android 客户端",
				})
			})
			ui.Column(c).PaddingX(16).Gap(6).Children(func() {
				for _, line := range []string{
					"· 远程控制网页端保持原样，由电脑上的桥接执行服务（默认端口 3590）提供；本 App 只负责多机管理与登录。",
					"· 手机端仅支持 HTTPS 地址（固定域名 / 快速隧道）；局域网 http 地址不作为手机 Release 构建的支持范围。",
					"· 会话页以 ?shell=1 加载：页内返回先关弹窗，首页返回回到设备列表。",
					"· 当前版本只做前台状态刷新与系统通知（有会话等待输入时提醒）；App 退到后台后状态不会实时更新。",
					"· 连接密钥与 Cookie 保存在系统安全存储（Android Keystore）中，不会写入日志。",
				} {
					ui.Text(c, line).FontSize(12).TextColor(t.TextMuted)
				}
			})
		})
	})
}

func (a *App) clearModal(c *ui.Context) {
	t := c.Theme()
	ui.Modal(c, &a.confirmClear, func() {
		ui.Text(c, "清除全部凭据").FontSize(18).Bold()
		ui.Text(c, "将删除所有设备的连接密钥与 Cookie，设备需要重新验证后才能使用。").TextColor(t.TextMuted)
		ui.Row(c).Gap(8).Justify(ui.End).Children(func() {
			if ui.Button(c, "取消").Clicked() {
				a.confirmClear = false
			}
			if ui.PrimaryButton(c, "清除").Clicked() {
				a.confirmClear = false
				a.clearAllCredentials()
			}
		})
	})
}

func (a *App) clearAllCredentials() {
	a.mu.Lock()
	repo := a.repo
	home := a.home
	a.mu.Unlock()
	if repo == nil {
		return
	}
	if err := repo.ClearAllCredentials(); err != nil {
		a.flash("清除失败：" + err.Error())
		return
	}
	machines := repo.List()
	a.mu.Lock()
	for _, m := range machines {
		if rt := a.runtimes[m.ID]; rt != nil {
			if rt.client != nil {
				rt.client.ClearSession()
				rt.client.SetKey("")
			}
			rt.status = profiles.StatusNeedsAuth
			rt.lastErr = "已清除保存的凭据"
			rt.active = 0
			rt.waiting = 0
			rt.etag = ""
			rt.liveETag = map[string]string{}
			rt.liveWait = map[string]bool{}
		}
	}
	a.mu.Unlock()
	for _, m := range machines {
		clearWebViewCookie(m.BaseURL)
	}
	a.flash("已清除全部保存的凭据")
	if home != nil {
		home.Update(func() {})
	}
}

func rowSubtitle(it machineItem) string {
	m := it.Machine
	if it.LastError != "" && it.Status != profiles.StatusOnline {
		return it.LastError
	}
	parts := make([]string, 0, 2)
	if s := m.SecondaryName(); s != "" {
		parts = append(parts, s)
	}
	if h := bridgeclient.HostNameOf(m.BaseURL); h != "" && h != m.DisplayName() {
		parts = append(parts, h)
	}
	if len(parts) == 0 {
		return m.BaseURL
	}
	return strings.Join(parts, " · ")
}

func statusText(s string) string {
	switch s {
	case profiles.StatusOnline:
		return "在线"
	case profiles.StatusNeedsAuth:
		return "需验证"
	case profiles.StatusRateLimited:
		return "限流中"
	case profiles.StatusOffline:
		return "离线"
	default:
		return "未知"
	}
}

func statusColor(t *ui.Theme, s string) ui.Color {
	switch s {
	case profiles.StatusOnline:
		return t.Success
	case profiles.StatusNeedsAuth, profiles.StatusRateLimited:
		return t.Warning
	case profiles.StatusOffline:
		return t.Danger
	default:
		return t.TextMuted
	}
}
