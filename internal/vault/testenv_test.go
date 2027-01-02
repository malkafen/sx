package vault

import (
	"os"
	"path/filepath"
	"testing"
)

func vaultTempDir(t *testing.T) string {
	t.Helper()
	dir, err := filepath.Abs(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return dir
}

func fresh(t *testing.T) {
	t.Helper()
	factor := WorkFactor
	t.Cleanup(func() { WorkFactor = factor })
	t.Setenv("XDG_CONFIG_HOME", vaultTempDir(t))
	t.Setenv("XDG_RUNTIME_DIR", vaultTempDir(t))
	WorkFactor = 10
	Forget()
	t.Cleanup(Forget)
}

func TestVaultRelativeTempDir(t *testing.T) {
	home := vaultTempDir(t)
	t.Chdir(vaultTempDir(t))
	t.Setenv("HOME", home)
	t.Setenv("XDG_CONFIG_HOME", "")
	t.Setenv("XDG_CACHE_HOME", "")
	t.Setenv("XDG_RUNTIME_DIR", "")
	t.Setenv("TMPDIR", ".")
	t.Run("save", TestSaveCopies)
	files, err := os.ReadDir(home)
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 0 {
		t.Fatalf("vault test wrote to HOME: %v", files)
	}
}
