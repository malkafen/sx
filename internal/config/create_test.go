package config

import (
	"errors"
	"os"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestCreateTenantRacingSave(t *testing.T) {
	for range 10 {
		configHome(t)
		start := make(chan struct{})
		done := make(chan error, 9)
		for range 8 {
			go func() { <-start; done <- CreateTenant("lab") }()
		}
		go func() {
			<-start
			done <- SaveHosts("lab", &HostsFile{Hosts: []Host{{Name: "web", Host: "example.com"}}})
		}()
		close(start)
		for range 9 {
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
		f, err := LoadHosts("lab")
		if err != nil || f.Find("web") == nil {
			t.Fatalf("concurrent edit lost: %+v, %v", f, err)
		}
	}
}

func TestCreateTenantKeepsDanglingLink(t *testing.T) {
	configHome(t)
	if err := os.MkdirAll(paths.TenantDir("lab"), 0o700); err != nil {
		t.Fatal(err)
	}
	path := paths.HostsFile("lab")
	if err := os.Symlink("missing", path); err != nil {
		t.Fatal(err)
	}
	if err := CreateTenant("lab"); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("expected missing file, got %v", err)
	}
	if target, err := os.Readlink(path); err != nil || target != "missing" {
		t.Errorf("link %q, %v", target, err)
	}
}
