package main

import (
	"bytes"
	"io"
	"os"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func previewHosts(t *testing.T) {
	t.Helper()
	emptyTenantSetup(t)
	if err := os.WriteFile(paths.VaultFile(), nil, 0600); err != nil {
		t.Fatal(err)
	}
	f := config.HostsFile{
		Presets: map[string]config.Preset{"via": {Jump: "gate"}},
		Hosts: []config.Host{
			{Name: "gate", Host: "2001:db8::1", Port: 2222, User: "deploy", Auth: "password"},
			{Name: "b", Host: "2001:db8::3", Groups: []string{"web"}},
			{Name: "a", Host: "192.0.2.2", Preset: "via", Groups: []string{"web"}},
		},
	}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
}

func TestPreviewOutput(t *testing.T) {
	previewHosts(t)
	const a = `{"name":"a","host":"192.0.2.2","user":"","port":22,"preset":"via",` +
		`"jumps":[{"name":"gate","host":"2001:db8::1","user":"deploy","port":2222}],"needs_vault":true}`
	const b = `{"name":"b","host":"2001:db8::3","user":"","port":22,"jumps":[],"needs_vault":false}`
	for _, tc := range []struct{ args, want string }{
		{"-g web", "lab: 2 host(s)\ngate deploy@[2001:db8::1]:2222 -> a 192.0.2.2:22 @via  vault=true\n" +
			"b [2001:db8::3]:22  vault=false\n"},
		{"--json -g web", `{"tenant":"lab","count":2,"hosts":[` + a + "," + b + "]}\n"},
		{"--ndjson -g web", a + "\n" + b + "\n"},
		{"--preset via --hosts b", "lab: 1 host(s)\n" +
			"gate deploy@[2001:db8::1]:2222 -> b [2001:db8::3]:22 --preset via  vault=true\n"},
		{"--preset via b -l user -p 2200", "lab: 1 host(s)\n" +
			"gate deploy@[2001:db8::1]:2222 -> b user@[2001:db8::3]:2200 --preset via  vault=true\n"},
	} {
		got := checkRunSub(t, "--dry-run "+tc.args+" -- uptime", 0, "")
		if got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.args, got, tc.want)
		}
	}
}

type previewWriter struct {
	failAt int
	writes int
}

func (w *previewWriter) Write(p []byte) (int, error) {
	w.writes++
	if w.writes == w.failAt {
		return 0, io.ErrClosedPipe
	}
	return len(p), nil
}

func TestPreviewWriteError(t *testing.T) {
	previewHosts(t)
	for _, tc := range []struct {
		flag   string
		failAt int
	}{
		{"", 1}, {"", 2}, {"--json", 1}, {"--ndjson", 1}, {"--ndjson", 2},
	} {
		out := &previewWriter{failAt: tc.failAt}
		var stderr bytes.Buffer
		args := strings.Fields("--dry-run " + tc.flag + " -g web -- uptime")
		code := runSub(args, out, &stderr)
		if code != 1 || stderr.String() != "sx: io: read/write on closed pipe\n" || out.writes != tc.failAt {
			t.Errorf("%q fail at %d: exit %d, stderr %q, writes %d", tc.flag, tc.failAt, code, stderr.String(), out.writes)
		}
	}
}
