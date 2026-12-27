package sshconfig

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func refreshInventory(t testing.TB, n int) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := paths.HostsFile("lab")
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	var data strings.Builder
	data.WriteString("hosts:\n")
	for i := 0; i < n; i++ {
		fmt.Fprintf(&data, "  - {name: web%05d, host: web%05d.example.com, user: user, groups: [web]}\n", i, i)
	}
	if err := os.WriteFile(path, []byte(data.String()), 0600); err != nil {
		t.Fatal(err)
	}
}

func listInventory(t testing.TB, n int) {
	t.Helper()
	f, err := SyncTenant(t.Context(), "lab")
	if err != nil || len(f.Hosts) != n {
		t.Fatalf("sync: %v", err)
	}
}

func aliasVersions(t testing.TB) (current, stale []byte) {
	t.Helper()
	current, err := os.ReadFile(paths.GeneratedSSHConfig())
	if err != nil {
		t.Fatal(err)
	}
	stale = bytes.Replace(current, []byte("web00000.example.com"), []byte("web12345.example.com"), 1)
	if bytes.Equal(stale, current) || len(stale) != len(current) {
		t.Fatal("expected one changed address of the same length")
	}
	return current, stale
}

func writeAliases(t testing.TB, data []byte) {
	t.Helper()
	if err := os.WriteFile(paths.GeneratedSSHConfig(), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestRefreshReusesValidatedInventory(t *testing.T) {
	refreshInventory(t, 100)
	listInventory(t, 100)
	current, old := aliasVersions(t)
	allocs := func(data []byte) float64 {
		return testing.AllocsPerRun(3, func() {
			writeAliases(t, data)
			listInventory(t, 100)
		})
	}
	fresh, stale := allocs(current), allocs(old)
	// Re-reading and rendering should cost much less than parsing the YAML twice.
	if stale > 1.5*fresh {
		t.Errorf("stale %.0f allocations, fresh %.0f", stale, fresh)
	}
	if got, err := os.ReadFile(paths.GeneratedSSHConfig()); err != nil || !bytes.Equal(got, current) {
		t.Errorf("aliases not refreshed: %v", err)
	}
}

func BenchmarkSyncTenant(b *testing.B) {
	for _, n := range []int{1000, 10000} {
		for _, stale := range []bool{false, true} {
			b.Run(fmt.Sprintf("hosts=%d/stale=%t", n, stale), func(b *testing.B) {
				benchmarkSyncTenant(b, n, stale)
			})
		}
	}
}

func benchmarkSyncTenant(b *testing.B, n int, stale bool) {
	refreshInventory(b, n)
	listInventory(b, n)
	_, old := aliasVersions(b)
	b.ReportAllocs()
	for b.Loop() {
		if stale {
			b.StopTimer()
			writeAliases(b, old)
			b.StartTimer()
		}
		listInventory(b, n)
	}
}
