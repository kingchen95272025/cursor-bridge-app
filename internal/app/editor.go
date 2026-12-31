package app

import (
	"context"
	"errors"
	"net/url"
	"strings"
	"sync/atomic"
	"time"

	"github.com/egoist/mygo"
	"github.com/egoist/mygo/plugins/camera"
	"github.com/egoist/mygo/plugins/imagepicker"
	"github.com/egoist/mygo/ui"
	"github.com/kingchen95272025/cursor-bridge-app/internal/bridgeclient"
	"github.com/kingchen95272025/cursor-bridge-app/internal/profiles"
)

var authModeLabels = []string{
	bridgeclient.AuthKey.Label(),
	bridgeclient.AuthTOTP.Label(),
	bridgeclient.AuthKeyTOTP.Label(),
}

func labelForMode(m bridgeclient.AuthMode) string {
	if m == bridgeclient.AuthTOTP {
		return authModeLabels[1]
	}
	if m == bridgeclient.AuthKeyTOTP {
		return authModeLabels[2]
	}
	return authModeLabels[0]
}

func modeFromLabel(s string) bridgeclient.AuthMode {
	switch strings.TrimSpace(s) {
	case authModeLabels[1]:
		return bridgeclient.AuthTOTP
	case authModeLabels[2]:
		return bridgeclient.AuthKeyTOTP
	default:
		return bridgeclient.AuthKey
	}
}

type editorInput struct {
	editID      string
	label       string
	baseURL     string
	mode        bridgeclient.AuthMode
	platform    string
	logoBytes   []byte
	logoChanged bool
	logoCleared bool
	key         string
	totp        string
	allowHTTP   bool
	existing    profiles.Machine
	hasExisting bool
	existingKey string
	existingCk  bridgeclient.CookieRecord
	hasCookie   bool
	setDefault  bool
}

type editor struct {
	app *App
	win *mygo.Window

	closed atomic.Bool

	editID string
	label  string
	url    string
	modeCh string
	key    string
	totp   string

	// Device platform (its default logo) and the logo editor state: pending
	// uploaded PNG bytes + decoded preview, or "use the platform default"
	// after clearing an existing custom logo.
	platformCh  string
	logoBytes   []byte
	logoSource  ui.ImageSource
	logoChanged bool
	logoCleared bool
	logoBusy    bool
	logoErr     string

	hasExisting bool
	existing    profiles.Machine
	existingKey string
	existingCk  bridgeclient.CookieRecord
	hasCookie   bool
	setDefault  bool

	bg   string // last window background set for this editor window
	busy bool
	err  string
	info string

	scanning bool
	cam      *camera.Camera
	scanWin  *mygo.Window
	camErr   string
}

// openEditor pushes the add / edit machine window over the root window.
func (a *App) openEditor(editID string) {
	a.mu.Lock()
	home := a.home
	repo := a.repo
	a.mu.Unlock()
	if home == nil || repo == nil {
		return
	}
	e := &editor{app: a, editID: editID, modeCh: authModeLabels[0], platformCh: platformLabels[0]}
	// The first device becomes the default automatically.
	e.setDefault = repo.DefaultID() == ""
	title := "添加设备"
	if editID != "" {
		m, ok := repo.Get(editID)
		if !ok {
			a.flash("设备不存在")
			return
		}
		e.hasExisting = true
		e.existing = m
		e.label = m.Label
		e.url = m.BaseURL
		e.modeCh = labelForMode(m.AuthMode)
		e.platformCh = labelForPlatform(m.Platform)
		e.existingKey = repo.Key(editID)
		e.setDefault = repo.DefaultID() == editID
		if rec, ok := repo.Cookie(editID); ok {
			e.existingCk = rec
			e.hasCookie = true
		}
		title = "编辑设备"
	}
	e.win = mygo.NewWindow(mygo.WindowOptions{
		Title:   title,
		Hidden:  true,
		Content: ui.View(e.view),
	})
	e.win.OnClose(func(ev *mygo.CloseEvent) {
		e.closed.Store(true)
		e.stopScanNoUpdate()
	})
	e.win.OnClosed(func() {
		e.closed.Store(true)
		e.stopScanNoUpdate()
	})
	home.Push(e.win)
}

func (e *editor) mode() bridgeclient.AuthMode { return modeFromLabel(e.modeCh) }

func formField(c *ui.Context, label string, build func() ui.Element) {
	t := c.Theme()
	ui.Column(c).Padding(12, 14).Gap(6).Children(func() {
		ui.Text(c, label).FontSize(12).FontWeight(600).TextColor(t.TextMuted)
		build()
	})
}

// formCard is a rounded white card holding form rows; a hairline separates
// its direct children.
func formCard(c *ui.Context, build func()) {
	t := c.Theme()
	ui.Column(c).FillWidth().Background(t.Surface).Radius(16).Border(1, t.Border).
		Clip().Dividers(0.5, t.Border).Children(build)
}

func formSection(c *ui.Context, title string) {
	t := c.Theme()
	ui.Text(c, title).FontSize(12).FontWeight(600).TextColor(t.TextMuted).Padding(2, 4, 0, 4)
}

func (e *editor) view(c *ui.Context) {
	t := c.Theme()
	bg := pageBackgroundForTheme(t.Dark)
	if e.bg != bg {
		e.bg = bg
		if e.win != nil {
			_ = e.win.SetBackgroundColor(bg)
		}
	}
	th := *t
	th.Background = ui.Hex(bg)
	c.SetTheme(&th)
	t = c.Theme()
	mode := e.mode()
	ui.Column(c).Fill().Background(ui.Hex(bg)).Children(func() {
		ui.Scroll(c).Fill().Children(func() {
			// Extra bottom padding keeps the action buttons reachable above the
			// on-screen keyboard (the page scrolls).
			ui.Column(c).Padding(10, 16, 140, 16).Gap(12).Children(func() {
				formSection(c, "设备信息")
				formCard(c, func() {
					formField(c, "名称（可选）", func() ui.Element {
						return ui.TextInput(c, &e.label).Placeholder("如：书房电脑").Label("名称").Autocorrect(false)
					})
					formField(c, "设备平台类型", func() ui.Element {
						return ui.Select(c, &e.platformCh, platformLabels).Label("设备平台类型")
					})
					e.logoField(c)
					formField(c, "设备地址（HTTPS）", func() ui.Element {
						return ui.TextInput(c, &e.url).Placeholder("https://cursor.example.com").Label("设备地址").
							Keyboard(ui.KeyboardURL).Autocorrect(false).Capitalize(ui.CapitalizeNone).ReturnKey(ui.ReturnGo)
					})
					ui.Column(c).Padding(12, 14).Gap(10).Children(func() {
						ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
							if ui.Button(c, "扫码添加").Label("扫描二维码").Clicked() {
								e.startScan()
							}
							ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
								ui.Text(c, "扫描控制台二维码").FontSize(13)
								ui.Text(c, "扫码全屏打开相机，识别后自动回填地址").FontSize(11).TextColor(t.TextMuted)
							})
						})
						if e.camErr != "" {
							ui.Text(c, e.camErr).FontSize(12).TextColor(t.Warning)
						}
						ui.Text(c, "地址来自电脑控制台「远程控制」卡片（固定域名或快速隧道）；二维码与链接不含密钥。").FontSize(12).TextColor(t.TextMuted)
					})
				})

				formSection(c, "认证")
				formCard(c, func() {
					ui.Column(c).Padding(12, 14).Gap(6).Children(func() {
						ui.Text(c, "认证方式").FontSize(12).FontWeight(600).TextColor(t.TextMuted)
						ui.Select(c, &e.modeCh, authModeLabels).Label("认证方式")
					})
					if mode.NeedsKey() {
						ph := "在电脑控制台「连接密钥」中复制"
						if e.hasExisting && e.existingKey != "" {
							ph = "留空则沿用已保存的连接密钥"
						}
						formField(c, "连接密钥", func() ui.Element {
							return ui.TextInput(c, &e.key).Placeholder(ph).Label("连接密钥").
								Autocorrect(false).Capitalize(ui.CapitalizeNone)
						})
					}
					if mode.NeedsTOTP() {
						ph := "6 位动态码，或一次性恢复码"
						if e.hasExisting && e.hasCookie {
							ph = "留空则沿用已保存的登录会话；需要时输入 6 位动态码"
						}
						ui.Column(c).Padding(12, 14).Gap(6).Children(func() {
							ui.Text(c, "动态密码").FontSize(12).FontWeight(600).TextColor(t.TextMuted)
							ui.TextInput(c, &e.totp).Placeholder(ph).Label("动态密码").
								Autocorrect(false).Capitalize(ui.CapitalizeNone)
							ui.Text(c, "动态码由 Authenticator App 每 30 秒生成；无法获取时可用绑定动态密码时保存的一次性恢复码。").FontSize(12).TextColor(t.TextMuted)
						})
					}
					if e.hasExisting {
						ui.Column(c).Padding(12, 14).Children(func() {
							ui.Text(c, "编辑时留空的凭据会沿用已保存值；修改地址后旧会话 Cookie 失效，需要重新验证。").FontSize(12).TextColor(t.TextMuted)
						})
					}
				})

				formSection(c, "启动")
				formCard(c, func() {
					ui.Row(c).FillWidth().Padding(12, 14).AlignItems(ui.Center).Gap(10).Children(func() {
						ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
							ui.Text(c, "设为默认设备").FontSize(14)
							ui.Text(c, "打开 App 时直接进入此设备").FontSize(12).TextColor(t.TextMuted)
						})
						ui.Switch(c, &e.setDefault).Label("设为默认设备")
					})
				})

				if e.err != "" {
					ui.Row(c).FillWidth().Padding(10, 12).Radius(12).Background(t.Danger.Alpha(0.10)).Children(func() {
						ui.Text(c, e.err).FontSize(13).TextColor(t.Danger)
					})
				}
				if e.info != "" {
					ui.Text(c, e.info).FontSize(12).TextColor(t.TextMuted).PaddingX(4)
				}

				label := "验证并保存"
				if e.hasExisting {
					label = "保存修改"
				}
				if e.busy {
					label = "正在验证…"
				}
				if ui.PrimaryButton(c, label).Disabled(e.busy).FillWidth().Height(48).Clicked() {
					e.submit()
				}
				if ui.Button(c, "取消").FillWidth().Height(44).Clicked() {
					e.close()
				}
			})
		})
	})
}

// scanView is the full-screen QR scanner page pushed over the editor: the
// camera preview fills the page, with a hint banner on top and a cancel
// button at the bottom. The system back gesture / back arrow pops this page
// (its OnClose stops the camera) and returns to the editor with the form
// intact.
func (e *editor) scanView(c *ui.Context) {
	ui.Box(c).Fill().Children(func() {
		if e.cam != nil {
			ui.WebView(c, e.cam).Fill()
		}
	})
	ui.Overlay(c, func() {
		ui.Row(c).Absolute().Top(14).Left(14).Right(14).Children(func() {
			ui.Row(c).FillWidth().Padding(12, 14).Radius(14).Background(ui.RGB(16, 18, 23).Alpha(0.78)).Children(func() {
				ui.Text(c, "把电脑控制台的二维码对准相机").FontSize(13).FontWeight(600).TextColor(ui.RGB(255, 255, 255))
			})
		})
		ui.Row(c).Absolute().Bottom(24).Left(16).Right(16).Children(func() {
			if ui.Button(c, "取消扫码").Label("取消扫码").FillWidth().Height(48).Clicked() {
				go e.stopScan()
			}
		})
	})
}

// logoPreview is the image shown in the editor's 设备图标 tile: the pending
// upload, else the existing custom logo (unless cleared), else the default
// badge of the selected platform.
func (e *editor) logoPreview() ui.ImageSource {
	if e.logoChanged && e.logoSource != nil {
		return e.logoSource
	}
	if !e.logoCleared && e.hasExisting {
		if src := e.app.customLogoSource(e.existing.ID); src != nil {
			return src
		}
	}
	return defaultLogoSVG(platformFromLabel(e.platformCh))
}

func (e *editor) customLogoActive() bool {
	if e.logoChanged {
		return true
	}
	if e.logoCleared {
		return false
	}
	return e.hasExisting && e.app.hasCustomLogo(e.existing.ID)
}

func (e *editor) logoLabel() string {
	if e.customLogoActive() {
		return "自定义图标"
	}
	return labelForPlatform(platformFromLabel(e.platformCh)) + " 默认图标"
}

func (e *editor) logoHint() string {
	if e.customLogoActive() {
		return "使用你上传的图片，可恢复为平台默认图标"
	}
	return "随设备平台自动带出，也可上传图片自定义"
}

// logoField is the editor row for the device logo: preview tile, state label
// and the pick / reset buttons. The platform selector above it drives the
// default badge live.
func (e *editor) logoField(c *ui.Context) {
	t := c.Theme()
	ui.Column(c).Padding(12, 14).Gap(10).Children(func() {
		ui.Text(c, "设备图标").FontSize(12).FontWeight(600).TextColor(t.TextMuted)
		ui.Row(c).AlignItems(ui.Center).Gap(12).Children(func() {
			tile := ui.Box(c).Size(52, 52).Radius(15).Clip()
			tile.Children(func() {
				if src := e.logoPreview(); src != nil {
					ui.Image(c, src).Fill()
				}
			})
			ui.Column(c).Grow(1).Basis(0).Gap(2).Children(func() {
				ui.Text(c, e.logoLabel()).FontSize(13.5).FontWeight(500)
				ui.Text(c, e.logoHint()).FontSize(12).TextColor(t.TextMuted)
			})
		})
		ui.Row(c).Gap(8).Children(func() {
			label := "选择图片"
			if e.logoBusy {
				label = "正在选择…"
			}
			if ui.Button(c, label).Label("选择设备图标").Clicked() && !e.logoBusy {
				e.pickLogo()
			}
			if e.customLogoActive() {
				if ui.Button(c, "恢复默认").Label("恢复默认图标").Clicked() && !e.logoBusy {
					e.resetLogo()
				}
			}
		})
		if e.logoErr != "" {
			ui.Text(c, e.logoErr).FontSize(12).TextColor(t.Danger)
		}
		ui.Text(c, "自定义图片会居中裁成方形并缩放保存；未上传时按设备平台显示默认图标。").FontSize(12).TextColor(t.TextMuted)
	})
}

// pickLogo opens the system photo picker and turns the chosen image into the
// logo preview. imagepicker.Pick waits for the picker, so it runs off the
// main goroutine and reports back through uiUpdate.
func (e *editor) pickLogo() {
	if e.logoBusy {
		return
	}
	e.logoBusy = true
	e.logoErr = ""
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		paths, err := imagepicker.Pick(ctx, imagepicker.Options{Kind: imagepicker.Images, Limit: 1})
		if err != nil {
			e.uiUpdate(func() {
				e.logoBusy = false
				e.logoErr = "选择图片失败：" + err.Error()
			})
			return
		}
		if len(paths) == 0 {
			e.uiUpdate(func() { e.logoBusy = false })
			return
		}
		raw, rerr := readLogoFile(paths[0])
		if rerr != nil {
			e.uiUpdate(func() {
				e.logoBusy = false
				e.logoErr = rerr.Error()
			})
			return
		}
		pngBytes, perr := processLogoImage(raw)
		if perr != nil {
			e.uiUpdate(func() {
				e.logoBusy = false
				e.logoErr = perr.Error()
			})
			return
		}
		src, derr := ui.DecodeImage(pngBytes)
		e.uiUpdate(func() {
			e.logoBusy = false
			if derr != nil {
				e.logoErr = "图片解码失败，请选择其他图片"
				return
			}
			e.logoBytes = pngBytes
			e.logoSource = src
			e.logoChanged = true
			e.logoCleared = false
			e.logoErr = ""
		})
	}()
}

// resetLogo drops the pending upload / existing custom logo so the device
// shows the platform default badge again (applied on save).
func (e *editor) resetLogo() {
	e.logoBytes = nil
	e.logoSource = nil
	e.logoChanged = false
	e.logoCleared = true
	e.logoErr = ""
}

// ParsePairingText extracts a machine address (and an optional legacy #k= key)
// from a QR code or pasted text. The console's QR is a pure address; the old
// #k= link format is accepted too.
func ParsePairingText(text string, allowHTTP bool) (baseURL, key string, ok bool) {
	raw := strings.TrimSpace(text)
	if raw == "" {
		return "", "", false
	}
	if !strings.Contains(raw, "://") {
		raw = "https://" + raw
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
		return "", "", false
	}
	if u.Fragment != "" {
		frag := u.Fragment
		u.Fragment = ""
		if strings.HasPrefix(frag, "k=") {
			key = strings.TrimSpace(strings.TrimPrefix(frag, "k="))
		}
	}
	// Drop any query (for example theme=) — the machine is identified by
	// scheme, host and port only.
	u.RawQuery = ""
	u.ForceQuery = false
	norm, err := bridgeclient.NormalizeBaseURL(u.String(), allowHTTP)
	if err != nil {
		return "", "", false
	}
	return norm, key, true
}

func (e *editor) startScan() {
	if e.scanning {
		return
	}
	e.camErr = ""
	allowHTTP := allowHTTP()
	// 独立的全屏扫码页面：相机预览铺满页面，系统返回键/返回箭头只关闭扫码页。
	scanWin := mygo.NewWindow(mygo.WindowOptions{
		Title:   "扫码添加",
		Hidden:  true,
		Content: ui.View(e.scanView),
	})
	cam, err := camera.New(scanWin, camera.Options{OnCode: func(code camera.Code) {
		base, key, ok := ParsePairingText(code.Text, allowHTTP)
		e.uiUpdate(func() {
			if !ok {
				e.camErr = "二维码内容不是有效的设备地址"
				e.stopScan()
				return
			}
			e.url = base
			if key != "" {
				e.key = key
			}
			e.err = ""
			e.camErr = ""
			e.info = "已识别二维码地址"
			e.stopScan()
		})
	}})
	if err != nil {
		scanWin.Close()
		e.camErr = "无法打开相机（" + err.Error() + "）；可手动输入地址或从控制台复制链接"
		return
	}
	e.cam = cam
	e.scanning = true
	e.scanWin = scanWin
	// The scanner page closed by the system back gesture / back arrow (a stack
	// pop, not a Close() request): stop the camera and return to the editor
	// with the form intact.
	scanWin.OnClosed(func() {
		e.scanWindowClosed()
	})
	e.win.Push(scanWin)
}

// scanWindowClosed cleans up after the scanner page closed on its own (back
// gesture / back arrow). It must not close the window again.
func (e *editor) scanWindowClosed() {
	e.scanning = false
	e.scanWin = nil
	if e.cam != nil {
		cam := e.cam
		e.cam = nil
		cam.Destroy()
	}
}

func (e *editor) stopScan() {
	e.scanning = false
	if win := e.scanWin; win != nil {
		e.scanWin = nil
		win.Close()
	}
	if e.cam != nil {
		cam := e.cam
		e.cam = nil
		cam.Destroy()
	}
}

// stopScanNoUpdate is called from OnClose (during the editor window close):
// close the scanner page if it is still open and destroy the camera without
// touching UI state.
func (e *editor) stopScanNoUpdate() {
	e.scanning = false
	if win := e.scanWin; win != nil {
		e.scanWin = nil
		win.Close()
	}
	if e.cam != nil {
		cam := e.cam
		e.cam = nil
		cam.Destroy()
	}
}

func (e *editor) close() {
	e.closed.Store(true)
	e.stopScan()
	e.win.Close()
}

func (e *editor) submit() {
	if e.busy {
		return
	}
	if e.scanning {
		e.stopScan()
	}
	e.err = ""
	e.info = ""
	rawURL := strings.TrimSpace(e.url)
	if rawURL == "" {
		e.err = "请输入设备地址"
		return
	}
	mode := e.mode()
	norm, nerr := bridgeclient.NormalizeBaseURL(rawURL, allowHTTP())
	if nerr != nil {
		e.err = nerr.Error()
		return
	}
	key := strings.TrimSpace(e.key)
	totp := strings.TrimSpace(e.totp)
	// 编辑设备时只改名称、平台、图标、默认设备等非认证字段：直接本地保存，
	// 沿用已保存的连接密钥 / 会话 Cookie / 认证方式，不再验证，也不提示补填凭据。
	if e.localOnlyEdit(mode, norm) {
		e.busy = true
		e.info = "正在保存…"
		go e.doLocalSave(norm)
		return
	}
	effKey := key
	if effKey == "" && e.hasExisting && e.existing.AuthMode.NeedsKey() {
		effKey = e.existingKey
	}
	if mode.NeedsKey() && effKey == "" {
		e.err = "请输入连接密钥"
		return
	}
	if mode.NeedsTOTP() && totp == "" {
		// Only a reused cookie for the same origin can skip the code; if the
		// address changed or there is no cookie, ask for it now.
		canReuse := e.hasExisting && e.hasCookie && !e.existingCk.Expired(time.Now()) &&
			e.existingCk.Origin == bridgeclient.OriginOf(norm) &&
			e.existingCk.Origin == bridgeclient.OriginOf(e.existing.BaseURL)
		if !canReuse {
			e.err = "请输入 6 位动态密码（或恢复码）"
			return
		}
	}
	in := editorInput{
		editID:      e.editID,
		label:       e.label,
		baseURL:     rawURL,
		mode:        mode,
		platform:    platformFromLabel(e.platformCh),
		logoBytes:   e.logoBytes,
		logoChanged: e.logoChanged,
		logoCleared: e.logoCleared,
		key:         effKey,
		totp:        totp,
		allowHTTP:   allowHTTP(),
		existing:    e.existing,
		hasExisting: e.hasExisting,
		existingKey: e.existingKey,
		existingCk:  e.existingCk,
		hasCookie:   e.hasCookie,
		setDefault:  e.setDefault,
	}
	e.busy = true
	e.info = "正在验证并保存…"
	go e.doSubmit(in)
}

// localOnlyEdit reports whether the edit form only changes non-auth fields of
// an existing device: the normalized address and auth mode are unchanged, no
// new key or dynamic code was typed, and the device already has saved
// credentials. Such edits save locally without re-validating the login.
func (e *editor) localOnlyEdit(mode bridgeclient.AuthMode, norm string) bool {
	if !e.hasExisting || e.existing.AuthMode != mode || e.existing.BaseURL != norm {
		return false
	}
	if strings.TrimSpace(e.key) != "" || strings.TrimSpace(e.totp) != "" {
		return false
	}
	return e.existingKey != "" || e.hasCookie
}

// localEditMachine applies the non-auth fields of the edit form to a saved
// device: label, platform and normalized address. Credentials and host/status
// fields are left untouched (key and cookie live in the secret store).
func localEditMachine(m profiles.Machine, label, platform, norm string) profiles.Machine {
	m.Label = strings.TrimSpace(label)
	m.BaseURL = norm
	m.Platform = platform
	return m
}

// doLocalSave persists non-auth field edits (label / platform / logo / default
// flag) of an existing device without a network round trip. The saved
// connection key, session cookie, auth mode and host/status info are kept, so
// editing a device never asks to re-enter the key or the dynamic code.
func (e *editor) doLocalSave(norm string) {
	if e.closed.Load() {
		return
	}
	e.win.Update(func() {
		if e.closed.Load() {
			return
		}
		a := e.app
		a.mu.Lock()
		repo := a.repo
		a.mu.Unlock()
		if repo == nil {
			e.busy = false
			e.info = ""
			e.err = "本地存储不可用"
			return
		}
		existing, ok := repo.Get(e.editID)
		if !ok {
			e.busy = false
			e.info = ""
			e.err = "设备不存在"
			return
		}
		m := localEditMachine(existing, e.label, platformFromLabel(e.platformCh), norm)
		if err := repo.Update(m); err != nil {
			e.busy = false
			e.info = ""
			e.err = "保存失败：" + err.Error()
			return
		}
		if e.setDefault {
			_ = repo.SetDefaultID(m.ID)
		} else if repo.DefaultID() == m.ID {
			_ = repo.SetDefaultID("")
		}
		switch {
		case e.logoChanged && len(e.logoBytes) > 0:
			if err := a.setMachineLogo(m.ID, e.logoBytes); err != nil {
				a.flash("保存设备图标失败：" + err.Error())
			}
		case e.logoCleared:
			a.removeMachineLogo(m.ID)
		}
		a.replaceRuntime(m)
		e.busy = false
		e.info = ""
		e.err = ""
		e.closed.Store(true)
		e.win.Close()
		if a.home != nil {
			a.home.Update(func() {})
		}
		a.startRefresh(false)
	})
}

func (e *editor) uiUpdate(fn func()) {
	if e.closed.Load() {
		return
	}
	e.win.Update(func() {
		if e.closed.Load() {
			return
		}
		fn()
	})
}

func (e *editor) failMsg(msg string) {
	e.uiUpdate(func() {
		e.busy = false
		e.info = ""
		e.err = msg
	})
}

func (e *editor) fail(err error, mode bridgeclient.AuthMode) {
	e.failMsg(authFailureMessage(mode, err))
}

// authFailureMessage turns a login error into a helpful Chinese message,
// taking the chosen auth mode into account.
func authFailureMessage(mode bridgeclient.AuthMode, err error) string {
	var ae *bridgeclient.APIError
	if errors.As(err, &ae) && ae.Status == 401 && ae.Code == "access_key_required" {
		if mode == bridgeclient.AuthTOTP {
			return "请输入 6 位动态密码（或恢复码）"
		}
		if mode == bridgeclient.AuthKeyTOTP {
			return "请输入连接密钥和 6 位动态密码（或恢复码）"
		}
	}
	return bridgeclient.FriendlyError(err)
}

// autoSwitchAuthMode decides whether a login error means the chosen auth
// mode does not match the device's key, and returns the mode the form should
// move to plus a hint for the user. It reports false when the error is not
// one of those cases.
//
// The execution service answers a key-only attempt on a totp / key+totp key
// with 401 totp_required and the key's real mode; a dynamic-code attempt
// when no totp-only key is enabled with 401 totp_not_configured.
func autoSwitchAuthMode(mode bridgeclient.AuthMode, err error) (bridgeclient.AuthMode, string, bool) {
	var ae *bridgeclient.APIError
	if !errors.As(err, &ae) || ae.Status != 401 {
		return mode, "", false
	}
	switch ae.Code {
	case "totp_required":
		if mode != bridgeclient.AuthKey {
			return mode, "", false
		}
		next := bridgeclient.ParseAuthMode(ae.Mode)
		if !next.NeedsTOTP() {
			return mode, "", false
		}
		return next, "该连接密钥需要动态密码：请输入 6 位动态码（或一次性恢复码）后再次验证", true
	case "totp_not_configured":
		if mode != bridgeclient.AuthTOTP {
			return mode, "", false
		}
		return bridgeclient.AuthKeyTOTP, "该设备没有启用「仅动态密码」：请填写连接密钥与动态密码后再次验证", true
	}
	return mode, "", false
}

func (e *editor) doSubmit(in editorInput) {
	norm, err := bridgeclient.NormalizeBaseURL(in.baseURL, in.allowHTTP)
	if err != nil {
		e.failMsg(err.Error())
		return
	}
	origin := bridgeclient.OriginOf(norm)
	var cookieVal string
	var cookieExp time.Time
	var cookieOrigin string
	if in.hasExisting && in.hasCookie && !in.existingCk.Expired(time.Now()) && in.existingCk.Origin == origin {
		cookieVal = in.existingCk.Value
		cookieExp = in.existingCk.Expires()
		cookieOrigin = in.existingCk.Origin
	}
	if in.mode.NeedsTOTP() && in.totp == "" && cookieVal == "" {
		e.failMsg("请输入 6 位动态密码（或恢复码）")
		return
	}
	key := in.key
	if !in.mode.NeedsKey() {
		key = ""
	}
	cl, err := bridgeclient.New(bridgeclient.Config{
		BaseURL:       norm,
		AuthMode:      in.mode,
		Key:           key,
		CookieValue:   cookieVal,
		CookieExpires: cookieExp,
		CookieOrigin:  cookieOrigin,
	})
	if err != nil {
		e.failMsg(err.Error())
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	if err := cl.Healthz(ctx); err != nil {
		e.fail(err, in.mode)
		return
	}
	authKey := ""
	switch in.mode {
	case bridgeclient.AuthKey:
		authKey = key
	case bridgeclient.AuthKeyTOTP:
		if in.totp != "" {
			authKey = key
		}
		// totp == "" → cookie-only session (no key header; the server would
		// otherwise ask for the code again).
	case bridgeclient.AuthTOTP:
		authKey = ""
	}
	if _, err := cl.Auth(ctx, authKey, in.totp); err != nil {
		if next, hint, ok := autoSwitchAuthMode(in.mode, err); ok {
			e.uiUpdate(func() {
				e.busy = false
				e.info = ""
				e.modeCh = labelForMode(next)
				e.err = hint
			})
			return
		}
		e.fail(err, in.mode)
		return
	}
	ov, err := cl.Overview(ctx, "")
	if err != nil {
		e.fail(err, in.mode)
		return
	}
	host := ov.Host
	rec, hasCookie := cl.Cookie()
	e.apply(in, norm, in.mode, key, host, rec, hasCookie)
}

func (e *editor) apply(in editorInput, norm string, mode bridgeclient.AuthMode, key string, host bridgeclient.Host, rec bridgeclient.CookieRecord, hasCookie bool) {
	if e.closed.Load() {
		return
	}
	e.win.Update(func() {
		if e.closed.Load() {
			return
		}
		a := e.app
		a.mu.Lock()
		repo := a.repo
		a.mu.Unlock()
		if repo == nil {
			e.busy = false
			e.err = "本地存储不可用"
			return
		}
		now := time.Now().UnixMilli()
		origin := bridgeclient.OriginOf(norm)
		if hasCookie && rec.Value != "" {
			rec.Origin = origin
		}
		// The logo file lives beside the machine list, so it is written only
		// after the machine itself saved (and its id exists for a new one).
		saveLogo := func(machineID string) {
			switch {
			case in.logoChanged && len(in.logoBytes) > 0:
				if err := a.setMachineLogo(machineID, in.logoBytes); err != nil {
					a.flash("保存设备图标失败：" + err.Error())
				}
			case in.logoCleared:
				a.removeMachineLogo(machineID)
			}
		}
		if in.editID == "" {
			m, err := repo.Add(profiles.Machine{
				Label:      strings.TrimSpace(in.label),
				BaseURL:    norm,
				AuthMode:   mode,
				Platform:   in.platform,
				HostName:   host.Name,
				HostSystem: host.System,
				HostCustom: host.Custom,
				LastSeenAt: now,
				LastStatus: profiles.StatusOnline,
			})
			if err != nil {
				e.busy = false
				e.info = ""
				e.err = "保存失败：" + err.Error()
				return
			}
			if mode.NeedsKey() {
				_ = repo.SetKey(m.ID, key)
			} else {
				_ = repo.SetKey(m.ID, "")
			}
			if hasCookie && rec.Value != "" {
				_ = repo.SetCookie(m.ID, rec)
			}
			if in.setDefault {
				_ = repo.SetDefaultID(m.ID)
			}
			a.replaceRuntime(m)
			saveLogo(m.ID)
			a.flash("已添加「" + m.DisplayName() + "」")
		} else {
			m, ok := repo.Get(in.editID)
			if !ok {
				e.busy = false
				e.info = ""
				e.err = "设备不存在"
				return
			}
			oldOrigin := bridgeclient.OriginOf(m.BaseURL)
			m.Label = strings.TrimSpace(in.label)
			m.BaseURL = norm
			m.AuthMode = mode
			m.Platform = in.platform
			m.HostName = host.Name
			m.HostSystem = host.System
			m.HostCustom = host.Custom
			m.LastSeenAt = now
			m.LastStatus = profiles.StatusOnline
			m.LastError = ""
			if err := repo.Update(m); err != nil {
				e.busy = false
				e.info = ""
				e.err = "保存失败：" + err.Error()
				return
			}
			if mode.NeedsKey() {
				_ = repo.SetKey(m.ID, key)
			} else {
				_ = repo.SetKey(m.ID, "")
			}
			if oldOrigin != origin {
				// The old session cookie belongs to the old origin.
				_ = repo.SetCookie(m.ID, bridgeclient.CookieRecord{})
			}
			if hasCookie && rec.Value != "" {
				_ = repo.SetCookie(m.ID, rec)
			}
			if in.setDefault {
				_ = repo.SetDefaultID(m.ID)
			} else if repo.DefaultID() == m.ID {
				_ = repo.SetDefaultID("")
			}
			a.replaceRuntime(m)
			saveLogo(m.ID)
			a.flash("已保存「" + m.DisplayName() + "」")
		}
		e.busy = false
		e.info = ""
		e.err = ""
		e.closed.Store(true)
		e.win.Close()
		if a.home != nil {
			a.home.Update(func() {})
		}
		a.startRefresh(false)
	})
}
