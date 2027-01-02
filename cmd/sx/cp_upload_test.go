package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestUploadCommitLoss(t *testing.T) {
	setupCopy(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
cat >/dev/null
echo remote-diagnostics >&2
exit 255
`, "#!/bin/sh\nexit 1\n")
	var out, diag bytes.Buffer
	code := cpSub([]string{"-t", "lab", "--atomic", "--json", filepath.Join(paths.Home(), "ssh"), "web1:out"}, &out, &diag)
	var report copyReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil || code == 0 || report.ErrorKind != "commit_unknown" || diag.Len() != 0 {
		t.Fatalf("exit %d: %q %q", code, out.String(), diag.String())
	}
}

func TestAtomicUpload(t *testing.T) {
	setupCopy(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
for cmd do :; done
exec sh -c "$cmd"
`, "#!/bin/sh\nexit 1\n")
	t.Chdir(paths.Home())
	src := "file ' ; $(touch unexpected)"
	if err := os.WriteFile(src, []byte("data\x00\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir("dst", 0700); err != nil {
		t.Fatal(err)
	}
	var out, diag bytes.Buffer
	code := cpSub([]string{"--atomic", "-t", "lab", src, "web1:dst/"}, &out, &diag)
	data, err := os.ReadFile("dst/" + src)
	help, _ := exec.Command("mv", "--help").Output()
	if bytes.Contains(help, []byte("--no-copy")) {
		if code != 0 || err != nil || string(data) != "data\x00\n" {
			t.Fatalf("exit %d: %q %v %v", code, data, err, diag.String())
		}
	} else if code == 0 || !os.IsNotExist(err) {
		t.Fatal("unsafe rename fallback")
	}
	checkUploadDirectory(t)
}

func checkUploadDirectory(t *testing.T) {
	t.Helper()
	if _, err := os.Stat("unexpected"); !os.IsNotExist(err) {
		t.Fatal("executed file name")
	}
	if files, _ := filepath.Glob("dst/.sx-*"); len(files) != 0 {
		t.Fatalf("left %v", files)
	}
}
