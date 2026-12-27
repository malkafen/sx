package main

import (
	"bytes"
	"runtime/debug"
	"testing"
)

func TestInstalledVersion(t *testing.T) {
	for _, tc := range []struct{ link, module, want string }{
		{"", "v1.2.3", "v1.2.3"},
		{"", "v1.2.4-0.20260101000000-012345678abc", "v1.2.4-0.20260101000000-012345678abc"},
		{"1.2.3", "v1.2.2", "1.2.3"},
		{"dev", "v1.2.2", "dev"},
		{"", "(devel)", "dev"},
		{"", "", "dev"},
	} {
		info := &debug.BuildInfo{Main: debug.Module{Version: tc.module}}
		if got := buildVersion(tc.link, info); got != tc.want {
			t.Errorf("buildVersion(%q,%q) = %q, want %q", tc.link, tc.module, got, tc.want)
		}
	}
	if got := buildVersion("", nil); got != "dev" {
		t.Errorf("no build info: %q", got)
	}
}

func TestVersionFlags(t *testing.T) {
	old := version
	defer func() { version = old }()
	version = "1.2.3"
	for _, flag := range []string{"-v", "--version"} {
		var out bytes.Buffer
		if code := run([]string{flag}, &out, &out); code != 0 || out.String() != "sx 1.2.3\n" {
			t.Errorf("%s: %q", flag, out.String())
		}
	}
}
