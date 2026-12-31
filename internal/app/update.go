package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/egoist/mygo"
)

// updateRepo is the GitHub repository whose Releases are the app's update
// source: the Android APK is published as a release asset.
const updateRepo = "kingchen95272025/cursor-bridge-app"

// Project pages on GitHub: the repository (project introduction and notes)
// and its releases (manual APK downloads). The settings page opens them with
// the system browser (mygo.Shell.OpenExternal).
const (
	updateRepoURL     = "https://github.com/" + updateRepo
	updateReleasesURL = updateRepoURL + "/releases"
)

// defaultUpdateAPI is the GitHub API root. CURSOR_BRIDGE_UPDATE_API overrides
// it (tests point the app at a mock server; on Android pass it via mygo.env).
const defaultUpdateAPI = "https://api.github.com"

func updateAPI() string {
	if v := strings.TrimSpace(os.Getenv("CURSOR_BRIDGE_UPDATE_API")); v != "" {
		return strings.TrimRight(v, "/")
	}
	return defaultUpdateAPI
}

// updateRelease is the part of a GitHub release the app reads.
type updateRelease struct {
	TagName     string        `json:"tag_name"`
	Name        string        `json:"name"`
	Body        string        `json:"body"`
	HTMLURL     string        `json:"html_url"`
	PublishedAt string        `json:"published_at"`
	Assets      []updateAsset `json:"assets"`
}

// updateAsset is one downloadable file of a release.
type updateAsset struct {
	Name string `json:"name"`
	Size int64  `json:"size"`
	URL  string `json:"browser_download_url"`
}

// apkAsset picks the release's APK: an arm64 cursor-bridge-*.apk when there
// are several, else the first .apk.
func (r *updateRelease) apkAsset() (updateAsset, bool) {
	var fallback *updateAsset
	for i := range r.Assets {
		a := &r.Assets[i]
		if !strings.HasSuffix(strings.ToLower(a.Name), ".apk") {
			continue
		}
		if strings.Contains(strings.ToLower(a.Name), "arm64") {
			return *a, true
		}
		if fallback == nil {
			fallback = a
		}
	}
	if fallback != nil {
		return *fallback, true
	}
	return updateAsset{}, false
}

// updateState is the settings page's update section (guarded by App.mu).
type updateState struct {
	checking    bool
	checked     bool
	latest      *updateRelease
	haveNew     bool
	err         string
	downloading bool
	progress    int    // 0..100; -1 when the size is unknown
	downloaded  string // path of the saved APK
	installed   bool   // the system installer was handed the file
}

// snapshotUpdate copies the update state for rendering.
func (a *App) snapshotUpdate() updateState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.update
}

// setUpdate mutates the update state under a.mu and repaints the window.
func (a *App) setUpdate(fn func(u *updateState)) {
	a.mu.Lock()
	fn(&a.update)
	home := a.home
	a.mu.Unlock()
	if home != nil {
		home.Update(func() {})
	}
}

// fetchLatestRelease calls the GitHub Releases API for the newest published
// release of updateRepo.
func fetchLatestRelease(ctx context.Context, client *http.Client) (*updateRelease, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, updateAPI()+"/repos/"+updateRepo+"/releases/latest", nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "cursor-bridge-app")
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var apiErr struct {
			Message string `json:"message"`
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
		_ = json.Unmarshal(body, &apiErr)
		switch resp.StatusCode {
		case http.StatusNotFound:
			return nil, errors.New("仓库还没有发布版本")
		case http.StatusForbidden, http.StatusTooManyRequests:
			return nil, errors.New("GitHub API 访问受限（限流），请稍后再试")
		}
		if apiErr.Message != "" {
			return nil, fmt.Errorf("GitHub API %d：%s", resp.StatusCode, apiErr.Message)
		}
		return nil, fmt.Errorf("GitHub API %d", resp.StatusCode)
	}
	var rel updateRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("解析发布信息失败：%w", err)
	}
	return &rel, nil
}

// normalizeVersion strips a leading v and any pre-release / build suffix:
// "v0.1.1" → "0.1.1", "0.1.0-beta" → "0.1.0".
func normalizeVersion(v string) string {
	v = strings.TrimSpace(v)
	v = strings.TrimPrefix(v, "v")
	v = strings.TrimPrefix(v, "V")
	if i := strings.IndexAny(v, "-+"); i >= 0 {
		v = v[:i]
	}
	return v
}

// parseVersion splits "1.2.3" into numbers; missing parts are 0.
func parseVersion(v string) ([3]int, bool) {
	var n [3]int
	parts := strings.Split(normalizeVersion(v), ".")
	if len(parts) == 0 || parts[0] == "" {
		return n, false
	}
	for i := 0; i < len(parts) && i < 3; i++ {
		x, err := strconv.Atoi(parts[i])
		if err != nil {
			return n, false
		}
		n[i] = x
	}
	return n, true
}

// versionNewer reports whether latest is a newer release than current.
func versionNewer(latest, current string) bool {
	l, okL := parseVersion(latest)
	c, okC := parseVersion(current)
	if !okL || !okC {
		return false
	}
	for i := 0; i < 3; i++ {
		if l[i] != c[i] {
			return l[i] > c[i]
		}
	}
	return false
}

// downloadFile streams src into dest and reports progress in bytes. The
// partial file goes to dest+".part" and is renamed once complete.
func downloadFile(ctx context.Context, client *http.Client, src, dest string, progress func(done, total int64)) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src, nil)
	if err != nil {
		return err
	}
	req.Header.Set("User-Agent", "cursor-bridge-app")
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("HTTP %d", resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o755); err != nil {
		return err
	}
	part := dest + ".part"
	out, err := os.Create(part)
	if err != nil {
		return err
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(part)
		}
	}()
	buf := make([]byte, 64*1024)
	var done int64
	total := resp.ContentLength
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := out.Write(buf[:n]); werr != nil {
				_ = out.Close()
				return werr
			}
			done += int64(n)
			if progress != nil {
				progress(done, total)
			}
		}
		if rerr == io.EOF {
			break
		}
		if rerr != nil {
			_ = out.Close()
			return rerr
		}
	}
	if err := out.Close(); err != nil {
		return err
	}
	if err := os.Rename(part, dest); err != nil {
		return err
	}
	cleanup = false
	return nil
}

// checkUpdate asks GitHub for the latest release and compares it with the
// running version (mygo.json version). It runs in the background; the
// settings page repaints as the state changes.
func (a *App) checkUpdate() {
	a.mu.Lock()
	if a.update.checking {
		a.mu.Unlock()
		return
	}
	a.update.checking = true
	a.update.err = ""
	home := a.home
	a.mu.Unlock()
	if home != nil {
		home.Update(func() {})
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		rel, err := fetchLatestRelease(ctx, &http.Client{Timeout: 20 * time.Second})
		if err != nil {
			a.setUpdate(func(u *updateState) {
				u.checking = false
				u.checked = true
				u.err = "检查更新失败：" + err.Error()
			})
			return
		}
		newer := versionNewer(rel.TagName, mygo.App.Version())
		a.setUpdate(func(u *updateState) {
			u.checking = false
			u.checked = true
			u.latest = rel
			u.haveNew = newer
			u.err = ""
			u.progress = 0
			u.downloaded = ""
			u.installed = false
		})
	}()
}

// startUpdateDownload downloads the new release's APK into the cache and
// hands it to the system installer.
func (a *App) startUpdateDownload() {
	a.mu.Lock()
	if a.update.downloading || !a.update.haveNew || a.update.latest == nil {
		a.mu.Unlock()
		return
	}
	asset, ok := a.update.latest.apkAsset()
	if !ok {
		a.mu.Unlock()
		a.setUpdate(func(u *updateState) { u.err = "该版本没有提供 APK 安装包" })
		return
	}
	a.update.downloading = true
	a.update.progress = 0
	a.update.err = ""
	a.update.installed = false
	home := a.home
	a.mu.Unlock()
	if home != nil {
		home.Update(func() {})
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		dir, err := mygo.App.Path(mygo.PathCache)
		if err != nil {
			a.setUpdate(func(u *updateState) {
				u.downloading = false
				u.err = "下载失败：" + err.Error()
			})
			return
		}
		dest := filepath.Join(dir, "updates", asset.Name)
		lastPct := -1
		client := &http.Client{Timeout: 10 * time.Minute}
		err = downloadFile(ctx, client, asset.URL, dest, func(done, total int64) {
			pct := -1
			if total > 0 {
				pct = int(done * 100 / total)
			}
			if pct != lastPct {
				lastPct = pct
				a.setUpdate(func(u *updateState) { u.progress = pct })
			}
		})
		if err != nil {
			a.setUpdate(func(u *updateState) {
				u.downloading = false
				u.err = "下载失败：" + err.Error()
			})
			return
		}
		a.setUpdate(func(u *updateState) {
			u.downloading = false
			u.progress = 100
			u.downloaded = dest
		})
		a.installDownloaded()
	}()
}

// installDownloaded hands the downloaded APK to the system installer. On
// Android the host turns a file:// .apk into a FileProvider install intent
// (see the local patch in third_party/mygo .../HostImpl.openURL); when the
// app may not install packages yet it opens the "install unknown apps"
// setting instead and OpenExternal reports an error so the page can say so.
func (a *App) installDownloaded() {
	a.mu.Lock()
	path := a.update.downloaded
	a.mu.Unlock()
	if path == "" {
		return
	}
	fileURL := (&url.URL{Scheme: "file", Path: filepath.ToSlash(path)}).String()
	if err := mygo.Shell.OpenExternal(fileURL); err != nil {
		a.setUpdate(func(u *updateState) {
			u.installed = false
			u.err = "已打开系统设置：请允许本应用「安装未知应用」，返回后再点一次安装"
		})
		return
	}
	a.setUpdate(func(u *updateState) {
		u.installed = true
		u.err = ""
	})
}

// releaseNotes shortens a release body for the settings card: the first
// non-empty lines, at most 220 characters.
func releaseNotes(body string) string {
	body = strings.TrimSpace(body)
	if body == "" {
		return ""
	}
	lines := make([]string, 0, 4)
	for _, l := range strings.Split(body, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		lines = append(lines, l)
		if len(lines) == 4 {
			break
		}
	}
	s := strings.Join(lines, "\n")
	rs := []rune(s)
	if len(rs) > 220 {
		s = string(rs[:220]) + "…"
	}
	return s
}
