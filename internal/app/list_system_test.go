package app

import (
	"path/filepath"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/sshconfig"
)

func TestListSystemConfig(t *testing.T) {
	setup(t)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(t.TempDir(), "config path"))
	resolvingSSH(t)
	f := &config.HostsFile{Hosts: []config.Host{{Name: "web", Host: "192.0.2.1"}}}
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	writeFile(t, paths.UserSSHConfig(), sshconfig.IncludeLine()+"\nHost *\n  ConnectTimeout 33\n")
	old := sshconfig.SystemConfig
	sshconfig.SystemConfig = filepath.Join(t.TempDir(), "system_config")
	t.Cleanup(func() { sshconfig.SystemConfig = old })
	writeFile(t, sshconfig.SystemConfig, "Host *\n  ServerAliveCountMax 7\n  ConnectTimeout 44\n")
	reqs := []Request{{Tenant: "lab", Target: "web", SavedOnly: true, Args: []string{"--", "hostname"}}}
	if _, err := PinList(reqs, f); err != nil {
		t.Fatal(err)
	}
	f.Hosts[0].Host = "192.0.2.2"
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	got := resolve(t, reqs[0])
	if got["hostname"] != "192.0.2.1" || got["connecttimeout"] != "33" || got["serveralivecountmax"] != "7" {
		t.Fatalf("got host %s, user timeout %s, system count %s", got["hostname"], got["connecttimeout"], got["serveralivecountmax"])
	}
	noPrivateConfig(t)
}
