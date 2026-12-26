package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"testing"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func BenchmarkLineWriter(b *testing.B) {
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"short", bytes.Repeat([]byte("status ok\r\n"), 1024)},
		{"long", bytes.Repeat([]byte("x"), 256<<10)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			var mu sync.Mutex
			b.ReportAllocs()
			b.SetBytes(int64(len(tc.data)))
			for b.Loop() {
				w := lineWriter{mu: &mu, w: io.Discard, pfx: "web1 | "}
				w.Write(tc.data)
				w.flush()
			}
		})
	}
}

func BenchmarkCapWriter(b *testing.B) {
	const limit = 64 << 10
	for _, tc := range []struct {
		name string
		data []byte
	}{
		{"below", bytes.Repeat([]byte("x"), 32<<10)},
		{"above", bytes.Repeat([]byte("x"), 128<<10)},
		{"multibyte", bytes.Repeat([]byte("€"), 32<<10)},
	} {
		b.Run(tc.name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(tc.data)))
			for b.Loop() {
				w := capWriter{w: io.Discard, left: limit}
				for p := tc.data; len(p) > 0; {
					n := min(8192, len(p))
					w.Write(p[:n])
					p = p[n:]
				}
				w.close()
			}
		})
	}
}

func BenchmarkRunAll(b *testing.B) {
	dir := b.TempDir()
	for _, key := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR"} {
		b.Setenv(key, dir)
	}
	old := app.SSHProg
	app.SSHProg = filepath.Join(dir, "ssh")
	b.Cleanup(func() { app.SSHProg = old })
	if err := os.WriteFile(app.SSHProg, []byte(fakeSSH), 0755); err != nil {
		b.Fatal(err)
	}
	var f config.HostsFile
	for i := range 50 {
		f.Hosts = append(f.Hosts, config.Host{Name: fmt.Sprintf("web%02d", i), Host: "192.0.2.1", Groups: []string{"web"}})
	}
	if err := config.SaveHosts("lab", &f); err != nil {
		b.Fatal(err)
	}
	o := runOptions{parallel: 10, sel: app.Selection{Groups: []string{"web"}}}
	plan, code := runJobs(b.Context(), "lab", "", o.sel, nil, []string{"uptime"}, false, runDiagnostics{Writer: io.Discard})
	if code != 0 || len(plan.jobs) != len(f.Hosts) {
		b.Fatalf("exit %d, invalid plan", code)
	}
	remove, err := plan.snapshot()
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(remove)
	for _, mode := range []string{"prefixed", "captured"} {
		b.Run(mode, func(b *testing.B) {
			capture := mode == "captured"
			b.ReportAllocs()
			for b.Loop() {
				rows := o.runAll(b.Context(), plan.jobs, nil, nil, capture, nil, io.Discard, io.Discard)
				for _, row := range rows {
					if row.Exit != 0 {
						b.Fatalf("%s: exit %d, %s", row.Host, row.Exit, row.Error)
					}
				}
			}
		})
	}
}
