package runner

import (
	"net"
	"os"
	"path/filepath"
	"testing"
)

func TestProbeGControlPath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Chdir(dir)
	listener, err := net.Listen("unix", "mux socket")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { listener.Close() })

	prog := filepath.Join(dir, "ssh")
	const stub = `#!/bin/sh
printf '%s\n' "$PROBE_OUTPUT"
[ "$1" = -G ] && [ "$2" = -- ] && [ "$3" = example.com ]
`
	if err := os.WriteFile(prog, []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	const live = "controlpath ~/mux socket\n"
	mux := filepath.Join(dir, "mux socket")
	for _, tc := range []struct {
		output, path string
		active       bool
	}{
		{"controlpath none\n", "", false},
		{"controlpath\ncontrolpath \n", "", false},
		{live, mux, true},
		{live + "controlpath none\ncontrolpath\n", mux, true},
		{live + "controlpath ~/missing\n", filepath.Join(dir, "missing"), true},
		{live + "controlpath ~/ssh\n", prog, false},
	} {
		t.Setenv("PROBE_OUTPUT", tc.output+"connecttimeout 5\nserveraliveinterval 10")
		info, ok := ProbeG(t.Context(), prog, []string{"--", "example.com"})
		want := GInfo{ControlPath: tc.path, MuxActive: tc.active, ConnectTimeout: true, ServerAlive: true}
		if !ok || info != want {
			t.Errorf("%q: got %+v, %v, want %+v, true", tc.output, info, ok, want)
		}
	}

	t.Setenv("PROBE_OUTPUT", live)
	if info, ok := ProbeG(t.Context(), prog, nil); ok || info != (GInfo{}) {
		t.Errorf("failed probe returned %+v, %v", info, ok)
	}
}
