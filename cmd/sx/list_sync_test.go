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
