package app

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"image"
	stddraw "image/draw"
	_ "image/gif"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/egoist/mygo/ui"
	xdraw "golang.org/x/image/draw"
	_ "golang.org/x/image/webp"

	"github.com/kingchen95272025/cursor-bridge-app/internal/profiles"
)

// Device logos: every device shows a rounded-square badge — a platform
// default (macOS / Windows / Linux, chosen by the 设备平台类型 field of the
// editor) or a custom image the user picked from the photo library. The
// platform badges are embedded SVGs drawn in their own colors; custom logos
// are center-cropped, scaled to logoSize and re-encoded as PNG under
// userDataDir/logos/<machineID>.png with an in-memory decoded cache.

//go:embed assets/logos/macos.svg assets/logos/windows.svg assets/logos/linux.svg assets/logos/default.svg
var logoAssets embed.FS

var (
	logoOnce sync.Once
	logoMac  *ui.SVG
	logoWin  *ui.SVG
	logoLin  *ui.SVG
	logoGen  *ui.SVG
)

const (
	// logoSize is the edge of an uploaded logo: the list rows show 40 DIP
	// and the editor preview 52 DIP, so 160 px stays sharp on 3x screens.
	logoSize = 160
	// logoMaxInputBytes caps the picked file before decoding it.
	logoMaxInputBytes = 16 << 20
	// logoMaxSourceDim rejects decompression-bomb sized images.
	logoMaxSourceDim = 12000
)

func loadLogoAssets() {
	logoOnce.Do(func() {
		read := func(name string) *ui.SVG {
			raw, err := logoAssets.ReadFile("assets/logos/" + name + ".svg")
			if err != nil {
				panic("app: missing logo asset " + name + ": " + err.Error())
			}
			return ui.MustParseSVG(raw)
		}
		logoMac = read("macos")
		logoWin = read("windows")
		logoLin = read("linux")
		logoGen = read("default")
	})
}

// defaultLogoSVG is the platform badge for a device platform; unknown or
// empty platforms (records created before the field existed) get the generic
// device badge.
func defaultLogoSVG(platform string) *ui.SVG {
	loadLogoAssets()
	switch profiles.NormalizePlatform(platform) {
	case profiles.PlatformMac:
		return logoMac
	case profiles.PlatformWindows:
		return logoWin
	case profiles.PlatformLinux:
		return logoLin
	default:
		return logoGen
	}
}

// Platform labels used by the editor's 设备平台类型 selector.
var platformLabels = []string{"macOS", "Windows", "Linux"}

func labelForPlatform(platform string) string {
	switch profiles.NormalizePlatform(platform) {
	case profiles.PlatformWindows:
		return platformLabels[1]
	case profiles.PlatformLinux:
		return platformLabels[2]
	case profiles.PlatformMac:
		return platformLabels[0]
	}
	return platformLabels[0]
}

func platformFromLabel(label string) string {
	switch strings.TrimSpace(label) {
	case platformLabels[1]:
		return profiles.PlatformWindows
	case platformLabels[2]:
		return profiles.PlatformLinux
	}
	return profiles.PlatformMac
}

// processLogoImage turns a picked photo into the square PNG stored as a
// device logo: center-crop to a square, scale to logoSize with a smooth
// filter, encode PNG. JPG / PNG / GIF / WebP inputs are decoded; other
// formats (e.g. HEIC) are rejected with a hint to pick another image.
func processLogoImage(data []byte) ([]byte, error) {
	if len(data) == 0 {
		return nil, errors.New("图片内容为空")
	}
	if len(data) > logoMaxInputBytes {
		return nil, errors.New("图片过大（上限 16MB）")
	}
	cfg, _, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("无法识别的图片格式，请选择 JPG / PNG 图片")
	}
	if cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > logoMaxSourceDim || cfg.Height > logoMaxSourceDim {
		return nil, errors.New("图片尺寸过大")
	}
	src, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, errors.New("无法读取图片，请选择 JPG / PNG 图片")
	}
	b := src.Bounds()
	side := b.Dx()
	if b.Dy() < side {
		side = b.Dy()
	}
	if side <= 0 {
		return nil, errors.New("图片尺寸无效")
	}
	crop := image.NewRGBA(image.Rect(0, 0, side, side))
	stddraw.Draw(crop, crop.Bounds(), src, image.Pt(b.Min.X+(b.Dx()-side)/2, b.Min.Y+(b.Dy()-side)/2), stddraw.Src)
	dst := image.NewRGBA(image.Rect(0, 0, logoSize, logoSize))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), crop, crop.Bounds(), xdraw.Src, nil)
	var buf bytes.Buffer
	if err := png.Encode(&buf, dst); err != nil {
		return nil, fmt.Errorf("处理图片失败：%w", err)
	}
	return buf.Bytes(), nil
}

// logoPath is where one machine's custom logo lives; "" when logos are not
// set up (UI tests build the App without Start).
func (a *App) logoPath(machineID string) string {
	if a.logoDir == "" || machineID == "" {
		return ""
	}
	return filepath.Join(a.logoDir, machineID+".png")
}

func (a *App) logoCached(machineID string) ui.ImageSource {
	a.logoMu.Lock()
	defer a.logoMu.Unlock()
	return a.logoCache[machineID]
}

func (a *App) cacheLogo(machineID string, src ui.ImageSource) {
	a.logoMu.Lock()
	if a.logoCache == nil {
		a.logoCache = map[string]ui.ImageSource{}
	}
	if src == nil {
		delete(a.logoCache, machineID)
	} else {
		a.logoCache[machineID] = src
	}
	a.logoMu.Unlock()
}

// customLogoSource returns a machine's uploaded logo when the file exists and
// decodes, else nil. The decoded image is cached by machine id.
func (a *App) customLogoSource(machineID string) ui.ImageSource {
	if src := a.logoCached(machineID); src != nil {
		return src
	}
	if path := a.logoPath(machineID); path != "" {
		if raw, err := os.ReadFile(path); err == nil {
			if src, derr := ui.DecodeImage(raw); derr == nil {
				a.cacheLogo(machineID, src)
				return src
			}
		}
	}
	return nil
}

// hasCustomLogo reports whether the machine has an uploaded logo.
func (a *App) hasCustomLogo(machineID string) bool {
	return a.customLogoSource(machineID) != nil
}

// machineLogoSource returns what the list and editor show for a machine: its
// custom uploaded logo when present and decodable, else the platform default.
func (a *App) machineLogoSource(m profiles.Machine) ui.ImageSource {
	if src := a.customLogoSource(m.ID); src != nil {
		return src
	}
	return defaultLogoSVG(m.Platform)
}

// setMachineLogo stores a processed logo PNG (atomic replace) and primes the
// decoded cache so the next frame shows it right away.
func (a *App) setMachineLogo(machineID string, pngBytes []byte) error {
	path := a.logoPath(machineID)
	if path == "" {
		return errors.New("图标存储不可用")
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("创建图标目录失败: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".logo-*.png")
	if err != nil {
		return fmt.Errorf("保存图标失败: %w", err)
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(pngBytes); err != nil {
		cleanup()
		return fmt.Errorf("保存图标失败: %w", err)
	}
	if err := tmp.Sync(); err != nil {
		cleanup()
		return fmt.Errorf("保存图标失败: %w", err)
	}
	if err := tmp.Close(); err != nil {
		cleanup()
		return fmt.Errorf("保存图标失败: %w", err)
	}
	_ = os.Chmod(tmpName, 0o600)
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("保存图标失败: %w", err)
	}
	if src, derr := ui.DecodeImage(pngBytes); derr == nil {
		a.cacheLogo(machineID, src)
	} else {
		a.cacheLogo(machineID, nil)
	}
	return nil
}

// removeMachineLogo deletes a machine's custom logo (the list falls back to
// the platform badge).
func (a *App) removeMachineLogo(machineID string) {
	if path := a.logoPath(machineID); path != "" {
		_ = os.Remove(path)
	}
	a.cacheLogo(machineID, nil)
}

// readLogoFile reads a picked photo's file with a size cap before decoding.
func readLogoFile(path string) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil || info.IsDir() {
		return nil, errors.New("读取图片失败")
	}
	if info.Size() <= 0 {
		return nil, errors.New("图片内容为空")
	}
	if info.Size() > logoMaxInputBytes {
		return nil, errors.New("图片过大（上限 16MB）")
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, errors.New("读取图片失败")
	}
	return raw, nil
}

// machineLogoTile draws one device logo badge: rounded square, clipped to its
// corners, filling the given size.
func (a *App) machineLogoTile(c *ui.Context, m profiles.Machine, size float32) {
	src := a.machineLogoSource(m)
	ui.Box(c).Size(size, size).Radius(size * 0.28).Clip().Children(func() {
		if src != nil {
			ui.Image(c, src).Fill()
		}
	})
}
