package main

import (
	"fmt"
	"io"
	"path/filepath"
	"testing"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func BenchmarkGroupJobs(b *testing.B) {
	dir := b.TempDir()
	b.Setenv("HOME", dir)
	b.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	b.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	b.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, "run"))
	if err := config.CreateTenant("lab"); err != nil {
		b.Fatal(err)
	}
	f := config.HostsFile{Defaults: config.Preset{User: "user"}}
	for i := range 100 {
		f.Hosts = append(f.Hosts, config.Host{Name: fmt.Sprintf("web%d", i), Host: "192.0.2.1", Groups: []string{"web"}})
	}
	if err := config.SaveHosts("lab", &f); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		o := runOptions{sel: app.Selection{Groups: []string{"web"}}, command: []string{"uptime"}}
		plan, code := o.runJobs(b.Context(), "lab", runDiagnostics{Writer: io.Discard})
		if code != 0 || len(plan.jobs) != len(f.Hosts) {
			b.Fatalf("exit %d, invalid plan", code)
		}
		remove, err := plan.snapshot()
		if err != nil {
			b.Fatal(err)
		}
		remove()
	}
}
