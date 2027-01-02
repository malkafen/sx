package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestParallelCopies(t *testing.T) {
	setupCopy(t, "#!/bin/sh\nexit 0\n", `#!/bin/sh
set -eu
for dst do :; done
case "$dst" in
*:serial)
    mkdir lock
    sleep 0.1
    rmdir lock ;;
*:concurrent)
    touch "$dst"
    until [ -e lab.web1:concurrent ] && [ -e lab.web2:concurrent ]; do sleep 0.05; done ;;
*) exit 5 ;;
esac
`)
	t.Chdir(paths.Home())
	for _, tc := range []struct {
		args string
		code int
	}{
		{"-g web -P 0 ssh serial", 64},
		{"--parallel 2 ssh web1:serial", 64},
		{"-g web -P 1 ssh serial", 0},
		{"-g web --parallel 2 ssh concurrent", 0},
		{"-g web -P 2147483647 ssh serial --bad", 64},
	} {
		var out, diag bytes.Buffer
		code := cpSub(strings.Fields("--json -T 5s -t lab "+tc.args), &out, &diag)
		if code != tc.code || !json.Valid(out.Bytes()) || diag.Len() != 0 {
			t.Fatalf("%s: %d %s %s", tc.args, code, out.String(), diag.String())
		}
	}
}

func TestParallelProgress(t *testing.T) {
	setupCopy(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
cat >/dev/null
echo committed
`, "#!/bin/sh\nexit 1\n")
	t.Chdir(paths.Home())
	if err := os.WriteFile("file", []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	var out, diag bytes.Buffer
	code := cpSub(strings.Fields("--json --progress -t lab -g web -P 2147483647 file dst"), &out, &diag)
	if code != 0 || !json.Valid(out.Bytes()) || strings.Count(diag.String(), "4 bytes\n") != 2 {
		t.Fatalf("%d %s %s", code, out.String(), diag.String())
	}
}
