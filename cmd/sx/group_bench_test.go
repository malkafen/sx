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
		jobs, code := runJobs("lab", "", app.Selection{Groups: []string{"web"}}, nil, []string{"uptime"}, 0, false, runDiagnostics{Writer: io.Discard})
		if code != 0 || len(jobs) != len(f.Hosts) {
			b.Fatalf("exit %d, got %d jobs", code, len(jobs))
		}
	}
}
