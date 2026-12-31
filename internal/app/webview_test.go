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

func TestSamePageTarget(t *testing.T) {
	cases := []struct {
		url  string
		id   string
		want bool
	}{
		{"https://cursor.example.com/?shell=1&conversation=conv-1", "conv-1", true},
		{"https://cursor.example.com/?shell=1&conversation=conv-1&theme=dark", "conv-1", true},
		{"https://cursor.example.com/?shell=1&conversation=conv-2", "conv-1", false},
		{"https://cursor.example.com/?shell=1", "conv-1", false},
		{"https://cursor.example.com/?shell=1&conversation=conv-1", "", false},
		{"https://cursor.example.com/?shell=1", "", true},
		{"", "", false},
		{"", "conv-1", false},
		{"not a url", "conv-1", false},
	}
	for _, tc := range cases {
		if got := samePageTarget(tc.url, tc.id); got != tc.want {
			t.Errorf("sameConversationURL(%q, %q) = %v, want %v", tc.url, tc.id, got, tc.want)
		}
	}
}
