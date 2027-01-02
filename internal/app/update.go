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
	"regexp"
	"sort"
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
	ID          int64         `json:"id"`
	TagName     string        `json:"tag_name"`
	Name        string        `json:"name"`
	Body        string        `json:"body"`
	HTMLURL     string        `json:"html_url"`
	PublishedAt string        `json:"published_at"`
	Draft       bool          `json:"draft"`
	Prerelease  bool          `json:"prerelease"`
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

// releaseHistoryState is the paged release history list (guarded by App.mu;
// the scroll position lives on App.releaseHistoryScroll on the main thread).
type releaseHistoryState struct {
	items    []updateRelease
	nextPage int  // next GitHub page to request; 1 before the first load
	loading  bool
	loaded   bool // at least one page has been applied
	hasMore  bool
	err      string
}

// snapshotReleaseHistory copies the release history state for rendering.
func (a *App) snapshotReleaseHistory() releaseHistoryState {
	a.mu.Lock()
	defer a.mu.Unlock()
	return a.releaseHistory
}

// setReleaseHistory mutates the release history state under a.mu and
// repaints the root window and the history page when it is open.
func (a *App) setReleaseHistory(fn func(h *releaseHistoryState)) {
	a.mu.Lock()
	fn(&a.releaseHistory)
	home := a.home
	hist := a.releaseHistoryWin
	a.mu.Unlock()
	if home != nil {
		home.Update(func() {})
	}
	if hist != nil {
		hist.Update(func() {})
	}
}

// loadReleaseHistoryPage fetches the next page of release history into the
// in-memory cache (the first page when none was loaded yet, or the failed
// page again after an error). It runs in the background; concurrent or
// redundant calls are dropped.
func (a *App) loadReleaseHistoryPage() {
	a.mu.Lock()
	h := &a.releaseHistory
	if h.loading || (h.loaded && !h.hasMore && h.err == "") {
		a.mu.Unlock()
		return
	}
	page := h.nextPage
	if page < 1 {
		page = 1
	}
	h.loading = true
	h.err = ""
	home := a.home
	hist := a.releaseHistoryWin
	a.mu.Unlock()
	if home != nil {
		home.Update(func() {})
	}
	if hist != nil {
		hist.Update(func() {})
	}
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
		defer cancel()
		items, hasMore, err := fetchReleasesPage(ctx, &http.Client{Timeout: 20 * time.Second}, page, releaseHistoryPerPage)
		if err != nil {
			a.setReleaseHistory(func(h *releaseHistoryState) {
				h.loading = false
				h.err = err.Error()
			})
			return
		}
		a.setReleaseHistory(func(h *releaseHistoryState) {
			h.items = mergeReleases(h.items, items)
			h.loading = false
			h.loaded = true
			h.hasMore = hasMore
			h.err = ""
			if page >= h.nextPage {
				h.nextPage = page + 1
			}
		})
	}()
}

// updateRequest builds a GitHub API GET for the app: JSON Accept header and
// the app's User-Agent (GitHub requires one).
func updateRequest(ctx context.Context, url string) (*http.Request, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("User-Agent", "cursor-bridge-app")
	return req, nil
}

// updateAPIError maps a non-200 GitHub API response to a user-facing error:
// a missing repo, rate limiting and other statuses with the API's message.
func updateAPIError(resp *http.Response) error {
	var apiErr struct {
		Message string `json:"message"`
	}
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 4096))
	_ = json.Unmarshal(body, &apiErr)
	switch resp.StatusCode {
	case http.StatusNotFound:
		return errors.New("仓库还没有发布版本")
	case http.StatusForbidden, http.StatusTooManyRequests:
		return errors.New("GitHub API 访问受限（限流），请稍后再试")
	}
	if apiErr.Message != "" {
		return fmt.Errorf("GitHub API %d：%s", resp.StatusCode, apiErr.Message)
	}
	return fmt.Errorf("GitHub API %d", resp.StatusCode)
}

// fetchLatestRelease calls the GitHub Releases API for the newest published
// release of updateRepo.
func fetchLatestRelease(ctx context.Context, client *http.Client) (*updateRelease, error) {
	req, err := updateRequest(ctx, updateAPI()+"/repos/"+updateRepo+"/releases/latest")
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, updateAPIError(resp)
	}
	var rel updateRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&rel); err != nil {
		return nil, fmt.Errorf("解析发布信息失败：%w", err)
	}
	return &rel, nil
}

// releaseHistoryPerPage is how many releases one history page asks for.
const releaseHistoryPerPage = 10

// linkNextPattern matches the rel="next" entry of a GitHub Link header.
var linkNextPattern = regexp.MustCompile(`<[^>]+>\s*;\s*rel="?next"?`)

// linkHasNext reports whether a Link header points at a next page.
func linkHasNext(link string) bool {
	return linkNextPattern.MatchString(link)
}

// fetchReleasesPage reads one page of updateRepo's releases (newest first),
// dropping drafts and pre-releases. hasMore comes from the Link header's
// rel="next" when the header is present, otherwise from a full page of raw
// items (a filtered page must not look short).
func fetchReleasesPage(ctx context.Context, client *http.Client, page, perPage int) ([]updateRelease, bool, error) {
	if page < 1 {
		page = 1
	}
	if perPage <= 0 {
		perPage = releaseHistoryPerPage
	}
	u := updateAPI() + "/repos/" + updateRepo + "/releases?per_page=" + strconv.Itoa(perPage) + "&page=" + strconv.Itoa(page)
	req, err := updateRequest(ctx, u)
	if err != nil {
		return nil, false, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, false, updateAPIError(resp)
	}
	var raw []updateRelease
	if err := json.NewDecoder(io.LimitReader(resp.Body, 4<<20)).Decode(&raw); err != nil {
		return nil, false, fmt.Errorf("解析发布信息失败：%w", err)
	}
	hasMore := len(raw) == perPage
	if link := resp.Header.Get("Link"); link != "" {
		hasMore = linkHasNext(link)
	}
	items := make([]updateRelease, 0, len(raw))
	for _, rel := range raw {
		if rel.Draft || rel.Prerelease {
			continue
		}
		items = append(items, rel)
	}
	return items, hasMore, nil
}

// mergeReleases appends a fetched page to the list already shown, dropping
// duplicates (by release id, else by tag name), and sorts newest version
// first. Releases whose tag is not a version fall back to PublishedAt. The
// inputs are not modified.
func mergeReleases(old, batch []updateRelease) []updateRelease {
	out := make([]updateRelease, 0, len(old)+len(batch))
	seenID := map[int64]bool{}
	seenTag := map[string]bool{}
	add := func(rel updateRelease) {
		if rel.ID != 0 && seenID[rel.ID] {
			return
		}
		if rel.TagName != "" && seenTag[rel.TagName] {
			return
		}
		if rel.ID != 0 {
			seenID[rel.ID] = true
		}
		if rel.TagName != "" {
			seenTag[rel.TagName] = true
		}
		out = append(out, rel)
	}
	for _, rel := range old {
		add(rel)
	}
	for _, rel := range batch {
		add(rel)
	}
	sort.SliceStable(out, func(i, j int) bool {
		a, b := out[i], out[j]
		av, aok := parseVersion(a.TagName)
		bv, bok := parseVersion(b.TagName)
		switch {
		case aok && bok:
			for k := 0; k < 3; k++ {
				if av[k] != bv[k] {
					return av[k] > bv[k]
				}
			}
			return releaseDateAfter(a.PublishedAt, b.PublishedAt)
		case aok != bok:
			return aok
		default:
			return releaseDateAfter(a.PublishedAt, b.PublishedAt)
		}
	})
	return out
}

// releaseDateAfter compares two PublishedAt timestamps newest first, with
// unparseable values sorting after valid ones.
func releaseDateAfter(a, b string) bool {
	at, aerr := time.Parse(time.RFC3339, strings.TrimSpace(a))
	bt, berr := time.Parse(time.RFC3339, strings.TrimSpace(b))
	switch {
	case aerr == nil && berr == nil:
		return at.After(bt)
	case aerr == nil:
		return true
	case berr == nil:
		return false
	}
	return a > b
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

// releaseSummary shortens a release body to its first maxLines non-empty
// lines, at most maxRunes characters (an ellipsis is appended when cut).
func releaseSummary(body string, maxLines, maxRunes int) string {
	body = strings.TrimSpace(body)
	if body == "" || maxLines <= 0 {
		return ""
	}
	lines := make([]string, 0, maxLines)
	for _, l := range strings.Split(body, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		lines = append(lines, l)
		if len(lines) == maxLines {
			break
		}
	}
	s := strings.Join(lines, "\n")
	if maxRunes > 0 {
		rs := []rune(s)
		if len(rs) > maxRunes {
			s = string(rs[:maxRunes]) + "…"
		}
	}
	return s
}

// releaseNotes shortens a release body for a compact card: the first
// non-empty lines, at most 220 characters.
func releaseNotes(body string) string {
	return releaseSummary(body, 4, 220)
}

// formatReleaseDate renders a release's RFC3339 published_at as YYYY-MM-DD,
// passing through (trimmed) anything that does not parse.
func formatReleaseDate(publishedAt string) string {
	s := strings.TrimSpace(publishedAt)
	if s == "" {
		return ""
	}
	if t, err := time.Parse(time.RFC3339, s); err == nil {
		return t.Format("2006-01-02")
	}
	return s
}
