package app

import (
	"testing"

	"github.com/malkafen/sx/internal/config"
)

func TestGroupsAfterNameReuse(t *testing.T) {
	setup(t)
	h := config.Host{Name: "web", Host: "192.0.2.1", User: "deploy"}
	if err := AddHost("lab", h); err != nil {
		t.Fatal(err)
	}
	s, err := Prepare(Request{Tenant: "lab", Target: "deploy@192.0.2.1", Groups: []string{"ops"}})
	if err != nil {
		t.Fatal(err)
	}
	h.Host = "192.0.2.2"
	if err := UpdateHost("lab", *hosts(t).Find("web"), h); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SaveAddress(); err == nil {
		t.Error("no warning about changed host")
	}
	if hosts(t).Find("web").InGroup("ops") {
		t.Fatal("added group to replacement")
	}
}

func TestGroupsForNamedAddress(t *testing.T) {
	for _, change := range []bool{false, true} {
		name := "unchanged"
		if change {
			name = "replaced"
		}
		t.Run(name, func(t *testing.T) {
			setup(t)
			h := config.Host{Name: "192.0.2.1", Host: "192.0.2.1", User: "deploy"}
			if err := AddHost("lab", h); err != nil {
				t.Fatal(err)
			}
			s, err := Prepare(Request{Tenant: "lab", Target: h.Name, Args: []string{"-l", "user"}, Groups: []string{"ops"}})
			if err != nil {
				t.Fatal(err)
			}
			if change {
				original := h
				h.Host = "192.0.2.2"
				if err := UpdateHost("lab", original, h); err != nil {
					t.Fatal(err)
				}
			}
			if _, err := s.SaveAddress(); (err != nil) != change {
				t.Fatalf("warning: %v", err)
			}
			if hosts(t).Find(h.Name).InGroup("ops") == change {
				t.Fatal("group membership does not match the original destination")
			}
		})
	}
}
