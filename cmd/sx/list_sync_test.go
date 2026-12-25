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

func TestListSyncsAliases(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	f := config.HostsFile{Hosts: []config.Host{{Name: "web", Host: "192.0.2.10"}}}
	var out bytes.Buffer
	list := func(args ...string) string {
		t.Helper()
		if err := config.SaveHosts("lab", &f); err != nil {
			t.Fatal(err)
		}
		out.Reset()
		var stderr bytes.Buffer
		if code := run(append([]string{"-l", "-t", "lab"}, args...), &out, &stderr); code != 0 {
			t.Fatalf("exit %d: %s", code, stderr.String())
		}
		data, err := os.ReadFile(paths.GeneratedSSHConfig())
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if got := list(); !strings.Contains(got, "Host lab.web web\n  HostName 192.0.2.10\n") {
		t.Fatal(got)
	}
	if err := config.CreateTenant("other"); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.HostsFile("other"), []byte("hosts: [\n"), 0600); err != nil {
		t.Fatal(err)
	}
	f.Hosts[0].Host = "192.0.2.11"
	f.Hosts = append(f.Hosts, config.Host{Name: "db", Host: "192.0.2.12"})
	got := list("--json", "web")
	var rows []listedHost
	if err := json.Unmarshal(out.Bytes(), &rows); err != nil || len(rows) != 1 || rows[0].Alias != "lab.web" || rows[0].Host.Host != "192.0.2.11" {
		t.Fatalf("unexpected listing: %s", out.String())
	}
	if !strings.Contains(got, "Host lab.web web\n  HostName 192.0.2.11\n") ||
		!strings.Contains(got, "Host lab.db db\n  HostName 192.0.2.12\n") || strings.Contains(got, "192.0.2.10") {
		t.Fatal(got)
	}
}

func TestFailedTenantDropsStaleAliases(t *testing.T) {
	for _, tc := range []struct{ args, kind, want string }{
		{"-l -t lab", "invalid", ""},
		{"-l -t lab", "unreadable", ""},
		{"-l -t lab", "missing", `tenant "lab" not found`},
		{"-l -t lab --json web", "symlink", ""},
		{"cp -t lab file web1:/tmp/", "missing", `tenant "lab" not found`},
		{"cp -t lab file web1:/tmp/", "invalid", ""},
		{"run -t lab web1 -- uptime", "missing", `tenant "lab" not found`},
		{"-t lab web1 -- uptime", "missing", `tenant "lab" not found`},
	} {
		t.Run(tc.args+" "+tc.kind, func(t *testing.T) {
			emptyTenantSetup(t)
			var out, stderr bytes.Buffer
			if code := run([]string{"-l", "-t", "lab"}, &out, &stderr); code != 0 {
				t.Fatalf("exit %d: %s", code, stderr.String())
			}
			if err := os.WriteFile(paths.HostsFile("alt"), []byte("hosts: [{name: web1, host: 192.0.2.12}]\n"), 0600); err != nil {
				t.Fatal(err)
			}
			path := paths.HostsFile("lab")
			switch tc.kind {
			case "missing":
				if err := config.RemoveTenant("lab"); err != nil {
					t.Fatal(err)
				}
			case "unreadable":
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
				if err := os.Mkdir(path, 0700); err != nil {
					t.Fatal(err)
				}
			case "symlink":
				target := t.TempDir() + "/lab"
				if err := os.Rename(paths.TenantDir("lab"), target); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(target, paths.TenantDir("lab")); err != nil {
					t.Fatal(err)
				}
				fallthrough
			case "invalid":
				if err := os.WriteFile(path, []byte("hosts: [{name: web1, host: 192.0.2.99, port: 99999}]\n"), 0600); err != nil {
					t.Fatal(err)
				}
			}
			want := tc.want
			if want == "" {
				_, err := config.LoadHosts("lab")
				if err == nil {
					t.Fatal("expected a tenant load error")
				}
				want = err.Error()
			}
			want = "sx: " + want + "\n"
			out.Reset()
			if code := run(strings.Fields(tc.args), &out, &stderr); code != exitNotRun || out.Len() != 0 || stderr.String() != want {
				t.Fatalf("exit %d, stdout %q, stderr %q, want %q", code, out.String(), stderr.String(), want)
			}
			data, err := os.ReadFile(paths.GeneratedSSHConfig())
			if err != nil || bytes.Contains(data, []byte("lab.web1")) || !bytes.Contains(data, []byte("Host alt.web1 web1\n  HostName 192.0.2.12\n")) {
				t.Fatalf("unexpected aliases: %s, %v", data, err)
			}
		})
	}
}

func TestListFailsBeforePrintingStaleAliases(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	if err := config.SaveHosts("lab", &config.HostsFile{Hosts: []config.Host{{Name: "web", Host: "192.0.2.10"}}}); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(paths.GeneratedSSHConfig(), 0700); err != nil {
		t.Fatal(err)
	}
	var out, stderr bytes.Buffer
	if code := run([]string{"-l", "--json", "-t", "lab"}, &out, &stderr); code != exitNotRun || out.Len() != 0 || !strings.Contains(stderr.String(), "ssh_config") {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), stderr.String())
	}
	if err := os.WriteFile(paths.HostsFile("lab"), []byte("version: 2\n"), 0600); err != nil {
		t.Fatal(err)
	}
	stderr.Reset()
	want := "sx: " + paths.HostsFile("lab") + ": unsupported version 2\n"
	if code := run([]string{"-l", "-t", "lab"}, &out, &stderr); code != exitNotRun || out.Len() != 0 || stderr.String() != want {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), stderr.String())
	}
}

func TestListMissingGlobal(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	var out, stderr bytes.Buffer
	if code := run([]string{"-l", "--json"}, &out, &stderr); code != 0 || strings.TrimSpace(out.String()) != "[]" {
		t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), stderr.String())
	}
	data, err := os.ReadFile(paths.GeneratedSSHConfig())
	if err != nil || strings.Contains(string(data), "tenant global") {
		t.Fatalf("unexpected generated config %q, %v", data, err)
	}
}
