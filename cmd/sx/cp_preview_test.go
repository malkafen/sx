package main

import (
	"bytes"
	"os"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestCopyPreview(t *testing.T) {
	snapshotSetup(t, "#!/bin/sh\ntouch \"$HOME/probe\"\n")
	t.Chdir(paths.Home())
	f := config.HostsFile{Hosts: []config.Host{{Name: "web", Host: "192.0.2.1", Auth: "password"}}}
	f.Policy = &config.Policy{Tenant: &config.Rule{CPPaths: []string{"/tmp"}}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		args, want string
		code       int
	}{
		{"--dry-run ssh web:/tmp/a", `web upload: ["ssh"] -> "web:/tmp/a"`, 0},
		{"--dry-run web:/tmp/a web:/tmp/b .", "web download", 0},
		{"--dry-run web:/tmp/a new", "web download", 0},
		{"--dry-run web:/tmp/a missing/target", "", 2},
		{"--dry-run ssh web:/other", "", 3},
		{"--dry-run ssh unknown:/tmp/a", "", 2},
		{"--dry-run missing web:/tmp/a", "", 2},
		{"--dry-run . web:/tmp/a", "", 2},
		{"--dry-run -r . web:/tmp/a", "upload", 0},
		{"--dry-run web:/tmp/a web:/tmp/b", "", 64},
		{"--dry-run --dry-run=false ssh web:/tmp/a", "", 64},
		{"-t --dry-run -t lab ssh web:/tmp/a", "", 64},
		{"ssh --dry-run web:/tmp/a", "", 64},
	} {
		var out, diag bytes.Buffer
		code := cpSub(strings.Fields("-t lab "+tc.args), &out, &diag)
		if code != tc.code || !strings.Contains(out.String(), tc.want) {
			t.Errorf("%s: exit %d, stdout %q, stderr %q", tc.args, code, out.String(), diag.String())
		}
	}
	for _, path := range []string{"probe", "new", paths.GeneratedSSHConfig()} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Errorf("unexpected %s: %v", path, err)
		}
	}
}
