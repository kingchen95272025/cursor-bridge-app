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
	"testing"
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
