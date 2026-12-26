package app

import (
	"io"
	"os"
	"testing"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/history"
	"github.com/malkafen/sx/internal/paths"
)

func TestCommandAfterNameReuse(t *testing.T) {
	setup(t)
	t.Setenv("FAKE_MODE", "key")
	h := config.Host{Name: "web", Host: "192.0.2.1"}
	if err := AddHost("lab", h); err != nil {
		t.Fatal(err)
	}
	s, err := Prepare(Request{Tenant: "lab", Target: "web", Args: []string{"--", "true"}})
	if err != nil {
		t.Fatal(err)
	}
	h.Name = "old"
	if err := UpdateHost("lab", *hosts(t).Find("web"), h); err != nil {
		t.Fatal(err)
	}
	if err := AddHost("lab", config.Host{Name: "web", Host: "192.0.2.2"}); err != nil {
		t.Fatal(err)
	}
	if code, err := s.Run(t.Context(), nil, io.Discard, io.Discard, false); err != nil || code != 0 {
		t.Fatalf("%d: %v", code, err)
	}
	if !history.Last(history.Read("lab"))["web"].IsZero() {
		t.Fatal("command recorded for replacement")
	}
}

func TestFinishAfterJumpChange(t *testing.T) {
	e := setup(t)
	jump := config.Host{Name: "via", Host: "192.0.2.2"}
	for _, h := range []config.Host{jump, {Name: "web", Host: "192.0.2.1", Jump: "via"}} {
		if err := AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	e.onStart = func(_ *Session) {
		jump.Host = "192.0.2.3"
		if err := UpdateHost("lab", *hosts(t).Find("via"), jump); err != nil {
			t.Fatal(err)
		}
	}
	_, res := e.connectReq("key", Request{Tenant: "lab", Target: "web"})
	if res.Err != nil || res.Code != 0 || res.Host != "web" {
		t.Fatalf("connect: %+v", res)
	}
	if !history.Last(history.Read("lab"))["web"].IsZero() {
		t.Fatal("recorded through a different jump")
	}
}

func TestCommandDuringVaultWrite(t *testing.T) {
	setup(t)
	t.Setenv("FAKE_MODE", "key")
	if err := AddHost("lab", config.Host{Name: "web", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	s, err := Prepare(Request{Tenant: "lab", Target: "web", Args: []string{"--", "true"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := locked(func() error {
		code, err := s.Run(t.Context(), nil, io.Discard, io.Discard, false)
		if err != nil || code != 0 {
			t.Fatalf("%d: %v", code, err)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if history.Last(history.Read("lab"))["web"].IsZero() {
		t.Fatal("unrelated lock dropped history")
	}
}

func TestHistoryDuringInventoryWrite(t *testing.T) {
	setup(t)
	if err := AddHost("lab", config.Host{Name: "web", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	s, err := Prepare(Request{Tenant: "lab", Target: "web"})
	if err != nil {
		t.Fatal(err)
	}
	lock, err := inventoryLock("lab", unix.LOCK_EX)
	if err != nil {
		t.Fatal(err)
	}
	defer lock.Close()
	s.record(history.Record{Host: "web", Op: "ssh"})
	if len(history.Read("lab")) != 0 {
		t.Fatal("recorded during a conflicting edit")
	}
}

func TestHistoryMissingTenant(t *testing.T) {
	setup(t)
	h := config.Host{Name: "web", Host: "192.0.2.1"}
	if err := AddHost("lab", h); err != nil {
		t.Fatal(err)
	}
	s, err := Prepare(Request{Tenant: "lab", Target: "web"})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(paths.TenantDir("lab"), paths.TenantDir("old")); err != nil {
		t.Fatal(err)
	}
	s.record(history.Record{Host: "web", Op: "ssh"})
	if config.TenantExists("lab") {
		t.Fatal("history recreated a missing tenant")
	}
	if err := AddHost("lab", h); err != nil {
		t.Fatal(err)
	}
	if !config.TenantExists("lab") {
		t.Fatal("save did not create the tenant")
	}
}

func TestHistoryAfterJumpRename(t *testing.T) {
	setup(t)
	jump := config.Host{Name: "via", Host: "192.0.2.2"}
	for _, h := range []config.Host{jump, {Name: "web", Host: "192.0.2.1", Jump: "via"}} {
		if err := AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	s, err := Prepare(Request{Tenant: "lab", Target: "web"})
	if err != nil {
		t.Fatal(err)
	}
	jump.Name = "gate"
	if err := UpdateHost("lab", *hosts(t).Find("via"), jump); err != nil {
		t.Fatal(err)
	}
	s.record(history.Record{Host: "web", Op: "ssh"})
	if records := history.Read("lab"); len(records) != 1 || records[0].Host != "web" {
		t.Fatalf("history: %+v", records)
	}
}
