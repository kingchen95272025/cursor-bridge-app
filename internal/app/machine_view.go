package app

import (
	"github.com/egoist/mygo/ui"
)

// machinePageView renders the currently open machine: a slim native header
// (back to the machine list, machine name, reload) above the embedded WebView.
//
// The system back key (Android sends Escape, then KeyBack, through the native
// UI surface) is handled here: go back in the page's own history when it can
// (closing a modal, returning from a conversation to the in-page list), else
// return to the machine list.
func (a *App) machinePageView(c *ui.Context, mp *machinePage) {
	t := c.Theme()
	root := ui.Box(c).Fill()
	root.Children(func() {
		ui.Column(c).Fill().Children(func() {
			ui.Row(c).FillWidth().Height(44).AlignItems(ui.Center).PaddingX(8).Gap(6).Background(t.Background).Children(func() {
				back := ui.Row(c).Padding(6, 8).Radius(8).Role(ui.RoleButton).Label("返回机器列表")
				back.Children(func() {
					ui.Text(c, "‹ 列表").FontSize(15).FontWeight(600).TextColor(t.Accent)
				})
				if back.Clicked() {
					a.closeMachine()
				}
				ui.Text(c, mp.name).FontSize(16).FontWeight(600).Grow(1).Basis(0).MaxLines(1)
				reload := ui.Row(c).Padding(6, 8).Radius(8).Role(ui.RoleButton).Label("刷新页面")
				reload.Children(func() {
					ui.Text(c, "刷新").FontSize(14).TextColor(t.Accent)
				})
				if reload.Clicked() && mp.web != nil {
					mp.web.Page().Reload()
				}
			})
			ui.Box(c).Grow(1).Basis(0).FillWidth().Children(func() {
				if mp.web != nil {
					ui.WebView(c, mp.web).Fill()
				}
			})
		})
	})
	// Asking for these keys keeps Mygo's native UI surface "back available":
	// Android then delivers back here instead of sending the app to the
	// background, and the escape/back key closes the page's modal or goes back
	// in its history first.
	if root.OverlayShortcut(0, ui.KeyEscape) || root.OverlayShortcut(0, ui.KeyBack) {
		go a.handleMachineBack()
	}
}
