package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestListWarnsOnBrokenConfig(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	t.Setenv("XDG_STATE_HOME", dir)
	file := filepath.Join(dir, "sx", "config.yaml")
	if err := os.MkdirAll(filepath.Dir(file), 0700); err != nil {
		t.Fatal(err)
	}
	broken := []byte("current: [\n")
	if err := os.WriteFile(file, broken, 0600); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"-l", "--json", "-t", "global"},
		{"run", "-t", "missing", "host", "--", "true"},
		{"cp", "-t", "missing", "a", "host:b"},
		{"-t", "missing", "host", "--", "true"},
	} {
		var out, errOut bytes.Buffer
		run(args, &out, &errOut)
		if !strings.Contains(errOut.String(), "config.yaml") {
			t.Errorf("%v: missing config warning: %q", args, errOut.String())
		}
	}
	if data, err := os.ReadFile(file); err != nil || !bytes.Equal(data, broken) {
		t.Fatalf("config changed: %q, %v", data, err)
	}
}

func TestCommandTenantFailure(t *testing.T) {
	marker := emptyTenantSetup(t)
	if err := os.Rename(paths.TenantDir("alt"), paths.TenantDir("global")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ args, cfg, kind, cause string }{
		{"run --dry-run web1 -- uptime", "current: lab\nstats: [", "", "yaml: line 2:"},
		{"run --dry-run --json web1 -- uptime", "current: gone", "tenant_not_found", ""},
		{"run -g web --json -- uptime", "current: [lab]", "tenant_error", "!!seq"},
		{"run --ndjson web1 -- uptime", "current: lab\nstats: [", "tenant_error", "yaml: line 2:"},
		{"run web1 -- uptime", "current: gone", "", ""},
		{"cp file web1:/tmp/", "current: gone", "", ""},
		{"web1 -- uptime", "current: Bad!", "", "Bad!"},
		{"-l", "current: ''", "", `""`},
		{"-l", "current: " + strings.Repeat("a", 33), "", "32"},
		{"-l", "current: lab\ncurrent: global", "", "line 2:"},
		{"-l --json", "current: null", "tenant_error", "null"},
		{"-l --json", "current: gone", "tenant_not_found", ""},
		{"run --script - --json web1", "current: gone", "tenant_not_found", ""},
	} {
		t.Run(tc.args+"/"+tc.cfg, func(t *testing.T) {
			if err := os.WriteFile(paths.GlobalConfig(), []byte(tc.cfg), 0600); err != nil {
				t.Fatal(err)
			}
			input, err := os.Open(paths.GlobalConfig())
			if err != nil {
				t.Fatal(err)
			}
			old := os.Stdin
			os.Stdin = input
			defer func() {
				os.Stdin = old
				input.Close()
			}()
			var out, stderr bytes.Buffer
			code := run(strings.Fields(tc.args), &out, &stderr)
			msg := strings.TrimSuffix(stderr.String(), "\n")
			if code != 2 || out.Len() != 0 || strings.Count(stderr.String(), "\n") != 1 {
				t.Errorf("exit %d, stdout %q, stderr %q", code, out.String(), msg)
			}
			if tc.kind != "" {
				var r runResult
				if err := json.Unmarshal(stderr.Bytes(), &r); err != nil || r.Exit != 2 || r.Stage != "prepare" || r.ErrorKind != tc.kind {
					t.Errorf("want %s, got %q", tc.kind, msg)
				}
				msg = r.Error
			}
			if !strings.Contains(msg, "use -t") || strings.ContainsAny(msg, "\r\n") {
				t.Errorf("want a one-line error with a tenant hint, got %q", msg)
			}
			if tc.cause != "" && (!strings.Contains(msg, paths.GlobalConfig()) || !strings.Contains(msg, tc.cause)) {
				t.Errorf("want config path and %q, got %q", tc.cause, msg)
			}
			if pos, err := input.Seek(0, io.SeekCurrent); err != nil || pos != 0 {
				t.Errorf("stdin offset %d, %v", pos, err)
			}
		})
	}
	if _, err := os.Stat(marker); !os.IsNotExist(err) {
		t.Fatal("ssh or scp started")
	}
}

func TestCommandTenantConfig(t *testing.T) {
	emptyTenantSetup(t)
	for _, tc := range []struct {
		cfg, flags, want string
		warn             bool
	}{
		{"current: lab\nstats: [", "-t lab", "lab", true},
		{"stats: wrong\ncurrent: lab", "", "lab", true},
		{"stats: false", "", "global", false},
		{"current: global", "", "global", false},
	} {
		if err := os.WriteFile(paths.GlobalConfig(), []byte(tc.cfg), 0600); err != nil {
			t.Fatal(err)
		}
		var out, stderr bytes.Buffer
		args := strings.Fields("run --dry-run " + tc.flags + " user@192.0.2.1 -- uptime")
		if code := run(args, &out, &stderr); code != 0 || !strings.HasPrefix(out.String(), tc.want+":") ||
			strings.Contains(stderr.String(), "config.yaml") != tc.warn {
			t.Errorf("%q: exit %d, stdout %q, stderr %q", tc.cfg, code, out.String(), stderr.String())
		}
	}
	if config.TenantExists("global") {
		t.Fatal("dry run created global")
	}
}

func TestCommandTenantUnreadable(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	if err := os.MkdirAll(paths.GlobalConfig(), 0700); err != nil {
		t.Fatal(err)
	}
	_, err := os.ReadFile(paths.GlobalConfig())
	if err == nil {
		t.Fatal("expected a read error")
	}
	var out, stderr bytes.Buffer
	if code := run([]string{"-l"}, &out, &stderr); code != 2 || out.Len() != 0 ||
		!strings.Contains(stderr.String(), err.Error()) || !strings.Contains(stderr.String(), "use -t") {
		t.Fatalf("unreadable config: exit %d, stdout %q, stderr %q", code, out.String(), stderr.String())
	}
}

func TestCommandTenantMigration(t *testing.T) {
	emptyTenantSetup(t)
	if err := os.Rename(paths.TenantDir("lab"), paths.TenantDir("default")); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct{ cfg, alias string }{
		{"current: default\nstats: wrong", "default.web1"},
		{"current: default", "global.web1"},
	} {
		if err := os.WriteFile(paths.GlobalConfig(), []byte(tc.cfg), 0600); err != nil {
			t.Fatal(err)
		}
		var out, stderr bytes.Buffer
		if code := run([]string{"web1", "--", "uptime"}, &out, &stderr); code != 0 || !strings.Contains(out.String(), tc.alias) {
			t.Fatalf("exit %d, stdout %q, stderr %q", code, out.String(), stderr.String())
		}
	}
	if !config.TenantExists("global") || config.TenantExists("default") {
		t.Fatal("default was not migrated")
	}
}
