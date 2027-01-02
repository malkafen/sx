package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestExclusiveDownload(t *testing.T) {
	setupCopy(t, "#!/bin/sh\nexit 0\n", `#!/bin/sh
for path do :; done
printf new > "$path"
printf other > race
`)
	t.Chdir(paths.Home())
	for _, tc := range []struct {
		flags, dst, want string
		exit             int
	}{
		{"--no-clobber", "race", "other", 2},
		{"--no-clobber --dry-run", "race", "other", 2},
		{"--atomic --no-clobber", "new", "new", 0},
		{"-t --no-clobber -t lab", "race", "other", 64},
		{"--no-clobber --no-clobber=false", "race", "other", 64},
	} {
		var out, diag bytes.Buffer
		code := cpSub(strings.Fields("-t lab "+tc.flags+" web1:file "+tc.dst), &out, &diag)
		data, err := os.ReadFile(tc.dst)
		if err != nil || code != tc.exit || string(data) != tc.want {
			t.Errorf("%+v: exit %d, content %q, error %v, stderr %q", tc, code, data, err, diag.String())
		}
		if files, _ := filepath.Glob(".sx-*"); len(files) > 0 {
			t.Fatal(files)
		}
	}
}

func TestExclusiveUpload(t *testing.T) {
	setupCopy(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
for cmd do :; done
mkdir dst || exit 1
printf other > dst/race
exec sh -c "$cmd"
`, "#!/bin/sh\nexit 1\n")
	t.Chdir(paths.Home())
	var out, diag bytes.Buffer
	code := cpSub(strings.Fields("-t lab --no-clobber --json ssh web1:dst/race"), &out, &diag)
	data, err := os.ReadFile("dst/race")
	if err != nil || code == 0 || string(data) != "other" || !strings.Contains(out.String(), "no_clobber") {
		t.Fatalf("exit %d: %q, %q, %v", code, data, out.String(), err)
	}
	checkUploadDirectory(t)
}
