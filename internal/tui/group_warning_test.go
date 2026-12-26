package tui

import (
	"testing"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func TestGroupWarningAfterJumpChange(t *testing.T) {
	setup(t, "lab")
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "gate", Host: "192.0.2.1"},
		{Name: "web", Host: "192.0.2.2", Jump: "gate"},
	}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	s, err := app.Prepare(app.Request{Tenant: "lab", Target: "192.0.2.2", Groups: []string{"ops"}})
	if err != nil {
		t.Fatal(err)
	}
	f.Hosts[0].Host = "192.0.2.3"
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	m := model{tenant: "lab"}
	m.saveAtLogin(s)
	if m.status != "warning: groups not added: host web changed" {
		t.Errorf("status %q", m.status)
	}
	got, err := config.LoadHosts("lab")
	if err != nil || got.Find("web").InGroup("ops") {
		t.Fatalf("unexpected group change: %v, %v", got, err)
	}
}
