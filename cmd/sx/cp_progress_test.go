package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestCopyProgress(t *testing.T) {
	setupCopy(t, `#!/bin/sh
[ "$1" = -G ] && exit 0
cat >/dev/null
echo committed
`, `#!/bin/sh
for target do :; done
echo private >&2
printf data > "$target"
`)
	t.Chdir(paths.Home())
	if err := os.WriteFile("src", []byte("data"), 0600); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ args, want string }{
		{"--dry-run src web1:f", ""},
		{"src web1:f", "web1: 0 bytes\nweb1: 4 bytes\n"},
		{"web1:f dst", "web1: 0 bytes\nweb1: 4 bytes\n"},
	} {
		var out, diag bytes.Buffer
		code := cpSub(strings.Fields("--json --progress -t lab "+tc.args), &out, &diag)
		if code != 0 || !json.Valid(out.Bytes()) || diag.String() != tc.want {
			t.Fatalf("%s: %d %q %q", tc.args, code, out.String(), diag.String())
		}
	}
}
