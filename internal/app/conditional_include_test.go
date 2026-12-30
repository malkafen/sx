package app

import (
	"bytes"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestConditionalInclude(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	if err := config.SaveHosts("lab", &config.HostsFile{Hosts: []config.Host{
		{Name: "web", Host: "192.0.2.1"}, {Name: "gate", Host: "192.0.2.2"},
	}}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, paths.UserSSHConfig(), "Host web\n  ConnectTimeout 33\n  Include "+paths.GeneratedSSHConfig()+"\n")
	saved := resolve(t, Request{Tenant: "lab", Target: "web", Args: []string{"--", "hostname"}})
	if saved["hostname"] != "192.0.2.1" {
		t.Errorf("saved host resolved to %s", saved["hostname"])
	}
	literal := resolve(t, Request{Tenant: "lab", Target: "user@web", Args: []string{"--", "hostname"}})
	if literal["hostname"] != "web" || literal["connecttimeout"] != "33" {
		t.Errorf("literal resolved to %s, timeout %s", literal["hostname"], literal["connecttimeout"])
	}
	s, err := Prepare(Request{Tenant: "lab", Target: "user@web", Args: []string{"-J", "gate", "--", "hostname"}})
	if err != nil {
		t.Fatal(err)
	}
	if got := hopAddress(t, s, "lab.gate"); got != "192.0.2.2:22" {
		t.Errorf("jump resolved to %s", got)
	}
	noPrivateConfig(t)
}

func TestConditionalHostAliases(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	f := &config.HostsFile{Hosts: []config.Host{
		{Name: "web", Host: "192.0.2.1", Jump: "gate"},
		{Name: "gate", Host: "192.0.2.2"},
		{Name: "db", Host: "192.0.2.3"},
	}}
	if err := config.SaveHosts("global", f); err != nil {
		t.Fatal(err)
	}
	inc := "\n  Include " + paths.GeneratedSSHConfig() + "\n"
	for _, tc := range []struct {
		block  string
		active bool
	}{
		{"Host global.*", true},
		{"Host * !git.example.com", true},
		{"Host global.w?b global.gate", true},
		{"Host global.web" + inc + "Host global.gate", true},
		{"Host global.* !global.gate", false},
		{"Host global.* !*.web", false},
		{"Host GLOBAL.*", false},
		{"Match host onlyhere", false},
	} {
		t.Run(tc.block, func(t *testing.T) {
			writeFile(t, paths.UserSSHConfig(), tc.block+inc+"Host *\n  ConnectTimeout 33\n")
			req := Request{Tenant: "global", Target: "web", Args: []string{"--", "hostname"}}
			got := resolve(t, req)
			if got["hostname"] != "192.0.2.1" || (got["connecttimeout"] == "33") != tc.active {
				t.Errorf("host = %s, timeout = %s, want user config = %t", got["hostname"], got["connecttimeout"], tc.active)
			}
			s, err := Prepare(req)
			if err != nil {
				t.Fatal(err)
			}
			if got := hopAddress(t, s, "global.gate"); got != "192.0.2.2:22" {
				t.Errorf("jump = %s", got)
			}
		})
	}
}

func TestConditionalGroupSnapshot(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	if err := config.SaveHosts("lab", &config.HostsFile{Hosts: []config.Host{
		{Name: "web", Host: "192.0.2.1", Jump: "gate"},
		{Name: "gate", Host: "192.0.2.2"},
		{Name: "db", Host: "192.0.2.3"},
		{Name: "other", Host: "192.0.2.4"},
	}}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		pattern string
		active  bool
	}{
		{"lab.* !lab.other", true},
		{"lab.* !lab.db", false},
		{"lab.* !lab.gate", false},
	} {
		t.Run(tc.pattern, func(t *testing.T) {
			writeFile(t, paths.UserSSHConfig(), "Host "+tc.pattern+"\n  Include "+paths.GeneratedSSHConfig()+"\nHost *\n  ConnectTimeout 33\n")
			jobs, snapshot, err := PrepareGroup("lab", "", Selection{Hosts: []string{"web", "db"}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			remove, err := snapshot()
			if err != nil {
				t.Fatal(err)
			}
			defer remove()
			for _, job := range jobs {
				if job.Err != nil {
					t.Fatal(job.Err)
				}
				var out, stderr bytes.Buffer
				if code, err := job.Session.Run(t.Context(), nil, &out, &stderr, false); err != nil || code != 0 {
					t.Fatalf("run: exit %d, %v: %s", code, err, stderr.String())
				}
				if !strings.Contains(out.String(), "hostname 192.0.2.") || strings.Contains(out.String(), "connecttimeout 33\n") != tc.active {
					t.Errorf("%s: want user config = %t", job.Host, tc.active)
				}
			}
		})
	}
	noPrivateConfig(t)
}

func TestConditionalJumpAliases(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	for _, tenant := range []string{"lab", "ops"} {
		if err := config.SaveHosts(tenant, &config.HostsFile{Hosts: []config.Host{
			{Name: "web", Host: "192.0.2.1"}, {Name: "gate", Host: "192.0.2.2"},
		}}); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, paths.UserSSHConfig(), "Host lab.* ops.gate\n  Include "+paths.GeneratedSSHConfig()+"\nHost *\n  ConnectTimeout 33\n")
	for _, tc := range []struct {
		target, jumps string
		active        bool
	}{
		{"web", "ops.gate,gate", true},
		{"user@192.0.2.10", "ops.gate", true},
		{"web", "ops.web,gate", false},
	} {
		r := Request{Tenant: "lab", Target: tc.target, Args: []string{"-J", tc.jumps, "--", "hostname"}}
		got := resolve(t, r)
		if (got["connecttimeout"] == "33") != tc.active {
			t.Errorf("%s via %s: timeout = %s, want user config = %t", tc.target, tc.jumps, got["connecttimeout"], tc.active)
		}
	}
}

func TestConditionalCopySnapshot(t *testing.T) {
	setup(t)
	resolvingSSH(t)
	if err := config.SaveHosts("lab", &config.HostsFile{Hosts: []config.Host{
		{Name: "web", Host: "192.0.2.1", Jump: "gate"}, {Name: "gate", Host: "192.0.2.2"},
	}}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, paths.UserSSHConfig(), "Host lab.*\n  Include "+paths.GeneratedSSHConfig()+"\nHost *\n  ConnectTimeout 33\n")
	s, err := PrepareCopy(t.Context(), "lab", "", "web")
	if err != nil {
		t.Fatal(err)
	}
	old := SCPProg
	SCPProg = SSHProg
	t.Cleanup(func() { SCPProg = old })
	var out, stderr bytes.Buffer
	code, err := s.Copy(t.Context(), []string{"lab.web"}, nil, CopyOptions{Stdout: &out, Stderr: &stderr})
	if err != nil || code != 0 {
		t.Fatalf("copy: exit %d, %v: %s", code, err, stderr.String())
	}
	if !strings.Contains(out.String(), "hostname 192.0.2.1\n") || !strings.Contains(out.String(), "connecttimeout 33\n") {
		t.Error("copy snapshot omits the saved host or the user's timeout")
	}
	noPrivateConfig(t)
}

func TestDoctorScopedInclude(t *testing.T) {
	setup(t)
	writeFile(t, paths.UserSSHConfig(), "Host lab.*\n  Include "+paths.GeneratedSSHConfig()+"\n")
	if c := checkInclude(); c.OK || !strings.Contains(c.Detail, "conditional") {
		t.Fatalf("doctor: %+v", c)
	}
}
