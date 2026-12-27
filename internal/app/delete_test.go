package app

import (
	"bytes"
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/history"
	"github.com/malkafen/sx/internal/paths"
)

func TestDeleteRuleChange(t *testing.T) {
	for _, mode := range []string{"added", "explicit allow", "modified", "removed", "other host", "binding", "preset"} {
		t.Run(mode, func(t *testing.T) {
			setup(t)
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			h := config.Host{Name: "alpha", Host: "192.0.2.1", Preset: "vpn"}
			f := hosts(t)
			f.Hosts = []config.Host{h, {Name: "beta", Host: "192.0.2.2"}}
			f.Presets = map[string]config.Preset{"vpn": {Port: 2222}}
			rules := map[string]config.Rule{}
			if mode == "modified" || mode == "removed" {
				rules[h.Name] = config.Rule{MaxHosts: 2}
			}
			f.Policy = &config.Policy{Hosts: rules}
			must(config.SaveHosts("lab", f))
			views, err := Hosts("lab")
			must(err)
			switch mode {
			case "removed":
				delete(rules, h.Name)
			case "explicit allow":
				rules[h.Name] = config.Rule{Mode: config.ModeAllow}
			case "other host":
				rules["beta"] = config.Rule{MaxHosts: 1}
			case "binding":
				f.Hosts[0].RequireBinding = true
			case "preset":
				f.Presets["vpn"] = config.Preset{Port: 2223}
			default:
				rules[h.Name] = config.Rule{MaxHosts: 1}
			}
			must(config.SaveHosts("lab", f))
			path := paths.HostsFile("lab")
			before, err := os.ReadFile(path)
			must(err)
			err = RemoveHostIfUnchanged("lab", views[0])
			if mode == "other host" {
				must(err)
				saved := hosts(t)
				if saved.Find("alpha") != nil || saved.Policy == nil || saved.Policy.Hosts["beta"].MaxHosts != 1 {
					t.Fatal("unrelated policy changed")
				}
				return
			}
			if err == nil {
				t.Error("deleted a changed host")
			}
			after, err := os.ReadFile(path)
			must(err)
			if !bytes.Equal(before, after) {
				t.Error("inventory changed after conflict")
			}
		})
	}
}

func TestDeleteBeforeNameReuse(t *testing.T) {
	setup(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	a := config.Host{Name: "alpha", Host: "192.0.2.1"}
	b := config.Host{Name: "beta", Host: "192.0.2.2"}
	must(AddHost("lab", a))
	must(AddHost("lab", b))
	must(history.Append("lab", history.Record{Host: a.Name, Op: "ssh"}))
	must(history.Append("lab", history.Record{Host: b.Name, Op: "scp"}))
	views, err := Hosts("lab")
	must(err)
	dir, err := os.Open(paths.TenantState("lab"))
	must(err)
	defer dir.Close()
	must(unix.Flock(int(dir.Fd()), unix.LOCK_EX))
	deleted := make(chan error, 1)
	go func() { deleted <- RemoveHostIfUnchanged("lab", views[0]) }()
	deadline := time.NewTimer(5 * time.Second)
	defer deadline.Stop()
	poll := time.NewTicker(5 * time.Millisecond)
	defer poll.Stop()
	for hosts(t).Find(a.Name) != nil {
		select {
		case err := <-deleted:
			t.Fatalf("delete returned before history cleanup: %v", err)
		case <-deadline.C:
			dir.Close()
			<-deleted
			t.Fatal("delete not published")
		case <-poll.C:
		}
	}
	ctx, cancel := context.WithTimeout(t.Context(), 200*time.Millisecond)
	defer cancel()
	if err := lockedContext(ctx, func() error { return nil }); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("configuration lock released before history cleanup: %v", err)
	}
	next := b
	next.Name = a.Name
	renamed := make(chan error, 1)
	go func() { renamed <- UpdateHost("lab", b, next) }()
	must(dir.Close())
	must(<-deleted)
	must(<-renamed)
	records := history.Read("lab")
	if len(records) != 1 || records[0].Host != a.Name || records[0].Op != "scp" {
		t.Fatal("reused name lost history")
	}
}
