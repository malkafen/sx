package scripts

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBrewFormula(t *testing.T) {
	platforms := []string{"darwin_arm64", "darwin_amd64", "linux_arm64", "linux_amd64"}
	sums := filepath.Join(t.TempDir(), "checksums.txt")
	generate := func() ([]byte, error) {
		return exec.Command("sh", "brew-formula.sh", "1.2.3", sums).Output()
	}
	var lines []string
	for i, p := range platforms {
		lines = append(lines, fmt.Sprintf("%064x  sx_%s.tar.gz\n", i+1, p))
	}
	write := func(contents string) {
		t.Helper()
		if err := os.WriteFile(sums, []byte(contents), 0600); err != nil {
			t.Fatal(err)
		}
	}
	reject := func(t *testing.T) {
		t.Helper()
		if out, err := generate(); err == nil || len(out) != 0 {
			t.Fatalf("incomplete manifest produced %d bytes, error %v", len(out), err)
		}
	}
	t.Run("absent", reject)
	write("")
	t.Run("empty", reject)
	for i, p := range platforms {
		write(strings.Join(lines[:i], "") + strings.Join(lines[i+1:], ""))
		t.Run("missing "+p, reject)
	}
	write(strings.Join(lines, ""))
	out, err := generate()
	if err != nil {
		t.Fatal(err)
	}
	for i, p := range platforms {
		want := fmt.Sprintf("sx_%s.tar.gz\"\n      sha256 \"%064x\"", p, i+1)
		if !strings.Contains(string(out), want) {
			t.Errorf("wrong or missing checksum for %s", p)
		}
	}
}
