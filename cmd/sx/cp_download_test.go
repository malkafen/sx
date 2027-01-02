package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestAtomicDownload(t *testing.T) {
	setupCopy(t, "#!/bin/sh\nexit 0\n", `#!/bin/sh
for target do :; done
printf new > "$target" || exit 9
case "$*" in
*partial*) exit 5 ;;
*slow*) sleep 10 ;;
*cleanup*) touch "$(dirname "$target")/other"; exit 5 ;;
esac
chmod 640 "$target"
`)
	t.Chdir(paths.Home())
	if err := os.Symlink("target", "link"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args, want string
		exit       int
	}{
		{"web1:partial target", "old", 5},
		{"-T 150ms web1:slow target", "old", 124},
		{"web1:file link", "old", 2},
		{"--dry-run web1:file link", "old", 2},
		{"web1:file missing/target", "old", 2},
		{"web1:* target", "old", 64},
		{"-r web1:file target", "old", 64},
		{"web1:file web1:other target", "old", 64},
		{"web1:file target", "new", 0},
		{"-p web1:target .", "new", 0},
	} {
		t.Run(tc.args, func(t *testing.T) {
			if err := os.WriteFile("target", []byte("old"), 0600); err != nil {
				t.Fatal(err)
			}
			var out, diag bytes.Buffer
			code := cpSub(strings.Fields("-t lab --atomic "+tc.args), &out, &diag)
			data, err := os.ReadFile("target")
			if code != tc.exit || err != nil || string(data) != tc.want {
				t.Fatalf("exit %d, target %q (%v), stderr %q", code, data, err, diag.String())
			}
			if files, _ := filepath.Glob(".sx-*"); len(files) > 0 {
				t.Fatalf("left %v", files)
			}
		})
	}
	info, err := os.Stat("target")
	if err != nil || info.Mode().Perm() != 0640 {
		t.Fatalf("preserve mode: %v %v", info, err)
	}
	var diag bytes.Buffer
	code := cpSub(strings.Fields("-t lab --atomic web1:cleanup target"), new(bytes.Buffer), &diag)
	if code == 0 || !strings.Contains(diag.String(), "directory not empty") {
		t.Fatalf("cleanup: exit %d, stderr %q", code, diag.String())
	}
}

func TestDownloadParentResolution(t *testing.T) {
	setupCopy(t, "#!/bin/sh\nexit 0\n", `#!/bin/sh
for target do :; done
printf new > "$target"
`)
	t.Chdir(paths.Home())
	for _, dir := range []string{"nest/child", "nest/target"} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("nest/child", "link"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args string
		code int
	}{
		{"--dry-run web1:file missing/../out", 2},
		{"--dry-run --atomic web1:file missing/../out", 2},
		{"--atomic web1:file missing/../out", 2},
		{"--dry-run web1:file link/../target/out", 0},
		{"--dry-run --atomic web1:file link/../target/out", 0},
		{"--atomic web1:file link/../target/out", 0},
	} {
		var out, diag bytes.Buffer
		code := cpSub(strings.Fields("-t lab "+tc.args), &out, &diag)
		if code != tc.code {
			t.Errorf("%s: exit %d, want %d: %s", tc.args, code, tc.code, diag.String())
		}
	}
	if b, err := os.ReadFile("nest/target/out"); err != nil || string(b) != "new" {
		t.Fatalf("download: %q (%v)", b, err)
	}
}
