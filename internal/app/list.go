package app

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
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
			if a.tab == 0 {
				a.sortToggleButton(c)
			}
		})
		ui.Box(c).Grow(1).Basis(0).FillWidth().Children(func() {
			if a.tab == 0 {
				if a.sortMode {
					a.machinesSortView(c)
				} else {
					a.machinesView(c)
				}
			} else {
				a.settingsView(c)
			}
		})
		a.tabBar(c)
	})
	a.deleteModal(c)
	a.clearModal(c)
}

// tabBar is the bottom navigation: a hairline, then two 60dp tabs on the
// surface color; the active tab's icon sits in a tinted pill and both icon
// and label take the accent color.
func (a *App) tabBar(c *ui.Context) {
	t := c.Theme()
	ui.Box(c).FillWidth().Height(0.5).Background(t.Border)
	ui.Row(c).FillWidth().Height(60).AlignItems(ui.Center).Background(t.Surface).Children(func() {
		a.tabButton(c, 0, "设备", iconTabDevices)
		a.tabButton(c, 1, "设置", iconTabSettings)
	})
}

func (a *App) tabButton(c *ui.Context, idx int, label string, icon *ui.SVG) {
	t := c.Theme()
	active := a.tab == idx
	color := t.TextMuted
	weight := 500
	if active {
		color = t.Accent
		weight = 600
	}
	item := ui.Column(c.Key(idx)).Grow(1).Basis(0).Height(60).AlignItems(ui.Center).Justify(ui.Center).Gap(3).
		Role(ui.RoleTab).Label(label).Checked(active)
	item.Children(func() {
		pill := ui.Row(c).Height(30).PaddingX(16).Radius(15).AlignItems(ui.Center).Justify(ui.Center)
		if active {
			pill.Background(t.Accent.Alpha(0.12))
		}
		pill.Children(func() {
			ui.Icon(c, icon).FontSize(22).TextColor(color)
		})
		ui.Text(c, label).FontSize(12).FontWeight(weight).TextColor(color).NoWrap()
	})
	if item.Clicked() && !active {
		a.tab = idx
		if idx != 0 {
			a.leaveSortMode()
		}
	}
}

// leaveSortMode clears the device list reorder mode and its drag state.
func (a *App) leaveSortMode() {
	a.sortMode = false
	a.sortDragID = ""
	for id, p := range a.sortOffsets {
		*p = ui.Point{}
		delete(a.sortOffsets, id)
	}
}

// Device list drag reorder: in sort mode cards have a fixed height so the
// vertical drag offset maps straight onto slot indices, and each card is a
// vertical Draggable (touch drags reorder instead of scrolling).
const (
	sortRowHeight = 54 // DIP, fixed: the drag offset maps to slot indices
	sortRowGap    = 8
	sortRowSlot   = sortRowHeight + sortRowGap
)

// sortReorderTarget maps the vertical drag offset of the card at index (of
// count cards, one every sortRowSlot) to the slot it would land in.
func sortReorderTarget(index, count int, offsetY float32) int {
	if count <= 0 {
		return 0
	}
	target := index + int(math.Round(float64(offsetY/sortRowSlot)))
	if target < 0 {
		target = 0
	}
	if target > count-1 {
		target = count - 1
	}
	return target
}

// sortOffsetFor returns the persistent drag offset of one card (Draggable
// writes into it; each card needs its own, a shared one would move them all).
func (a *App) sortOffsetFor(id string) *ui.Point {
	if a.sortOffsets == nil {
		a.sortOffsets = map[string]*ui.Point{}
	}
	p := a.sortOffsets[id]
	if p == nil {
		p = &ui.Point{}
		a.sortOffsets[id] = p
	}
	return p
}

func (a *App) sortOffsetY(id string) float32 {
	if p := a.sortOffsets[id]; p != nil {
		return p.Y
	}
	return 0
}

func (a *App) resetSortOffset(id string) {
	if p := a.sortOffsets[id]; p != nil {
		*p = ui.Point{}
	}
}

// sortToggleButton is the title-row text button entering or leaving the
// device reorder mode ("排序" / "完成"); it shows with at least two devices.
func (a *App) sortToggleButton(c *ui.Context) {
	t := c.Theme()
	a.mu.Lock()
	repo := a.repo
	a.mu.Unlock()
	if repo == nil || (len(repo.List()) < 2 && !a.sortMode) {
		return
	}
	label := "排序"
	if a.sortMode {
		label = "完成"
	}
	ui.Box(c).Grow(1).Basis(0)
	btn := ui.Row(c.Key("sortToggle")).Padding(6, 12).Radius(12).Role(ui.RoleButton).Label(label)
	btn.Children(func() {
		ui.Text(c, label).FontSize(14).FontWeight(600).TextColor(t.Accent)
	})
	if btn.Clicked() {
		if a.sortMode {
			a.leaveSortMode()
		} else {
			a.sortMode = true
			a.sortDragID = ""
			for _, p := range a.sortOffsets {
				*p = ui.Point{}
			}
		}
	}
}

// machinesSortView is the device list in reorder mode: one fixed-height card
// per device that a finger drags vertically. While a card is dragged, the
// card it would land on shows an accent border; releasing saves the new order
// (Repo.Move). Touch drags reorder instead of scrolling, so the mode fits the
// handful of devices a user keeps (about a dozen fit a phone screen).
func (a *App) machinesSortView(c *ui.Context) {
	t := c.Theme()
	items := a.snapshotMachines()
	n := len(items)
	if n == 0 {
		a.leaveSortMode()
		a.machinesView(c)
		return
	}
	dragIndex := -1
	for i, it := range items {
		if it.Machine.ID == a.sortDragID {
			dragIndex = i
			break
		}
	}
	if a.sortDragID != "" && dragIndex < 0 {
		// The dragged device vanished (deleted elsewhere): drop the state.
		a.resetSortOffset(a.sortDragID)
		a.sortDragID = ""
	}
	targetIndex := -1
	if dragIndex >= 0 {
		targetIndex = sortReorderTarget(dragIndex, n, a.sortOffsetY(a.sortDragID))
	}
	ui.Column(c).Fill().Children(func() {
		ui.Text(c, "按住设备卡片上下拖动调整顺序，松手后自动保存").FontSize(12).TextColor(t.TextMuted).Padding(4, 16, 8, 16)
		ui.Scroll(c).Fill().Children(func() {
			ui.Column(c).Padding(4, 16, 40, 16).Gap(sortRowGap).Children(func() {
				for i, it := range items {
					a.machineSortRow(c, it, i, n, dragIndex, targetIndex)
				}
			})
		})
	})
}

// machineSortRow is one card of the reorder list. The card itself is the
// vertical Draggable: a press inside it takes the drag (touch does not scroll),
// the offset is bounded to the first and last slot, and DragEnded commits the
// move through Repo.Move.
func (a *App) machineSortRow(c *ui.Context, it machineItem, index, count, dragIndex, targetIndex int) {
	t := c.Theme()
	id := it.Machine.ID
	offset := a.sortOffsetFor(id)
	row := ui.Row(c.Key("sort|"+id)).FillWidth().Height(sortRowHeight).Background(t.Surface).
		Radius(14).Border(1, t.Border).PaddingX(14).AlignItems(ui.Center).Gap(10)
	bounds := &ui.Rect{Y: -float32(index) * sortRowSlot, H: float32(count-1) * sortRowSlot}
	row.Draggable(offset, ui.DraggableOptions{Axis: ui.Vertical, Bounds: bounds, Rigid: true})
	dragging := row.Dragging()
	_, _, ended := row.DragEnded()
	switch {
	case dragging:
		a.sortDragID = id
		row.ZIndex(10).Shadow(0, 8, 18, 0, t.Accent.Alpha(0.22)).Border(1.5, t.Accent)
	case ended && a.sortDragID == id:
		target := sortReorderTarget(index, count, offset.Y)
		a.sortDragID = ""
		*offset = ui.Point{}
		if target != index {
			a.moveMachine(index, target)
		}
	case a.sortDragID == id:
		// The press was cancelled: the card springs back, drop the state.
		a.sortDragID = ""
		*offset = ui.Point{}
	}
	if targetIndex == index && dragIndex >= 0 && targetIndex != dragIndex {
		row.Border(1.5, t.Accent)
	}
	row.Children(func() {
		a.machineLogoTile(c, it.Machine, 32)
		ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
			ui.Text(c, it.Machine.DisplayName()).FontSize(15).FontWeight(500).NoWrap()
			line := statusText(it.Status)
			color := statusColor(t, it.Status)
			if it.Waiting > 0 {
				line += fmt.Sprintf(" · %d 个等待输入", it.Waiting)
			} else if it.Active > 0 {
				line += fmt.Sprintf(" · %d 个运行中", it.Active)
			}
			ui.Text(c, line).FontSize(12).TextColor(color).NoWrap()
		})
		// Drag handle: three short bars on the right (the whole card drags).
		ui.Box(c).Size(24, 24).Draw(func(p *ui.Painter, r ui.Rect) {
			cx := r.X + r.W/2
			cy := r.Y + r.H/2
			for _, dy := range []float32{-5, 0, 5} {
				p.Fill(ui.Rect{X: cx - 7, Y: cy + dy - 1, W: 14, H: 2}, t.TextMuted, 1)
			}
		})
	})
}

// moveMachine saves one drag release: reorder the machine list and repaint.
// It runs inside a view build (DragEnded), so the repaint is posted.
func (a *App) moveMachine(from, to int) {
	a.mu.Lock()
	repo := a.repo
	home := a.home
	a.mu.Unlock()
	if repo == nil {
		return
	}
	if err := repo.Move(from, to); err != nil {
		go a.flash("保存设备顺序失败：" + err.Error())
		return
	}
	if home != nil {
		go home.Update(func() {})
	}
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
		// Custom row (instead of mobile.ListRow) so the logo badge sits on the
		// left and long host names stay on one line (ellipsis).
		rowLabel := title
		if subtitle != "" {
			rowLabel += ", " + subtitle
		}
		row := ui.Row(c).FillWidth().MinHeight(56).AlignItems(ui.Center).Padding(10, 14).Gap(12).
			Role(ui.RoleButton).Label(rowLabel)
		row.Children(func() {
			a.machineLogoTile(c, it.Machine, 40)
			ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
				ui.Text(c, title).FontSize(16).MaxLines(1)
				if subtitle != "" {
					ui.Text(c, subtitle).FontSize(14).TextColor(t.TextMuted).MaxLines(1)
				}
			})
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
			ui.Text(c, "›").FontSize(20).TextColor(t.TextMuted)
		})
		mobile.Ink(row)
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
	a.dropNotifyState(id)
	a.removeMachineLogo(id)
	a.flash("已删除「" + m.DisplayName() + "」")
	if home != nil {
		home.Update(func() {})
	}
}

// settingsView is the settings tab: an app hero card, then grouped cards
// for devices, notifications, updates and about.
func (a *App) settingsView(c *ui.Context) {
	up := a.snapshotUpdate()
	t := c.Theme()
	ui.Scroll(c).Fill().Children(func() {
		ui.Column(c).Padding(12, 16, 28, 16).Gap(14).Children(func() {
			a.settingsHero(c)

			settingsGroup(c, "设备", func() {
				a.settingsRow(c, settingsRowOptions{
					key:      "refresh",
					icon:     iconRefresh,
					tint:     t.Accent,
					title:    "刷新全部状态",
					subtitle: "检查每台设备是否在线，并显示运行中 / 等待输入数量",
					onClick: func() {
						a.startRefresh(true)
						a.flash("正在刷新设备状态…")
					},
				})
				settingsDivider(c)
				a.settingsRow(c, settingsRowOptions{
					key:      "clear",
					icon:     iconTrash,
					tint:     t.Danger,
					danger:   true,
					title:    "清除全部已保存凭据",
					subtitle: "删除所有设备的连接密钥与 Cookie，保留设备列表",
					onClick:  func() { a.confirmClear = true },
				})
			})

			settingsGroup(c, "通知", func() {
				if !a.notificationsAvailable() {
					ui.Column(c).Padding(12, 14).Gap(6).Children(func() {
						ui.Text(c, "当前环境不支持系统通知").FontSize(13).FontWeight(500)
						ui.Text(c, "系统通知只在 App 运行时生效；网页与浏览器环境不会发送系统通知。").FontSize(12).TextColor(t.TextMuted)
					})
					return
				}
				prefs := a.notifyPrefsSnapshot()
				a.settingsToggleRow(c, settingsToggleOptions{
					key:      "notifyDone",
					icon:     iconDone,
					tint:     t.Success,
					title:    "任务完成",
					subtitle: "会话回复完成时提醒",
					value:    prefs.Done,
					onChange: func(on bool) { a.setNotifyPref(NotifyDone, on) },
				})
				settingsDivider(c)
				a.settingsToggleRow(c, settingsToggleOptions{
					key:      "notifyFailed",
					icon:     iconAlert,
					tint:     t.Danger,
					title:    "任务失败",
					subtitle: "会话执行失败或出错时提醒",
					value:    prefs.Failed,
					onChange: func(on bool) { a.setNotifyPref(NotifyFailed, on) },
				})
				settingsDivider(c)
				a.settingsToggleRow(c, settingsToggleOptions{
					key:      "notifyApproval",
					icon:     iconShield,
					tint:     t.Warning,
					title:    "工具授权（审批）",
					subtitle: "等待你批准命令、写文件等操作时提醒",
					value:    prefs.Approval,
					onChange: func(on bool) { a.setNotifyPref(NotifyApproval, on) },
				})
				settingsDivider(c)
				a.settingsToggleRow(c, settingsToggleOptions{
					key:      "notifyQuestion",
					icon:     iconQuestion,
					tint:     t.Accent,
					title:    "等待回答（问答）",
					subtitle: "会话向你提问等待回答时提醒",
					value:    prefs.Question,
					onChange: func(on bool) { a.setNotifyPref(NotifyQuestion, on) },
				})
				settingsDivider(c)
				a.settingsToggleRow(c, settingsToggleOptions{
					key:      "notifyBotDone",
					icon:     iconDone,
					tint:     t.Success,
					title:    "Bot 自动任务完成",
					subtitle: "仅 Bot 模式开启时会出现",
					value:    prefs.BotDone,
					onChange: func(on bool) { a.setNotifyPref(NotifyBotDone, on) },
				})
				settingsDivider(c)
				a.settingsToggleRow(c, settingsToggleOptions{
					key:      "notifyBotFailed",
					icon:     iconAlert,
					tint:     t.Danger,
					title:    "Bot 自动任务失败",
					subtitle: "Bot 自动唤醒运行失败或超时时提醒",
					value:    prefs.BotFailed,
					onChange: func(on bool) { a.setNotifyPref(NotifyBotFailed, on) },
				})
				settingsDivider(c)
				a.settingsToggleRow(c, settingsToggleOptions{
					key:      "notifyBotAsk",
					icon:     iconQuestion,
					tint:     t.Accent,
					title:    "Bot 等待你的回答",
					subtitle: "Bot 会话向你提问时提醒",
					value:    prefs.BotAsk,
					onChange: func(on bool) { a.setNotifyPref(NotifyBotAsk, on) },
				})
				settingsDivider(c)
				a.settingsToggleRow(c, settingsToggleOptions{
					key:      "notifyBotApproval",
					icon:     iconShield,
					tint:     t.Warning,
					title:    "Bot 等待工具授权",
					subtitle: "Bot 会话等待你批准操作时提醒",
					value:    prefs.BotApproval,
					onChange: func(on bool) { a.setNotifyPref(NotifyBotApproval, on) },
				})
				if a.liveNotifySupported() {
					settingsDivider(c)
					liveSub := "任务运行中在通知栏/锁屏实时显示进度；部分 Android 16 / ColorOS 16 机型可显示状态栏胶囊"
					switch {
					case prefs.Live && !prefs.KeepAlive:
						liveSub = "已开启 · 任务运行中实时更新；退后台实时更新需开启「后台保活」"
					case prefs.Live:
						liveSub = "已开启 · 任务运行中在通知栏/锁屏实时更新"
					}
					a.settingsToggleRow(c, settingsToggleOptions{
						key:      "notifyLive",
						icon:     iconActivity,
						tint:     t.Accent,
						title:    "实况通知",
						subtitle: liveSub,
						value:    prefs.Live,
						onChange: func(on bool) { a.setLivePref(on) },
					})
					if notice := a.liveBridgeNotice(); notice != "" {
						settingsDivider(c)
						ui.Column(c).Padding(12, 10).Children(func() {
							ui.Text(c, notice).FontSize(12).TextColor(t.Warning)
						})
					}
				}
				if a.keepAliveSupported() {
					settingsDivider(c)
					keepAliveSub := "退到后台或锁屏时继续检查通知；关闭则仅前台提醒、回前台补发"
					switch {
					case prefs.KeepAlive && a.keepAliveOn.Load():
						keepAliveSub = "已开启 · 后台监听中，常驻通知会显示在通知栏"
					case prefs.KeepAlive:
						keepAliveSub = "已开启，正在启动后台服务…"
					}
					a.settingsToggleRow(c, settingsToggleOptions{
						key:      "notifyKeepAlive",
						icon:     iconBolt,
						tint:     t.Accent,
						title:    "后台保活",
						subtitle: keepAliveSub,
						value:    prefs.KeepAlive,
						onChange: func(on bool) { go a.setKeepAlive(on) },
					})
					if hint := a.keepAliveHintText(); hint != "" {
						settingsDivider(c)
						ui.Column(c).Padding(12, 10).Children(func() {
							ui.Text(c, hint).FontSize(12).TextColor(t.Warning)
						})
					}
					if prefs.KeepAlive {
						settingsDivider(c)
						batterySub := "点击允许本应用忽略电池优化，提高后台存活率"
						if a.keepAliveIgnoringBattery.Load() {
							batterySub = "已忽略电池优化；部分机型还需在系统设置中允许自启动"
						}
						a.settingsRow(c, settingsRowOptions{
							key:      "allowBackground",
							icon:     iconBattery,
							tint:     t.Success,
							title:    "允许后台运行",
							subtitle: batterySub,
							onClick:  func() { go a.requestIgnoreBatteryOptimizations() },
						})
					}
				}
				settingsDivider(c)
				a.settingsRow(c, settingsRowOptions{
					key:      "testNotify",
					icon:     iconBell,
					tint:     t.Accent,
					title:    "发送测试通知",
					subtitle: "按已开启的类型发送示例通知；首次会请求系统通知权限",
					onClick:  func() { go a.sendTestNotification() },
				})
				if issue := a.notifyIssueText(); issue != "" {
					settingsDivider(c)
					ui.Column(c).Padding(12, 14).Gap(4).Children(func() {
						ui.Text(c, "系统通知权限未开启或发送失败").FontSize(13).FontWeight(500).TextColor(t.Warning)
						ui.Text(c, issue).FontSize(12).TextColor(t.TextMuted)
						ui.Text(c, "请在系统设置 › 应用 › Cursor Bridge › 通知中允许，然后返回再试。").FontSize(12).TextColor(t.TextMuted)
					})
				}
			})

			settingsGroup(c, "更新", func() {
				a.settingsUpdateCard(c, up)
			})

			settingsGroup(c, "关于", func() {
				a.settingsAboutCard(c)
			})
		})
	})
}

// settingsHero is the app identity card at the top of the settings page:
// icon, name, version pill and a one-line description.
func (a *App) settingsHero(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).FillWidth().Padding(16, 16).Radius(18).Background(t.Surface).Border(1, t.Border).
		AlignItems(ui.Center).Gap(14).Children(func() {
		badge := ui.Box(c).Size(52, 52).Radius(14).Background(ui.RGB(0, 0, 0)).Clip()
		badge.Children(func() {
			if src := appIconSource(); src != nil {
				ui.Image(c, src).Fill()
			} else {
				ui.Text(c, "CB").FontSize(20).FontWeight(700).TextColor(ui.RGB(255, 255, 255))
			}
		})
		ui.Column(c).Grow(1).Basis(0).Gap(4).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "Cursor Bridge").FontSize(18).FontWeight(600)
				ui.Row(c).Padding(2, 7).Radius(999).Background(t.Accent.Alpha(0.12)).Children(func() {
					ui.Textf(c, "v%s", mygo.App.Version()).FontSize(11).FontWeight(600).TextColor(t.Accent)
				})
			})
			ui.Text(c, "多机远程控制客户端").FontSize(12.5).TextColor(t.TextMuted)
		})
	})
}

// settingsGroup is a rounded card with a small section title above it.
func settingsGroup(c *ui.Context, title string, body func()) {
	t := c.Theme()
	ui.Column(c).FillWidth().Gap(8).Children(func() {
		ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(t.TextMuted).PaddingX(4)
		ui.Column(c).FillWidth().Background(t.Surface).Radius(16).Border(1, t.Border).Clip().Children(body)
	})
}

// settingsDivider is the hairline between rows of a settings card.
func settingsDivider(c *ui.Context) {
	ui.Row(c).FillWidth().PaddingX(14).Children(func() {
		ui.Box(c).FillWidth().Height(0.5).Background(c.Theme().Border)
	})
}

// openExternal opens a web page with the system browser, off the render
// callback (mygo.Shell.OpenExternal blocks until the system takes the URL).
func openExternal(url string) {
	go func() { _ = mygo.Shell.OpenExternal(url) }()
}

type settingsRowOptions struct {
	key      string
	icon     *ui.SVG
	tint     ui.Color
	danger   bool
	title    string
	subtitle string
	trailing func()
	onClick  func()
}

// settingsRow is one tappable row inside a settings card: a tinted icon
// badge, the title and subtitle, an optional trailing element (a pill) and
// a chevron. It ripples like the Material list rows of the device list.
func (a *App) settingsRow(c *ui.Context, o settingsRowOptions) {
	t := c.Theme()
	label := o.title
	if o.subtitle != "" {
		label += ", " + o.subtitle
	}
	ctx := c
	if o.key != "" {
		ctx = c.Key(o.key)
	}
	row := ui.Row(ctx).FillWidth().Padding(12, 14).AlignItems(ui.Center).Gap(12).
		Role(ui.RoleButton).Label(label)
	row.Children(func() {
		if o.icon != nil {
			ui.Box(c).Size(34, 34).Radius(10).Background(o.tint.Alpha(0.12)).
				AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Icon(c, o.icon).FontSize(18).TextColor(o.tint)
			})
		}
		ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
			title := ui.Text(c, o.title).FontSize(15).FontWeight(500)
			if o.danger {
				title.TextColor(t.Danger)
			}
			if o.subtitle != "" {
				ui.Text(c, o.subtitle).FontSize(12.5).TextColor(t.TextMuted)
			}
		})
		if o.trailing != nil {
			o.trailing()
		}
		ui.Text(c, "›").FontSize(20).TextColor(t.TextMuted)
	})
	mobile.Ink(row)
	if row.Clicked() && o.onClick != nil {
		o.onClick()
	}
}

// settingsPill builds a trailing status pill for a settings row.
func settingsPill(c *ui.Context, label string, color ui.Color) func() {
	return func() {
		ui.Row(c).Padding(3, 9).Radius(999).Background(color.Alpha(0.12)).Children(func() {
			ui.Text(c, label).FontSize(11.5).FontWeight(600).TextColor(color)
		})
	}
}

type settingsToggleOptions struct {
	key      string
	icon     *ui.SVG
	tint     ui.Color
	title    string
	subtitle string
	value    bool
	onChange func(bool)
}

// settingsToggleRow is one notification-type switch inside a settings card:
// the same icon badge + title + subtitle as settingsRow, with a switch as the
// trailing control instead of a chevron. The switch works on a local copy and
// reports the new value through onChange. The whole row is tappable too: a
// tap on the title or icon flips the switch, while a tap on the switch itself
// is handled by the switch alone (the innermost hit target), so the two never
// toggle twice. The row carries the checked state because a button's children
// are presentational to assistive technology: the switch inside is not read
// on its own.
func (a *App) settingsToggleRow(c *ui.Context, o settingsToggleOptions) {
	t := c.Theme()
	label := o.title
	if o.subtitle != "" {
		label += ", " + o.subtitle
	}
	ctx := c
	if o.key != "" {
		ctx = c.Key(o.key)
	}
	v := o.value
	row := ui.Row(ctx).FillWidth().Padding(12, 14).AlignItems(ui.Center).Gap(12).
		Role(ui.RoleButton).Label(label).Checked(v)
	row.Children(func() {
		if o.icon != nil {
			ui.Box(c).Size(34, 34).Radius(10).Background(o.tint.Alpha(0.12)).
				AlignItems(ui.Center).Justify(ui.Center).Children(func() {
				ui.Icon(c, o.icon).FontSize(18).TextColor(o.tint)
			})
		}
		ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
			ui.Text(c, o.title).FontSize(15).FontWeight(500)
			if o.subtitle != "" {
				ui.Text(c, o.subtitle).FontSize(12.5).TextColor(t.TextMuted)
			}
		})
		if sw := ui.Switch(c, &v).Label(o.title); sw.Changed() && o.onChange != nil {
			o.onChange(v)
		}
	})
	mobile.Ink(row)
	// Clicked is read every frame so the row stays a click target; a tap on
	// the switch leaves v already flipped by the switch and row.Clicked false.
	if row.Clicked() && o.onChange != nil {
		o.onChange(!v)
	}
}

// settingsUpdateCard is the update section: check GitHub Releases for a newer
// version, download its APK and open the system installer, plus the entry to
// the paged release history.
func (a *App) settingsUpdateCard(c *ui.Context, st updateState) {
	t := c.Theme()
	subtitle := fmt.Sprintf("当前版本 v%s · 数据源 GitHub Releases", mygo.App.Version())
	var trailing func()
	switch {
	case st.checking:
		trailing = settingsPill(c, "检查中…", t.TextMuted)
	case st.checked && st.haveNew:
		trailing = settingsPill(c, "有新版本", t.Accent)
	case st.checked && st.err == "":
		trailing = settingsPill(c, "已是最新", t.Success)
	}
	a.settingsRow(c, settingsRowOptions{
		key:      "checkUpdate",
		icon:     iconDownload,
		tint:     t.Accent,
		title:    "检查更新",
		subtitle: subtitle,
		trailing: trailing,
		onClick: func() {
			if !st.checking {
				// Off the render callback: checkUpdate repaints the window,
				// and repainting from inside a frame is not a thing to do.
				go a.checkUpdate()
			}
		},
	})
	if st.err != "" {
		settingsDivider(c)
		ui.Column(c).Padding(12, 14).Children(func() {
			ui.Text(c, st.err).FontSize(12.5).TextColor(t.Danger)
		})
	}
	if st.checked && st.haveNew && st.latest != nil {
		settingsDivider(c)
		ui.Column(c).Padding(12, 14).Gap(8).Children(func() {
			ui.Textf(c, "发现新版本 %s", st.latest.TagName).FontSize(15).FontWeight(600)
			body := strings.TrimSpace(st.latest.Body)
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, "更新说明").FontSize(13).FontWeight(600).Grow(1).Basis(0)
				full := ui.Row(c.Key("updateNotesFullscreen")).Padding(4, 10).Radius(10).
					Role(ui.RoleButton).Label("全屏")
				full.Children(func() {
					ui.Text(c, "全屏").FontSize(13).FontWeight(600).TextColor(t.Accent)
				})
				if full.Clicked() {
					a.openReleaseReader(*st.latest, nil)
				}
			})
			if body == "" {
				ui.Text(c, "该版本没有更新说明").FontSize(12.5).TextColor(t.TextMuted)
			} else {
				// The complete notes in a height-limited scroll box: long
				// bodies scroll instead of being cut to a summary. A new
				// release starts at the top again.
				if a.updateNotesTag != st.latest.TagName {
					a.updateNotesTag = st.latest.TagName
					a.updateNotesScroll.X, a.updateNotesScroll.Y = 0, 0
				}
				notes := ui.Scroll(c).FillWidth().MaxHeight(200).TrackScroll(&a.updateNotesScroll)
				notes.Children(func() {
					ui.Column(c).FillWidth().Children(func() {
						markdown.View(c, body, nil)
					})
				})
			}
			label := "下载并安装 " + st.latest.TagName
			disabled := false
			switch {
			case st.downloading:
				disabled = true
				if st.progress >= 0 {
					label = fmt.Sprintf("正在下载… %d%%", st.progress)
				} else {
					label = "正在下载…"
				}
			case st.downloaded != "" && st.installed:
				label = "再次安装"
			case st.downloaded != "":
				label = "安装已下载的安装包"
			}
			if ui.PrimaryButton(c, label).Disabled(disabled).FillWidth().Height(44).Clicked() {
				if st.downloaded != "" {
					go a.installDownloaded()
				} else {
					go a.startUpdateDownload()
				}
			}
			if st.downloaded != "" {
				ui.Text(c, "下载完成。若系统提示需要授权，请允许本应用「安装未知应用」后再点一次安装。").FontSize(12).TextColor(t.TextMuted)
			}
		})
	}
	settingsDivider(c)
	a.settingsRow(c, settingsRowOptions{
		key:      "releaseHistory",
		icon:     iconHistory,
		tint:     t.Accent,
		title:    "查看历史更新记录",
		subtitle: "按版本查看历次发布说明，支持全屏阅读",
		onClick:  func() { a.openReleaseHistory() },
	})
}

// settingsAboutCard holds the project links (GitHub repository and releases)
// and the app's usage notes at the bottom of the page.
func (a *App) settingsAboutCard(c *ui.Context) {
	t := c.Theme()
	a.settingsRow(c, settingsRowOptions{
		key:      "githubRepo",
		icon:     iconLink,
		tint:     t.Accent,
		title:    "GitHub 项目",
		subtitle: "项目介绍与源码：" + strings.TrimPrefix(updateRepoURL, "https://"),
		onClick:  func() { openExternal(updateRepoURL) },
	})
	settingsDivider(c)
	a.settingsRow(c, settingsRowOptions{
		key:      "githubReleases",
		icon:     iconDownload,
		tint:     t.Accent,
		title:    "下载安装包",
		subtitle: "在浏览器打开 Releases 页面，自行下载 APK",
		onClick:  func() { openExternal(updateReleasesURL) },
	})
	settingsDivider(c)
	ui.Column(c).Padding(12, 14).Gap(8).Children(func() {
		for _, line := range []string{
			"远程控制网页端保持原样，由电脑上的桥接执行服务（默认端口 3590）提供；本 App 只负责多机管理与登录。",
			"手机端仅支持 HTTPS 地址（固定域名 / 快速隧道）；局域网 http 地址不作为手机 Release 构建的支持范围。",
			"会话页以 ?shell=1 加载：页内返回先关弹窗，首页返回回到设备列表。",
			"系统通知支持任务完成、任务失败、工具授权与等待回答；默认仅 App 前台运行时提醒，回到 App 时补发后台期间完成的任务；设置页开启「后台保活」后由前台服务在后台持续检查（会显示一条常驻通知）。",
			"设置页开启「实况通知」后，有任务运行时会有一条随进度实时更新的常驻通知（退后台更新需开启「后台保活」）；部分 Android 16 / ColorOS 16 机型可显示状态栏胶囊。",
			"连接密钥与 Cookie 保存在系统安全存储（Android Keystore）中，不会写入日志。",
		} {
			ui.Text(c, "· "+line).FontSize(12).TextColor(t.TextMuted)
		}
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
		}
	}
	a.mu.Unlock()
	a.dropAllNotifyStates()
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
