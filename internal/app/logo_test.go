package app

import (
	"bytes"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/egoist/mygo/ui"
	"github.com/kingchen95272025/cursor-bridge-app/internal/profiles"
)

func TestDefaultLogoAssets(t *testing.T) {
	for _, platform := range []string{profiles.PlatformMac, profiles.PlatformWindows, profiles.PlatformLinux, "", "unknown"} {
		if svg := defaultLogoSVG(platform); svg == nil {
			t.Fatalf("defaultLogoSVG(%q) = nil", platform)
		}
	}
	if defaultLogoSVG(profiles.PlatformMac) == defaultLogoSVG(profiles.PlatformWindows) ||
		defaultLogoSVG(profiles.PlatformWindows) == defaultLogoSVG(profiles.PlatformLinux) {
		t.Error("platform logos should be distinct badges")
	}
	if defaultLogoSVG("") != defaultLogoSVG("unknown") || defaultLogoSVG("") == defaultLogoSVG(profiles.PlatformMac) {
		t.Error("unknown platforms should share the generic badge")
	}
	// Every badge renders in its own colors to a non-empty bitmap.
	for _, platform := range []string{profiles.PlatformMac, profiles.PlatformWindows, profiles.PlatformLinux, ""} {
		img := defaultLogoSVG(platform).Image(64, 64, color.White)
		if img == nil || img.Bounds().Dx() != 64 || img.Bounds().Dy() != 64 {
			t.Fatalf("logo %q did not render: %v", platform, img)
		}
		if img.RGBAAt(32, 32) == (color.RGBA{}) {
			t.Errorf("logo %q center pixel is transparent", platform)
		}
	}
}

func TestTabAndRowIconsRender(t *testing.T) {
	for name, icon := range map[string]*ui.SVG{
		"tabDevices":  iconTabDevices,
		"tabSettings": iconTabSettings,
		"bolt":        iconBolt,
		"battery":     iconBattery,
	} {
		if icon == nil {
			t.Fatalf("%s icon is nil", name)
		}
		if un := icon.Unsupported(); len(un) > 0 {
			t.Errorf("%s icon uses unsupported SVG features: %v", name, un)
		}
		img := icon.Image(48, 48, color.Black)
		if img == nil || img.Bounds().Dx() != 48 || img.Bounds().Dy() != 48 {
			t.Fatalf("%s icon did not render: %v", name, img)
		}
		inked := false
		for y := 0; y < 48 && !inked; y++ {
			for x := 0; x < 48; x++ {
				if img.RGBAAt(x, y).A > 0 {
					inked = true
					break
				}
			}
		}
		if !inked {
			t.Errorf("%s icon rendered blank", name)
		}
	}
}

func TestPlatformLabels(t *testing.T) {
	for _, platform := range []string{profiles.PlatformMac, profiles.PlatformWindows, profiles.PlatformLinux} {
		if got := platformFromLabel(labelForPlatform(platform)); got != platform {
			t.Errorf("%q round trip = %q", platform, got)
		}
	}
	if platformFromLabel("unknown") != profiles.PlatformMac {
		t.Error("unknown label should default to macOS")
	}
	if labelForPlatform("") != "macOS" {
		t.Errorf("empty platform label = %q", labelForPlatform(""))
	}
	if got := profiles.NormalizePlatform("Windows"); got != profiles.PlatformWindows {
		t.Errorf("NormalizePlatform(Windows) = %q", got)
	}
}

func TestProcessLogoImage(t *testing.T) {
	// A non-square JPEG is center-cropped and scaled to logoSize.
	src := image.NewRGBA(image.Rect(0, 0, 400, 200))
	for y := 0; y < 200; y++ {
		for x := 0; x < 400; x++ {
			src.SetRGBA(x, y, color.RGBA{R: uint8(x), G: uint8(y), B: 128, A: 255})
		}
	}
	var jpg bytes.Buffer
	if err := jpeg.Encode(&jpg, src, nil); err != nil {
		t.Fatal(err)
	}
	out, err := processLogoImage(jpg.Bytes())
	if err != nil {
		t.Fatalf("processLogoImage: %v", err)
	}
	img, err := png.Decode(bytes.NewReader(out))
	if err != nil {
		t.Fatalf("decode output: %v", err)
	}
	if img.Bounds().Dx() != logoSize || img.Bounds().Dy() != logoSize {
		t.Fatalf("size = %v, want %dx%d", img.Bounds(), logoSize, logoSize)
	}

	// A tiny PNG is upscaled to the logo size as well.
	small := image.NewRGBA(image.Rect(0, 0, 32, 32))
	for i := range small.Pix {
		small.Pix[i] = 200
	}
	var pbuf bytes.Buffer
	if err := png.Encode(&pbuf, small); err != nil {
		t.Fatal(err)
	}
	out, err = processLogoImage(pbuf.Bytes())
	if err != nil {
		t.Fatalf("small png: %v", err)
	}
	if img, err := png.Decode(bytes.NewReader(out)); err != nil || img.Bounds().Dx() != logoSize {
		t.Fatalf("small upscaled = %v err=%v", img.Bounds(), err)
	}

	// Empty, garbage and oversized inputs are rejected with readable errors.
	if _, err := processLogoImage(nil); err == nil {
		t.Error("empty input should fail")
	}
	if _, err := processLogoImage([]byte("not an image")); err == nil {
		t.Error("garbage input should fail")
	}
	if _, err := processLogoImage(make([]byte, logoMaxInputBytes+1)); err == nil {
		t.Error("oversized input should fail")
	}
}

func TestMachineLogoStorage(t *testing.T) {
	a := New()
	a.logoDir = t.TempDir()
	a.logoCache = map[string]ui.ImageSource{}
	m := profiles.Machine{ID: "m1", Platform: profiles.PlatformWindows}
	if a.hasCustomLogo(m.ID) {
		t.Fatal("fresh machine must not have a custom logo")
	}
	if a.machineLogoSource(m) == nil {
		t.Fatal("default logo missing")
	}

	img := image.NewRGBA(image.Rect(0, 0, 24, 24))
	for i := range img.Pix {
		img.Pix[i] = 180
	}
	var srcBuf bytes.Buffer
	if err := png.Encode(&srcBuf, img); err != nil {
		t.Fatal(err)
	}
	pngBytes, err := processLogoImage(srcBuf.Bytes())
	if err != nil {
		t.Fatal(err)
	}
	if err := a.setMachineLogo("m1", pngBytes); err != nil {
		t.Fatalf("setMachineLogo: %v", err)
	}
	if !a.hasCustomLogo("m1") {
		t.Error("custom logo should exist after set")
	}
	if _, err := os.Stat(filepath.Join(a.logoDir, "m1.png")); err != nil {
		t.Errorf("logo file missing: %v", err)
	}

	// A fresh App (empty cache) reads the logo back from disk.
	b := New()
	b.logoDir = a.logoDir
	b.logoCache = map[string]ui.ImageSource{}
	if !b.hasCustomLogo("m1") {
		t.Error("custom logo should load from disk")
	}

	// Removing deletes the file and falls back to the platform default.
	a.removeMachineLogo("m1")
	if a.hasCustomLogo("m1") {
		t.Error("custom logo should be removed")
	}
	if _, err := os.Stat(filepath.Join(a.logoDir, "m1.png")); !os.IsNotExist(err) {
		t.Errorf("logo file should be gone: %v", err)
	}
}
