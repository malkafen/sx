package vault

import (
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/paths"
)

func TestRoundTrip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	WorkFactor = 10
	if _, err := Open("x"); !errors.Is(err, ErrNoVault) {
		t.Fatalf("missing vault: %v", err)
	}
	d := &Data{}
	d.Set("t1", "web", "s3cret")
	d.Set("t2", "web", "other")
	d.Set("t3", "gone", "x")
	d.Delete("t3", "gone")
	if err := Save("correct horse battery", d); err != nil {
		t.Fatal(err)
	}
	if !Exists() {
		t.Fatal("not exists")
	}
	got, err := Open("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if pw, _ := got.Get("t1", "web"); pw != "s3cret" {
		t.Fatalf("%+v", got)
	}
	if pw, _ := got.Get("t2", "web"); pw != "other" {
		t.Fatalf("%+v", got)
	}
	if _, ok := got.Tenants["t3"]; ok {
		t.Fatal("empty tenant kept")
	}
	if _, err := Open("wrong password!!"); !errors.Is(err, ErrBadPassword) {
		t.Fatalf("wrong password: %v", err)
	}
	p := os.Getenv("XDG_CONFIG_HOME") + "/sx/vault.age"
	raw, _ := os.ReadFile(p)
	if len(raw) == 0 || strings.Contains(string(raw), "s3cret") {
		t.Fatal("vault must be encrypted")
	}
	st, _ := os.Stat(p)
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", st.Mode().Perm())
	}
	if ValidateMaster("short") == nil || ValidateMaster("long enough pw") != nil {
		t.Fatal("master length check")
	}
}

// TestOpenCaches: a decrypted vault is reused while the file and the master
// password are unchanged, and callers cannot change it for others.
func TestOpenCaches(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	WorkFactor = 10
	d := &Data{}
	d.Set("t1", "web", "s3cret")
	if err := Save("correct horse battery", d); err != nil {
		t.Fatal(err)
	}
	opened.mu.Lock()
	opened.data, opened.decrypts = nil, 0
	opened.mu.Unlock()
	slow := func() int {
		opened.mu.Lock()
		defer opened.mu.Unlock()
		return opened.decrypts
	}

	d1, err := Open("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Open("correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if got := slow(); got != 1 {
		t.Fatalf("%d decryptions for two opens", got)
	}
	d1.Set("t1", "web", "changed")
	if d2, err := Open("correct horse battery"); err != nil {
		t.Fatal(err)
	} else if pw, _ := d2.Get("t1", "web"); pw != "s3cret" {
		t.Fatalf("a caller changed the cached vault: %q", pw)
	}
	if _, err := Open("another master"); !errors.Is(err, ErrBadPassword) {
		t.Fatalf("wrong master: %v", err)
	}

	d2 := &Data{}
	d2.Set("t1", "web", "new")
	if err := Save("correct horse battery", d2); err != nil {
		t.Fatal(err)
	}
	if d3, err := Open("correct horse battery"); err != nil {
		t.Fatal(err)
	} else if pw, _ := d3.Get("t1", "web"); pw != "new" {
		t.Fatalf("a save did not reach the cache: %q", pw)
	}
	if got := slow(); got != 1 {
		t.Fatalf("%d decryptions after a save: it did not reuse the cache", got)
	}

	// Another process changed the file: the size stays, the time moves.
	fi, err := os.Stat(paths.VaultFile())
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(paths.VaultFile(), fi.ModTime().Add(time.Minute), fi.ModTime().Add(time.Minute)); err != nil {
		t.Fatal(err)
	}
	if _, err := Open("correct horse battery"); err != nil {
		t.Fatal(err)
	}
	if got := slow(); got != 2 {
		t.Fatalf("%d decryptions after the file changed", got)
	}
}

// TestForget: after Forget the next Open decrypts again, so locking the
// vault does not leave the passwords readable in memory.
func TestForget(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	WorkFactor = 10
	d := &Data{}
	d.Set("t1", "web", "s3cret")
	if err := Save("correct horse battery", d); err != nil {
		t.Fatal(err)
	}
	opened.mu.Lock()
	opened.data, opened.decrypts = nil, 0
	opened.mu.Unlock()
	if _, err := Open("correct horse battery"); err != nil {
		t.Fatal(err)
	}
	Forget()
	opened.mu.Lock()
	locked := opened.data == nil && opened.master == ""
	opened.mu.Unlock()
	if !locked {
		t.Fatal("Forget left the vault in memory")
	}
	if _, err := Open("correct horse battery"); err != nil {
		t.Fatal(err)
	}
	opened.mu.Lock()
	got := opened.decrypts
	opened.mu.Unlock()
	if got != 2 {
		t.Fatalf("decryptions after Forget: %d, want 2", got)
	}
}

// TestForgetDuringOpen: a Forget between the start and the end of a decrypt
// must leave the cache empty; the decrypt that was in flight must not refill
// it, or the passwords would outlive the forgotten master password.
func TestForgetDuringOpen(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	WorkFactor = 10
	Forget()
	d := &Data{}
	d.Set("lab", "web", "pw")
	if err := Save("master password 1", d); err != nil {
		t.Fatal(err)
	}
	Forget() // drop what Save cached: Open must take the slow path
	afterDecrypt = Forget
	defer func() { afterDecrypt = nil }()
	if _, err := Open("master password 1"); err != nil {
		t.Fatal(err)
	}
	opened.mu.Lock()
	master, data := opened.master, opened.data
	opened.mu.Unlock()
	if master != "" || data != nil {
		t.Fatalf("cache refilled after Forget during the decrypt: master %q", master)
	}
}

// TestForgetDuringSave: a Forget while the vault is being written must not
// re-cache what was written.
func TestForgetDuringSave(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	WorkFactor = 10
	Forget()
	d := &Data{}
	d.Set("lab", "web", "pw")
	afterWrite = Forget
	defer func() { afterWrite = nil }()
	if err := Save("master password 1", d); err != nil {
		t.Fatal(err)
	}
	opened.mu.Lock()
	master, data := opened.master, opened.data
	opened.mu.Unlock()
	if master != "" || data != nil {
		t.Fatalf("cache refilled after Forget during the save: master %q", master)
	}
}
