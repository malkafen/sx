package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestCopyBackup(t *testing.T) {
	setupCopy(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
for cmd do :; done
exec sh -c "$cmd"
`, `#!/bin/sh
for target do :; done
printf new > "$target"
`)
	t.Chdir(paths.Home())
	if err := os.WriteFile("old", []byte("previous"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Link("old", "target"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args, kind string
		code       int
	}{
		{"--no-clobber web1:f target", "usage", 64},
		{"--dry-run web1:f target", "planned", 0},
		{"web1:f missing", "ok", 0},
		{"web1:f target", "ok", 0},
		{"web1:f target", "backup_failed", 2},
		{"old web1:target", "backup_failed", 2},
	} {
		var out, diag bytes.Buffer
		code := cpSub(strings.Fields("--json --backup -t lab "+tc.args), &out, &diag)
		if code != tc.code || !strings.Contains(out.String(), tc.kind) || diag.Len() != 0 {
			t.Fatalf("%s: %d %s %s", tc.args, code, out.String(), diag.String())
		}
	}
	if err := os.WriteFile("old", []byte("edited"), 0600); err != nil {
		t.Fatal(err)
	}
	checkBackup(t)
}

func checkBackup(t *testing.T) {
	t.Helper()
	for file, want := range map[string]string{"target": "new", "target.bak": "previous", "missing": "new"} {
		data, err := os.ReadFile(file)
		if err != nil || string(data) != want {
			t.Fatalf("%s: %q %v", file, data, err)
		}
	}
	if info, err := os.Stat("target.bak"); err != nil || info.Mode().Perm() != 0600 {
		t.Fatalf("backup mode: %v %v", info, err)
	}
	if _, err := os.Stat("missing.bak"); !os.IsNotExist(err) {
		t.Fatal("unexpected backup")
	}
	if files, _ := filepath.Glob(".sx-*"); len(files) > 0 {
		t.Fatalf("left %v", files)
	}
}

func TestPreviewDownloadBackup(t *testing.T) {
	setupCopy(t, "#!/bin/sh\ntouch probe\n", "#!/bin/sh\ntouch probe\n")
	t.Chdir(paths.Home())
	for _, name := range []string{"file", "file.bak", "missing.bak", "link"} {
		if err := os.WriteFile(name, []byte("old"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink("absent", "link.bak"); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args, kind string
		code       int
	}{
		{"web1:source file", "backup_failed", 2},
		{"web1:dir/file .", "backup_failed", 2},
		{"web1:source link", "backup_failed", 2},
		{"web1:source missing", "planned", 0},
		{"file web1:file", "planned", 0},
	} {
		var out, diag bytes.Buffer
		code := cpSub(strings.Fields("--dry-run --json --backup -t lab "+tc.args), &out, &diag)
		if code != tc.code || !strings.Contains(out.String(), tc.kind) || diag.Len() != 0 {
			t.Errorf("%s: %d %s %s", tc.args, code, out.String(), diag.String())
		}
	}
	if _, err := os.Stat("probe"); !os.IsNotExist(err) {
		t.Fatal("started SSH or scp")
	}
}
