package app

import (
	"strings"
	"testing"
)

func TestShellDeviceListScript(t *testing.T) {
	script := shellDeviceListScript()
	if !strings.Contains(script, "window.__bridgeShellOpenDeviceList=function()") {
		t.Fatalf("script does not expose the page hook: %s", script)
	}
	if !strings.Contains(script, `location.href="`+shellDeviceListPath+`"`) {
		t.Fatalf("script does not navigate to the sentinel path: %s", script)
	}
}

func TestIsShellDeviceListNav(t *testing.T) {
	const origin = "https://cursor.example.com"
	cases := []struct {
		url  string
		want bool
	}{
		{origin + shellDeviceListPath, true},
		{origin + shellDeviceListPath + "?x=1", true},
		{origin + "/?shell=1", false},
		{origin + "/", false},
		{origin + "/some/other/path", false},
		{"https://other.example.com" + shellDeviceListPath, false},
		{"http://cursor.example.com" + shellDeviceListPath, false},
		{"https://cursor.example.com.evil.test" + shellDeviceListPath, false},
		{"about:blank", false},
		{"", false},
	}
	for _, tc := range cases {
		if got := isShellDeviceListNav(tc.url, origin); got != tc.want {
			t.Errorf("isShellDeviceListNav(%q, %q) = %v, want %v", tc.url, origin, got, tc.want)
		}
	}
	if isShellDeviceListNav(origin+shellDeviceListPath, "") {
		t.Error("empty origin must never match the sentinel")
	}
}
