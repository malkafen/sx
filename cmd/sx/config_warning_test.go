package main

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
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
		{"-l", "--json"},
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
