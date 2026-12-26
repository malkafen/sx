package main

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestGroupCutNotice(t *testing.T) {
	snapshotSetup(t, `#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && exit 0; done
printf 'abcd\nefgh' >&2
`)
	saveRoute(t, "192.0.2.1", "192.0.2.12")
	for _, n := range []string{"4", "5"} {
		var stderr bytes.Buffer
		code := run(strings.Fields("run -t lab --hosts web1 -M "+n+" -- x"), io.Discard, &stderr)
		want := "web1 | abcd\nweb1 | sx: stderr cut at " + n + " bytes\n"
		if code != 0 || stderr.String() != want {
			t.Errorf("limit %s: exit %d, stderr %q, want %q", n, code, stderr.String(), want)
		}
	}
}
