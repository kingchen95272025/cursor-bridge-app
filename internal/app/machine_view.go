package app

import (
	"github.com/egoist/mygo/ui"
)

// machinePageView renders the currently open device as a full-screen embedded
// WebView: the page's own header and safe-area padding are the only chrome, so
// there is no extra native title bar above it.
//
// The WebView is placed in the overlay layer covering the whole window and the
// host lets it fill the screen edge to edge (under the status and navigation
// bars too, see WebWindow.insetsChanged in the mygo host patch): the page
// itself keeps its header and dock clear of the bars with the safe-area
// insets the host pushes (window.__mygoSafeArea, see safeAreaOverrideScript).
// Placing the WebView inside the native UI's padded content would leave blank
// bars above the page header and below the composer and make the page height
// jump while it loads.
//
// Android's system back (full-screen back gesture / back key) is delivered to
// the native UI as Escape/KeyBack while this view asks for them: the page's
// own history is tried first (window.__bridgeShellBack closes a modal, the
// drawer or returns from a conversation to its list), and when the page is at
// its home the shell returns to the device list.
func (a *App) machinePageView(c *ui.Context, mp *machinePage) {
	// Paint the surface with the page's background too: the web view (and its
	// empty-page color) sits over it, and any gap around it (before the page
	// paints, or the areas under the system bars the native UI leaves to the
	// theme background) must show the page's color, never the native shell's.
	// As in the device list (list.go), the theme's Background is what the
	// renderer clears the whole surface with, the system bar areas included.
	bg := a.machinePageBackground()
	th := *c.Theme()
	th.Background = ui.Hex(bg)
	c.SetTheme(&th)
	root := ui.Box(c).Fill().Background(ui.Hex(bg))
	if mp.web != nil {
		ui.Overlay(c, func() {
			ui.WebView(c, mp.web).Absolute().Top(0).Left(0).Right(0).Bottom(0)
		})
	}
	// Asking for these keys keeps Mygo's native UI surface "back available":
	// Android then delivers the system back gesture/button here instead of
	// sending the app to the background.
	if root.OverlayShortcut(0, ui.KeyEscape) || root.OverlayShortcut(0, ui.KeyBack) {
		go a.handleMachineBack()
	}
}
