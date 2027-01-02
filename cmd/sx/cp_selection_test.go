package main

import (
	"bytes"
	"encoding/json"
	"os"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestCopySelection(t *testing.T) {
	setupCopy(t, "#!/bin/sh\ntouch probe\n", `#!/bin/sh
for dst do :; done
echo "$dst" >> targets
`)
	t.Chdir(paths.Home())
	f, err := config.LoadHosts("lab")
	if err != nil {
		t.Fatal(err)
	}
	f.Find("web1").Groups = []string{"web", "blue"}
	f.Find("web2").Groups = []string{"web", "green"}
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		flags, hosts string
		code         int
	}{
		{"-g blue,green", "web1,web2", 0},
		{"--groups web --and blue,web", "web1", 0},
		{"-g web --exclude blue", "web2", 0},
		{"--regex web[12] --exclude green", "web1", 0},
		{"--hosts web1,web2 --and green", "web2", 0},
		{"--regex web", "", 2},
		{"-g blue --and green", "", 2},
		{"-g web --exclude missing", "", 2},
		{"-g unknown,blue", "", 2},
		{"--exclude blue", "", 64},
		{"--and blue", "", 64},
		{"--hosts web1 -g web", "", 64},
		{"--regex web -g web", "", 64},
		{"-g web -g blue", "", 64},
		{"-g --dry-run", "", 64},
	} {
		got := copySelectedNames(t, tc.flags+" --dry-run", tc.code)
		if got != tc.hosts {
			t.Errorf("%s: got %q, want %q", tc.flags, got, tc.hosts)
		}
	}
	checkFilteredCopy(t)
}

func checkFilteredCopy(t *testing.T) {
	t.Helper()
	for _, file := range []string{"probe", "targets"} {
		if _, err := os.Stat(file); !os.IsNotExist(err) {
			t.Fatalf("preview created %s", file)
		}
	}
	if got := copySelectedNames(t, "-g web --exclude green", 0); got != "web1" {
		t.Fatalf("copied to %q", got)
	}
	if data, err := os.ReadFile("targets"); err != nil || !strings.HasSuffix(string(data), "web1:dst\n") || bytes.Count(data, []byte("\n")) != 1 {
		t.Fatalf("destinations: %q %v", data, err)
	}
}

func copySelectedNames(t *testing.T, flags string, want int) string {
	t.Helper()
	var out, diag bytes.Buffer
	code := cpSub(strings.Fields("--json -t lab "+flags+" -- ssh dst"), &out, &diag)
	var report copyReport
	if err := json.Unmarshal(out.Bytes(), &report); err != nil || code != want || diag.Len() != 0 {
		t.Fatalf("%s: %d %s %s", flags, code, out.String(), diag.String())
	}
	var names []string
	for _, r := range report.Hosts {
		names = append(names, r.Host)
	}
	return strings.Join(names, ",")
}
