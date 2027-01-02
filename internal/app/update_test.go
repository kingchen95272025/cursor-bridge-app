package app

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/egoist/mygo"
)

func TestVersionCompare(t *testing.T) {
	cases := []struct {
		latest, current string
		want            bool
	}{
		{"v0.1.1", "0.1.0", true},
		{"v0.1.0", "0.1.0", false},
		{"0.1.0", "v0.1.0", false},
		{"v0.2.0", "0.1.9", true},
		{"v0.1.0", "0.1.1", false},
		{"v1.0", "0.9.9", true},
		{"v0.1.0-beta", "0.1.0", false},
		{"v0.1.0+2", "0.1.0", false},
		{"latest", "0.1.0", false},
		{"", "0.1.0", false},
	}
	for _, tc := range cases {
		if got := versionNewer(tc.latest, tc.current); got != tc.want {
			t.Errorf("versionNewer(%q, %q) = %v, want %v", tc.latest, tc.current, got, tc.want)
		}
	}
	if got := normalizeVersion("v0.1.0-rc1"); got != "0.1.0" {
		t.Errorf("normalizeVersion = %q", got)
	}
}

func TestAPKAssetPick(t *testing.T) {
	rel := updateRelease{Assets: []updateAsset{
		{Name: "cursor-bridge-0.2.0.aab"},
		{Name: "cursor-bridge-0.2.0-arm64.apk"},
		{Name: "cursor-bridge-0.2.0.apk"},
	}}
	a, ok := rel.apkAsset()
	if !ok || a.Name != "cursor-bridge-0.2.0-arm64.apk" {
		t.Errorf("apkAsset = %v %v", a.Name, ok)
	}
	rel = updateRelease{Assets: []updateAsset{
		{Name: "cursor-bridge-0.2.0.aab"},
		{Name: "cursor-bridge-0.2.0.apk"},
	}}
	if a, ok := rel.apkAsset(); !ok || a.Name != "cursor-bridge-0.2.0.apk" {
		t.Errorf("apkAsset fallback = %v %v", a.Name, ok)
	}
	rel = updateRelease{Assets: []updateAsset{{Name: "notes.txt"}}}
	if _, ok := rel.apkAsset(); ok {
		t.Error("no apk should not be found")
	}
}

func TestFetchLatestRelease(t *testing.T) {
	var gotPath, gotAccept, gotUA string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotAccept = r.Header.Get("Accept")
		gotUA = r.Header.Get("User-Agent")
		switch r.URL.Path {
		case "/repos/" + updateRepo + "/releases/latest":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"tag_name": "v0.2.0",
				"name":     "Cursor Bridge v0.2.0",
				"body":     "修复若干问题",
				"assets": []map[string]any{
					{"name": "cursor-bridge-0.2.0.apk", "size": 20, "browser_download_url": "https://example.com/a.apk"},
				},
			})
		case "/missing":
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
		default:
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		}
	}))
	defer srv.Close()
	t.Setenv("CURSOR_BRIDGE_UPDATE_API", srv.URL)

	rel, err := fetchLatestRelease(context.Background(), srv.Client())
	if err != nil {
		t.Fatalf("fetch: %v", err)
	}
	if rel.TagName != "v0.2.0" || len(rel.Assets) != 1 {
		t.Errorf("release = %+v", rel)
	}
	if gotPath != "/repos/"+updateRepo+"/releases/latest" {
		t.Errorf("path = %q", gotPath)
	}
	if gotAccept != "application/vnd.github+json" || gotUA == "" {
		t.Errorf("headers: accept=%q ua=%q", gotAccept, gotUA)
	}
	if !versionNewer(rel.TagName, "0.1.0") {
		t.Error("v0.2.0 should be newer than 0.1.0")
	}

}

func TestFetchLatestReleaseRateLimited(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusForbidden)
		_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
	}))
	defer srv.Close()
	t.Setenv("CURSOR_BRIDGE_UPDATE_API", srv.URL)
	if _, err := fetchLatestRelease(context.Background(), srv.Client()); err == nil || !strings.Contains(err.Error(), "限流") {
		t.Errorf("403 error = %v", err)
	}
}

func TestFetchLatestReleaseNotFound(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"message":"Not Found"}`))
	}))
	defer srv.Close()
	t.Setenv("CURSOR_BRIDGE_UPDATE_API", srv.URL+"/")
	_, err := fetchLatestRelease(context.Background(), srv.Client())
	if err == nil || !strings.Contains(err.Error(), "还没有发布版本") {
		t.Errorf("404 error = %v", err)
	}
}

func TestDownloadFile(t *testing.T) {
	payload := bytes.Repeat([]byte("0123456789"), 50000) // 500 KB
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/ok.apk" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", "application/vnd.android.package-archive")
		w.Header().Set("Content-Length", strconv.Itoa(len(payload)))
		_, _ = w.Write(payload)
	}))
	defer srv.Close()

	dest := filepath.Join(t.TempDir(), "updates", "cursor-bridge-0.2.0.apk")
	var lastDone, lastTotal int64
	calls := 0
	err := downloadFile(context.Background(), srv.Client(), srv.URL+"/ok.apk", dest, func(done, total int64) {
		lastDone, lastTotal = done, total
		calls++
	})
	if err != nil {
		t.Fatalf("download: %v", err)
	}
	got, err := os.ReadFile(dest)
	if err != nil || !bytes.Equal(got, payload) {
		t.Errorf("downloaded file mismatch: len=%d err=%v", len(got), err)
	}
	if lastDone != int64(len(payload)) || lastTotal != int64(len(payload)) || calls == 0 {
		t.Errorf("progress: done=%d total=%d calls=%d", lastDone, lastTotal, calls)
	}
	if _, err := os.Stat(dest + ".part"); !os.IsNotExist(err) {
		t.Error(".part file should be renamed away")
	}

	// A failed download leaves no partial file behind.
	bad := filepath.Join(t.TempDir(), "bad.apk")
	if err := downloadFile(context.Background(), srv.Client(), srv.URL+"/missing.apk", bad, nil); err == nil {
		t.Error("missing download should fail")
	}
	if _, err := os.Stat(bad + ".part"); !os.IsNotExist(err) {
		t.Error(".part file should be cleaned up")
	}
}

func TestReleaseNotes(t *testing.T) {
	if got := releaseNotes(""); got != "" {
		t.Errorf("empty notes = %q", got)
	}
	body := "\n## 更新\n\n- 第一行\n- 第二行\n- 第三行\n- 第四行\n- 第五行\n"
	got := releaseNotes(body)
	if !strings.Contains(got, "第一行") || strings.Contains(got, "第五行") || len([]rune(got)) > 230 {
		t.Errorf("releaseNotes = %q", got)
	}
}

func TestLinkHasNext(t *testing.T) {
	cases := []struct {
		link string
		want bool
	}{
		{`<https://api.github.com/repositories/1/releases?per_page=10&page=2>; rel="next", <https://api.github.com/repositories/1/releases?per_page=10&page=3>; rel="last"`, true},
		{`<https://api.github.com/repositories/1/releases?per_page=10&page=1>; rel="prev", <https://api.github.com/repositories/1/releases?per_page=10&page=3>; rel="last"`, false},
		{`<https://example.com/?page=2>; rel=next`, true},
		{``, false},
	}
	for _, tc := range cases {
		if got := linkHasNext(tc.link); got != tc.want {
			t.Errorf("linkHasNext(%q) = %v, want %v", tc.link, got, tc.want)
		}
	}
}

func TestFetchReleasesPage(t *testing.T) {
	var mu sync.Mutex
	var paths, pages, perPages, accepts, uas []string
	rawPage1 := make([]map[string]any, 0, 10)
	for i := 0; i < 8; i++ {
		rawPage1 = append(rawPage1, map[string]any{
			"id":           100 + i,
			"tag_name":     "v0.2." + strconv.Itoa(i),
			"name":         "版本 " + strconv.Itoa(i),
			"body":         "说明 " + strconv.Itoa(i),
			"html_url":     "https://github.com/x/y/releases/tag/v0.2." + strconv.Itoa(i),
			"published_at": "2026-12-20T10:00:00Z",
			"draft":        false,
			"prerelease":   false,
		})
	}
	rawPage1 = append(rawPage1,
		map[string]any{"id": 200, "tag_name": "v0.3.0-draft", "draft": true, "published_at": "2026-12-28T00:00:00Z"},
		map[string]any{"id": 201, "tag_name": "v0.3.0-rc", "prerelease": true, "published_at": "2026-12-28T00:00:00Z"},
	)
	rawPage2 := []map[string]any{
		{"id": 300, "tag_name": "v0.1.1", "name": "旧版本", "body": "修复", "published_at": "2026-12-01T00:00:00Z"},
		{"id": 301, "tag_name": "v0.1.0", "name": "首个版本", "body": "初始", "published_at": "2026-11-30T00:00:00Z"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		paths = append(paths, r.URL.Path)
		pages = append(pages, r.URL.Query().Get("page"))
		perPages = append(perPages, r.URL.Query().Get("per_page"))
		accepts = append(accepts, r.Header.Get("Accept"))
		uas = append(uas, r.Header.Get("User-Agent"))
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("page") {
		case "1":
			w.Header().Set("Link", `<https://api.github.com/repos/`+updateRepo+`/releases?per_page=10&page=2>; rel="next", <https://api.github.com/repos/`+updateRepo+`/releases?per_page=10&page=2>; rel="last"`)
			_ = json.NewEncoder(w).Encode(rawPage1)
		default:
			_ = json.NewEncoder(w).Encode(rawPage2)
		}
	}))
	defer srv.Close()
	t.Setenv("CURSOR_BRIDGE_UPDATE_API", srv.URL)

	items, hasMore, err := fetchReleasesPage(context.Background(), srv.Client(), 1, 10)
	if err != nil {
		t.Fatalf("fetch page 1: %v", err)
	}
	if len(items) != 8 || !hasMore {
		t.Fatalf("page 1 = %d items hasMore=%v, want 8/false drafts and prereleases filtered and next link", len(items), hasMore)
	}
	if items[0].ID != 100 || items[0].TagName != "v0.2.0" || items[0].Name != "版本 0" || items[0].PublishedAt == "" {
		t.Errorf("page 1 first item = %+v", items[0])
	}
	for _, it := range items {
		if it.Draft || it.Prerelease {
			t.Errorf("draft/prerelease leaked: %+v", it)
		}
	}
	items2, hasMore2, err := fetchReleasesPage(context.Background(), srv.Client(), 2, 10)
	if err != nil {
		t.Fatalf("fetch page 2: %v", err)
	}
	if len(items2) != 2 || hasMore2 {
		t.Errorf("page 2 = %d items hasMore=%v", len(items2), hasMore2)
	}
	if items2[0].TagName != "v0.1.1" || len(items2[0].Assets) != 0 {
		t.Errorf("page 2 item = %+v", items2[0])
	}
	mu.Lock()
	defer mu.Unlock()
	for i := range paths {
		if paths[i] != "/repos/"+updateRepo+"/releases" {
			t.Errorf("path[%d] = %q", i, paths[i])
		}
		if perPages[i] != "10" {
			t.Errorf("per_page[%d] = %q, want 10", i, perPages[i])
		}
		if accepts[i] != "application/vnd.github+json" || uas[i] != "cursor-bridge-app" {
			t.Errorf("headers[%d]: accept=%q ua=%q", i, accepts[i], uas[i])
		}
	}
	if len(pages) != 2 || pages[0] != "1" || pages[1] != "2" {
		t.Errorf("pages = %v, want [1 2]", pages)
	}
}

func TestFetchReleasesPageHasMoreFallback(t *testing.T) {
	full := make([]map[string]any, 0, 10)
	for i := 0; i < 10; i++ {
		full = append(full, map[string]any{
			"id": i + 1, "tag_name": "v1.0." + strconv.Itoa(i),
			// Filtered rows still count toward a full page.
			"draft": i == 0, "prerelease": false,
		})
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch r.URL.Query().Get("page") {
		case "1":
			// No Link header: a full raw page means there may be more.
			_ = json.NewEncoder(w).Encode(full)
		case "2":
			// Link header present without rel="next": no more pages, even
			// though the raw page is full.
			w.Header().Set("Link", `<https://api.github.com/repositories/1/releases?page=1>; rel="prev"`)
			_ = json.NewEncoder(w).Encode(full)
		case "3":
			// Same as 1 but the last page of a mock: fewer than perPage.
			_ = json.NewEncoder(w).Encode(full[:3])
		default:
			_ = json.NewEncoder(w).Encode([]map[string]any{})
		}
	}))
	defer srv.Close()
	t.Setenv("CURSOR_BRIDGE_UPDATE_API", srv.URL)

	items, hasMore, err := fetchReleasesPage(context.Background(), srv.Client(), 1, 10)
	if err != nil {
		t.Fatalf("page 1: %v", err)
	}
	if len(items) != 9 || !hasMore {
		t.Errorf("page 1 = %d items hasMore=%v, want 9/true (raw page full)", len(items), hasMore)
	}
	if _, hasMore, err = fetchReleasesPage(context.Background(), srv.Client(), 2, 10); err != nil || hasMore {
		t.Errorf("page 2 hasMore=%v err=%v, want false/nil with prev-only Link", hasMore, err)
	}
	if items, hasMore, err = fetchReleasesPage(context.Background(), srv.Client(), 3, 10); err != nil || len(items) != 2 || hasMore {
		t.Errorf("page 3 = %d items hasMore=%v err=%v, want 2/false/nil", len(items), hasMore, err)
	}
	if items, hasMore, err = fetchReleasesPage(context.Background(), srv.Client(), 4, 10); err != nil || len(items) != 0 || hasMore {
		t.Errorf("page 4 = %d items hasMore=%v err=%v, want 0/false/nil", len(items), hasMore, err)
	}
}

func TestFetchReleasesPageErrors(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Query().Get("page") {
		case "1":
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"message":"API rate limit exceeded"}`))
		case "2":
			w.WriteHeader(http.StatusTooManyRequests)
			_, _ = w.Write([]byte(`{"message":"Too Many Requests"}`))
		case "3":
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"Server Error"}`))
		case "4":
			_, _ = w.Write([]byte(`[{"tag_name":`))
		default:
			w.WriteHeader(http.StatusNotFound)
			_, _ = w.Write([]byte(`{"message":"Not Found"}`))
		}
	}))
	defer srv.Close()
	t.Setenv("CURSOR_BRIDGE_UPDATE_API", srv.URL)
	for _, tc := range []struct {
		page int
		want string
	}{
		{1, "限流"},
		{2, "限流"},
		{3, "GitHub API 500：Server Error"},
		{4, "解析发布信息失败"},
		{5, "还没有发布版本"},
	} {
		_, _, err := fetchReleasesPage(context.Background(), srv.Client(), tc.page, 10)
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("page %d error = %v, want contains %q", tc.page, err, tc.want)
		}
	}
}

func TestMergeReleases(t *testing.T) {
	old := []updateRelease{
		{ID: 1, TagName: "v0.2.0", PublishedAt: "2026-12-20T00:00:00Z"},
		{ID: 2, TagName: "v0.1.0", PublishedAt: "2026-12-10T00:00:00Z"},
	}
	batch := []updateRelease{
		{ID: 2, TagName: "v0.1.0", PublishedAt: "2026-12-10T00:00:00Z"},
		{ID: 3, TagName: "v0.3.0", PublishedAt: "2026-12-30T00:00:00Z"},
		{ID: 4, TagName: "nightly", PublishedAt: "2026-12-25T00:00:00Z"},
		{ID: 5, TagName: "beta", PublishedAt: "2026-12-26T00:00:00Z"},
	}
	oldCopy := append([]updateRelease(nil), old...)
	got := mergeReleases(old, batch)
	wantTags := []string{"v0.3.0", "v0.2.0", "v0.1.0", "beta", "nightly"}
	if len(got) != len(wantTags) {
		t.Fatalf("merged len = %d (%+v), want %d", len(got), got, len(wantTags))
	}
	for i, tag := range wantTags {
		if got[i].TagName != tag {
			t.Errorf("merged[%d] = %q, want %q", i, got[i].TagName, tag)
		}
	}
	for i := range old {
		if old[i].ID != oldCopy[i].ID || old[i].TagName != oldCopy[i].TagName {
			t.Errorf("mergeReleases mutated its input at %d", i)
		}
	}
	// Same tag under a fresh ID is still a duplicate; ID wins over tag.
	if got := mergeReleases([]updateRelease{{ID: 7, TagName: "v0.4.0"}}, []updateRelease{{ID: 7, TagName: "v0.4.1"}}); len(got) != 1 || got[0].TagName != "v0.4.0" {
		t.Errorf("id dedupe = %+v", got)
	}
	if got := mergeReleases([]updateRelease{{TagName: "v0.5.0"}}, []updateRelease{{TagName: "v0.5.0"}}); len(got) != 1 {
		t.Errorf("tag dedupe = %+v", got)
	}
}

func TestReleaseSummaryAndFormatDate(t *testing.T) {
	if got := releaseSummary("", 2, 80); got != "" {
		t.Errorf("empty summary = %q", got)
	}
	body := "\n## 更新\n\n- 第一行\n- 第二行\n- 第三行\n"
	if got := releaseSummary(body, 2, 80); got != "## 更新\n- 第一行" {
		t.Errorf("summary 2 lines = %q", got)
	}
	long := strings.Repeat("字", 100)
	got := releaseSummary(long, 2, 80)
	if rs := []rune(got); len(rs) != 81 || !strings.HasSuffix(got, "…") {
		t.Errorf("summary rune limit = %d %q", len(rs), got)
	}
	if got := releaseSummary("只有一行", 2, 80); got != "只有一行" {
		t.Errorf("short summary = %q", got)
	}
	if got := formatReleaseDate("2026-12-31T15:02:11Z"); got != "2026-12-31" {
		t.Errorf("formatReleaseDate RFC3339 = %q", got)
	}
	if got := formatReleaseDate("2026-12-31"); got != "2026-12-31" {
		t.Errorf("formatReleaseDate passthrough = %q", got)
	}
	if got := formatReleaseDate("  2026-12-31  "); got != "2026-12-31" {
		t.Errorf("formatReleaseDate trimmed = %q", got)
	}
	if got := formatReleaseDate(""); got != "" {
		t.Errorf("formatReleaseDate empty = %q", got)
	}
}

func waitFor(t *testing.T, timeout time.Duration, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("condition not met before timeout")
}

func TestCheckUpdateFindsNewVersion(t *testing.T) {
	oldVer := mygo.App.Version()
	defer mygo.App.SetVersion(oldVer)
	mygo.App.SetVersion("0.1.0")

	body := "## v9.9.9 更新\n\n- 多段说明\n- 列表项\n\n```go\nfmt.Println(\"tail-marker\")\n```\n"
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/"+updateRepo+"/releases/latest" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"id":           999,
			"tag_name":     "v9.9.9",
			"name":         "v9.9.9",
			"body":         body,
			"html_url":     "https://github.com/" + updateRepo + "/releases/tag/v9.9.9",
			"published_at": "2027-01-02T00:00:00Z",
			"assets":       []map[string]any{{"name": "cursor-bridge-9.9.9.apk", "size": 10, "browser_download_url": "https://example.com/a.apk"}},
		})
	}))
	defer srv.Close()
	t.Setenv("CURSOR_BRIDGE_UPDATE_API", srv.URL)

	a := New()
	a.checkUpdate()
	waitFor(t, 2*time.Second, func() bool {
		st := a.snapshotUpdate()
		return st.checked && !st.checking
	})
	st := a.snapshotUpdate()
	if !st.haveNew || st.err != "" || st.latest == nil || st.latest.TagName != "v9.9.9" || st.latest.ID != 999 {
		t.Fatalf("update state = %+v latest=%+v", st, st.latest)
	}
	if !strings.Contains(st.latest.Body, "tail-marker") {
		t.Errorf("body was truncated: %q", st.latest.Body)
	}

	// The same release against an equal version is "already latest".
	mygo.App.SetVersion("9.9.9")
	a2 := New()
	a2.checkUpdate()
	waitFor(t, 2*time.Second, func() bool {
		st := a2.snapshotUpdate()
		return st.checked && !st.checking
	})
	st2 := a2.snapshotUpdate()
	if st2.haveNew || st2.err != "" || st2.latest == nil {
		t.Errorf("up-to-date state = %+v", st2)
	}
}

func TestLoadReleaseHistoryPaging(t *testing.T) {
	var mu sync.Mutex
	var pages []string
	makePage := func(prefix string, count, startID int, pubBase int) []map[string]any {
		out := make([]map[string]any, 0, count)
		for i := 0; i < count; i++ {
			out = append(out, map[string]any{
				"id":           startID + i,
				"tag_name":     prefix + strconv.Itoa(count-1-i),
				"name":         "版本 " + prefix + strconv.Itoa(count-1-i),
				"body":         "更新说明 " + prefix + strconv.Itoa(count-1-i),
				"published_at": "2026-12-" + strconv.Itoa(10+pubBase) + "T00:00:00Z",
			})
		}
		return out
	}
	page1 := makePage("v1.2.", 10, 100, 0)
	page2 := []map[string]any{
		// A duplicate of the last item of page 1 plus two older versions.
		{"id": 100, "tag_name": "v1.2.0", "published_at": "2026-12-10T00:00:00Z"},
		{"id": 200, "tag_name": "v1.1.5", "name": "v1.1.5", "body": "旧版本 5", "published_at": "2026-12-02T00:00:00Z"},
		{"id": 201, "tag_name": "v1.1.4", "name": "v1.1.4", "body": "旧版本 4", "published_at": "2026-12-01T00:00:00Z"},
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/repos/"+updateRepo+"/releases" {
			w.WriteHeader(http.StatusNotFound)
			return
		}
		page := r.URL.Query().Get("page")
		mu.Lock()
		pages = append(pages, page)
		mu.Unlock()
		w.Header().Set("Content-Type", "application/json")
		if page == "1" {
			w.Header().Set("Link", `<https://api.github.com/repositories/1/releases?per_page=10&page=2>; rel="next"`)
			_ = json.NewEncoder(w).Encode(page1)
			return
		}
		_ = json.NewEncoder(w).Encode(page2)
	}))
	defer srv.Close()
	t.Setenv("CURSOR_BRIDGE_UPDATE_API", srv.URL)

	a := New()
	a.loadReleaseHistoryPage()
	waitFor(t, 2*time.Second, func() bool {
		h := a.snapshotReleaseHistory()
		return h.loaded && !h.loading
	})
	h := a.snapshotReleaseHistory()
	if len(h.items) != 10 || !h.hasMore || h.err != "" || h.items[0].TagName != "v1.2.9" {
		t.Fatalf("after page 1: %d items hasMore=%v err=%q first=%q", len(h.items), h.hasMore, h.err, h.items[0].TagName)
	}
	a.loadReleaseHistoryPage()
	waitFor(t, 2*time.Second, func() bool {
		h := a.snapshotReleaseHistory()
		return !h.loading && len(h.items) == 12
	})
	h = a.snapshotReleaseHistory()
	if h.hasMore || h.err != "" || h.loaded != true {
		t.Errorf("after page 2: hasMore=%v err=%q loaded=%v", h.hasMore, h.err, h.loaded)
	}
	if h.items[0].TagName != "v1.2.9" || h.items[11].TagName != "v1.1.4" {
		t.Errorf("order = %q .. %q", h.items[0].TagName, h.items[len(h.items)-1].TagName)
	}
	// No more pages: another call must not hit the server.
	a.loadReleaseHistoryPage()
	time.Sleep(60 * time.Millisecond)
	mu.Lock()
	defer mu.Unlock()
	if len(pages) != 2 || pages[0] != "1" || pages[1] != "2" {
		t.Errorf("requested pages = %v, want [1 2]", pages)
	}
}

func TestLoadReleaseHistoryRetry(t *testing.T) {
	var mu sync.Mutex
	var pages []string
	attempts := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		pages = append(pages, r.URL.Query().Get("page"))
		attempts++
		n := attempts
		mu.Unlock()
		if n == 1 {
			w.WriteHeader(http.StatusInternalServerError)
			_, _ = w.Write([]byte(`{"message":"Server Error"}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode([]map[string]any{
			{"id": 1, "tag_name": "v1.0.0", "name": "v1.0.0", "body": "恢复成功", "published_at": "2026-12-31T00:00:00Z"},
		})
	}))
	defer srv.Close()
	t.Setenv("CURSOR_BRIDGE_UPDATE_API", srv.URL)

	a := New()
	a.loadReleaseHistoryPage()
	waitFor(t, 2*time.Second, func() bool {
		h := a.snapshotReleaseHistory()
		return !h.loading && h.err != ""
	})
	h := a.snapshotReleaseHistory()
	if !strings.Contains(h.err, "GitHub API 500") || len(h.items) != 0 || h.loaded {
		t.Fatalf("failed state = %+v", h)
	}
	// Retry runs the same failed page (page 1) again.
	a.loadReleaseHistoryPage()
	waitFor(t, 2*time.Second, func() bool {
		h := a.snapshotReleaseHistory()
		return !h.loading && h.loaded
	})
	h = a.snapshotReleaseHistory()
	if h.err != "" || len(h.items) != 1 || h.items[0].TagName != "v1.0.0" || h.hasMore {
		t.Errorf("retried state = %+v", h)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(pages) != 2 || pages[0] != "1" || pages[1] != "1" {
		t.Errorf("retry requested pages = %v, want [1 1]", pages)
	}
}
