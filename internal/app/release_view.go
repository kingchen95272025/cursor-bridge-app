package app

import (
	"strings"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
	"github.com/egoist/mygo/ui/mobile"
)

// setSystemBarsHidden hides or restores the system bars for the release
// notes reader's full-screen mode. Tests swap it to record the calls.
var setSystemBarsHidden = func(hidden bool) { mygo.SystemBars.SetHidden(hidden) }

// releaseHistoryPage is the pushed "历史更新记录" page: the paged list of
// releases; tapping one opens its full notes in a releaseReader.
type releaseHistoryPage struct {
	app *App
	win *mygo.Window
	bg  string
}

// openReleaseHistory creates the release history page and pushes it over the
// root window. The list is cached in memory: page 1 is fetched the first
// time, and reopening shows what was already loaded.
func (a *App) openReleaseHistory() *releaseHistoryPage {
	p := &releaseHistoryPage{app: a}
	a.mu.Lock()
	home := a.home
	loaded := a.releaseHistory.loaded || a.releaseHistory.loading
	a.mu.Unlock()
	if home == nil {
		return p
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:   "历史更新记录",
		Hidden:  true,
		Content: ui.View(p.view),
	})
	p.win = win
	a.mu.Lock()
	a.releaseHistoryWin = win
	a.mu.Unlock()
	win.OnClose(func(*mygo.CloseEvent) { a.releaseHistoryClosed(win) })
	win.OnClosed(func() { a.releaseHistoryClosed(win) })
	a.releaseHistoryScroll.X, a.releaseHistoryScroll.Y = 0, 0
	home.Push(win)
	if !loaded {
		go a.loadReleaseHistoryPage()
	}
	return p
}

// releaseHistoryClosed forgets the history window once it closed (back arrow
// or back gesture), keeping the cached list for the next open.
func (a *App) releaseHistoryClosed(win *mygo.Window) {
	a.mu.Lock()
	if a.releaseHistoryWin == win {
		a.releaseHistoryWin = nil
	}
	a.mu.Unlock()
}

func (p *releaseHistoryPage) view(c *ui.Context) {
	t := c.Theme()
	bg := pageBackgroundForTheme(t.Dark)
	if p.bg != bg {
		p.bg = bg
		if p.win != nil {
			_ = p.win.SetBackgroundColor(bg)
		}
	}
	th := *t
	th.Background = ui.Hex(bg)
	c.SetTheme(&th)
	t = c.Theme()
	st := p.app.snapshotReleaseHistory()
	sc := &p.app.releaseHistoryScroll
	// Near the bottom of the list, fetch the next page on its own. The load
	// is posted off this render callback; loadReleaseHistoryPage drops
	// duplicate calls.
	if st.hasMore && !st.loading && st.err == "" && sc.MaxY > 0 && sc.Y >= sc.MaxY-120 {
		go p.app.loadReleaseHistoryPage()
	}
	ui.Column(c).Fill().Background(ui.Hex(bg)).Children(func() {
		ui.Scroll(c).Fill().TrackScroll(sc).Children(func() {
			ui.Column(c).FillWidth().Padding(12, 16, 32, 16).Gap(12).Children(func() {
				if len(st.items) > 0 {
					p.releaseList(c, st.items)
				} else if st.loaded && !st.loading && st.err == "" {
					ui.Column(c).FillWidth().Padding(28, 12).AlignItems(ui.Center).Gap(6).Children(func() {
						ui.Text(c, "暂无更新记录").FontSize(15).FontWeight(600)
						ui.Text(c, "发布新版本后，这里会显示历史更新说明").FontSize(12.5).TextColor(t.TextMuted).TextAlign(ui.Center)
					})
				}
				p.releaseFooter(c, st)
			})
		})
	})
}

// releaseList is the card of release rows, separated by hairlines like the
// settings cards.
func (p *releaseHistoryPage) releaseList(c *ui.Context, items []updateRelease) {
	t := c.Theme()
	ui.Column(c).FillWidth().Background(t.Surface).Radius(16).Border(1, t.Border).Clip().Children(func() {
		for i, rel := range items {
			p.releaseRow(c, rel)
			if i < len(items)-1 {
				settingsDivider(c)
			}
		}
	})
}

func (p *releaseHistoryPage) releaseRow(c *ui.Context, rel updateRelease) {
	t := c.Theme()
	title := strings.TrimSpace(rel.TagName)
	if title == "" {
		title = "未命名版本"
	}
	date := formatReleaseDate(rel.PublishedAt)
	label := title
	if date != "" {
		label += "，" + date
	}
	row := ui.Row(c.Key("release|"+title)).FillWidth().Padding(12, 14).AlignItems(ui.Center).Gap(12).
		Role(ui.RoleButton).Label(label)
	row.Children(func() {
		ui.Column(c).Grow(1).Basis(0).Gap(3).Children(func() {
			ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
				ui.Text(c, title).FontSize(15).FontWeight(600)
				if date != "" {
					ui.Text(c, date).FontSize(12).TextColor(t.TextMuted)
				}
			})
			if name := strings.TrimSpace(rel.Name); name != "" && name != rel.TagName {
				ui.Text(c, name).FontSize(13).FontWeight(500).MaxLines(1)
			}
			if summary := releaseSummary(rel.Body, 2, 80); summary != "" {
				ui.Text(c, summary).FontSize(12.5).TextColor(t.TextMuted).MaxLines(2)
			}
		})
		ui.Text(c, "›").FontSize(20).TextColor(t.TextMuted)
	})
	mobile.Ink(row)
	if row.Clicked() {
		p.app.openReleaseReader(rel, p.win)
	}
}

// releaseFooter shows the list's loading state: loading, a failed page to
// retry, a load-more button, or the end-of-list count.
func (p *releaseHistoryPage) releaseFooter(c *ui.Context, st releaseHistoryState) {
	t := c.Theme()
	switch {
	case st.err != "":
		row := ui.Row(c.Key("releaseRetry")).FillWidth().Background(t.Surface).Radius(14).Border(1, t.Border).
			Padding(12, 14).AlignItems(ui.Center).Gap(10).Role(ui.RoleButton).Label("加载失败，点击重试")
		row.Children(func() {
			ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
				ui.Text(c, "加载失败："+st.err).FontSize(12.5).TextColor(t.Danger)
				ui.Text(c, "点击重试").FontSize(12.5).FontWeight(600).TextColor(t.Accent)
			})
		})
		mobile.Ink(row)
		if row.Clicked() && !st.loading {
			go p.app.loadReleaseHistoryPage()
		}
	case st.loading || (!st.loaded && len(st.items) == 0):
		ui.Row(c).FillWidth().Padding(8, 8).Justify(ui.Center).Children(func() {
			ui.Text(c, "正在加载…").FontSize(12.5).TextColor(t.TextMuted)
		})
	case len(st.items) == 0:
		// The empty state above the footer says it all.
	case st.hasMore:
		btn := ui.Row(c.Key("releaseLoadMore")).FillWidth().Padding(12, 14).Radius(14).Background(t.Surface).
			Border(1, t.Border).AlignItems(ui.Center).Justify(ui.Center).Role(ui.RoleButton).Label("加载更多")
		btn.Children(func() {
			ui.Text(c, "加载更多").FontSize(14).FontWeight(600).TextColor(t.Accent)
		})
		mobile.Ink(btn)
		if btn.Clicked() && !st.loading {
			go p.app.loadReleaseHistoryPage()
		}
	default:
		ui.Textf(c, "已显示全部 %d 个版本", len(st.items)).FontSize(12.5).TextColor(t.TextMuted).
			TextAlign(ui.Center).FillWidth()
	}
}

// releaseReader shows one release's complete notes (Markdown) with a
// full-screen toggle that hides the system bars.
type releaseReader struct {
	app        *App
	rel        updateRelease
	win        *mygo.Window
	fullscreen bool
	scroll     ui.ScrollState
	bg         string
}

// openReleaseReader opens rel's complete notes in a window pushed over parent
// (nil: the root window). It returns the reader; win stays nil when there is
// no window to show it in (tests), so the caller can still render view.
func (a *App) openReleaseReader(rel updateRelease, parent *mygo.Window) *releaseReader {
	r := &releaseReader{app: a, rel: rel}
	a.mu.Lock()
	a.releaseReader = r
	home := a.home
	a.mu.Unlock()
	if parent == nil {
		parent = home
	}
	if parent == nil {
		return r
	}
	title := strings.TrimSpace(rel.TagName)
	if title == "" {
		title = "更新说明"
	}
	win := mygo.NewWindow(mygo.WindowOptions{
		Title:   title,
		Hidden:  true,
		Content: ui.View(r.view),
	})
	r.win = win
	win.OnClose(func(*mygo.CloseEvent) { r.windowClosed() })
	win.OnClosed(func() { r.windowClosed() })
	parent.Push(win)
	return r
}

// windowClosed restores the system bars after the reader closed (back arrow,
// back gesture or Close) and clears its full-screen state.
func (r *releaseReader) windowClosed() {
	r.fullscreen = false
	setSystemBarsHidden(false)
	if r.app != nil {
		r.app.mu.Lock()
		if r.app.releaseReader == r {
			r.app.releaseReader = nil
		}
		r.app.mu.Unlock()
	}
}

// toggleFullscreen flips the reader's full-screen mode, hiding or restoring
// the system bars.
func (r *releaseReader) toggleFullscreen() {
	r.fullscreen = !r.fullscreen
	setSystemBarsHidden(r.fullscreen)
	if r.win != nil {
		r.win.Update(func() {})
	}
}

func (r *releaseReader) view(c *ui.Context) {
	t := c.Theme()
	bg := pageBackgroundForTheme(t.Dark)
	if r.bg != bg {
		r.bg = bg
		if r.win != nil {
			_ = r.win.SetBackgroundColor(bg)
		}
	}
	th := *t
	th.Background = ui.Hex(bg)
	c.SetTheme(&th)
	t = c.Theme()
	rel := r.rel
	title := strings.TrimSpace(rel.TagName)
	if title == "" {
		title = "更新说明"
	}
	ui.Column(c).Fill().Background(ui.Hex(bg)).Children(func() {
		ui.Row(c).FillWidth().Padding(12, 16).AlignItems(ui.Center).Gap(10).Children(func() {
			ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
					ui.Text(c, title).FontSize(17).FontWeight(600).NoWrap()
					if date := formatReleaseDate(rel.PublishedAt); date != "" {
						ui.Text(c, date).FontSize(12).TextColor(t.TextMuted).NoWrap()
					}
				})
				if name := strings.TrimSpace(rel.Name); name != "" && name != rel.TagName {
					ui.Text(c, name).FontSize(12.5).TextColor(t.TextMuted).MaxLines(1)
				}
			})
			fullLabel := "全屏"
			if r.fullscreen {
				fullLabel = "退出全屏"
			}
			fullBtn := ui.Row(c.Key("toggleFullscreen")).Padding(6, 12).Radius(12).Role(ui.RoleButton).Label(fullLabel)
			fullBtn.Children(func() {
				ui.Text(c, fullLabel).FontSize(14).FontWeight(600).TextColor(t.Accent)
			})
			if fullBtn.Clicked() {
				r.toggleFullscreen()
			}
		})
		ui.Box(c).FillWidth().Height(0.5).Background(t.Border)
		ui.Scroll(c).Fill().TrackScroll(&r.scroll).Children(func() {
			ui.Column(c).FillWidth().Padding(12, 16, 36, 16).Gap(14).Children(func() {
				if strings.TrimSpace(rel.Body) == "" {
					ui.Text(c, "该版本没有更新说明").FontSize(13).TextColor(t.TextMuted)
				} else {
					markdown.View(c, rel.Body, nil)
				}
				if u := strings.TrimSpace(rel.HTMLURL); u != "" {
					link := ui.Row(c.Key("releaseOnGitHub")).Padding(8, 12).Radius(12).
						Role(ui.RoleButton).Label("在 GitHub 查看").Children(func() {
						ui.Text(c, "在 GitHub 查看").FontSize(14).FontWeight(600).TextColor(t.Accent)
					})
					if link.Clicked() {
						openExternal(u)
					}
				}
			})
		})
	})
}
