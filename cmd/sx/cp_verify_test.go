package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestVerifyCopy(t *testing.T) {
	setupCopy(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
for cmd do :; done
exec sh -c "$cmd"
`, `#!/bin/sh
for dst do :; done
printf abc > "$dst"
`)
	t.Chdir(paths.Home())
	prepareBadChecksum(t)
	for _, pair := range [][2]string{{"web1:source", "target"}, {"source", "web1:target"}} {
		var out, diag bytes.Buffer
		code := cpSub([]string{"--verify", "--json", "-t", "lab", pair[0], pair[1]}, &out, &diag)
		var report copyReport
		if err := json.Unmarshal(out.Bytes(), &report); err != nil || report.ErrorKind != "verification_failed" || code == 0 {
			t.Fatalf("%v: exit %d: %q %v", pair, code, out.String(), err)
		}
		data, err := os.ReadFile("target")
		if err != nil || string(data) != "old" {
			t.Fatalf("%v: %q %v", pair, data, err)
		}
	}
	if files, _ := filepath.Glob(".sx-*"); len(files) > 0 {
		t.Fatal(files)
	}
}

func TestVerifyDownload(t *testing.T) {
	setupCopy(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
echo 'ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad  -'
`, `#!/bin/sh
for dst do :; done
printf abc > "$dst"
`)
	t.Chdir(paths.Home())
	var out, diag bytes.Buffer
	code := cpSub([]string{"-t", "lab", "--verify", "--atomic", "web1:source", "target"}, &out, &diag)
	data, err := os.ReadFile("target")
	if code != 0 || err != nil || string(data) != "abc" {
		t.Fatalf("exit %d: %q %v %q", code, data, err, diag.String())
	}
}

func prepareBadChecksum(t *testing.T) {
	t.Helper()
	if err := os.WriteFile("source", []byte("abc"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("target", []byte("old"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("sha256sum", []byte("#!/bin/sh\ncat >/dev/null\necho 'invalid  -'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", paths.Home()+":"+os.Getenv("PATH"))
}
