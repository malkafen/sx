package vault

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"testing/synctest"
	"time"

	"filippo.io/age"
	"golang.org/x/sys/unix"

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

// fresh points the vault at an empty config directory with an empty cache:
// the cache is process-wide and does not know the path.
func fresh(t *testing.T) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	WorkFactor = 10
	Forget()
	t.Cleanup(Forget)
}

func decrypts() int {
	opened.mu.Lock()
	defer opened.mu.Unlock()
	return opened.decrypts
}

func TestDataMethods(t *testing.T) {
	var d Data
	if _, ok := d.Get("lab", "web"); ok {
		t.Fatal("Get on empty data")
	}
	d.Delete("lab", "web")
	if d.PasswordNames("lab") != nil {
		t.Fatal("PasswordNames on empty data")
	}
	d.Set("lab", "web2", "b")
	d.Set("lab", "db1", "a")
	d.Set("lab", "web1", "c")
	d.Set("prod", "web1", "p")
	d.Set("lab", "web1", "c2")
	if got := strings.Join(d.PasswordNames("lab"), " "); got != "db1 web1 web2" {
		t.Fatalf("PasswordNames = %q, want sorted", got)
	}
	if pw, ok := d.Get("lab", "web1"); !ok || pw != "c2" {
		t.Fatalf("Get after a second Set: %q %v", pw, ok)
	}
	if pw, _ := d.Get("prod", "web1"); pw != "p" {
		t.Fatal("tenants share passwords")
	}
	d.Delete("lab", "web1")
	if _, ok := d.Get("lab", "web1"); ok {
		t.Fatal("Delete kept the password")
	}
	if _, ok := d.Get("prod", "web1"); !ok {
		t.Fatal("Delete removed another tenant's password")
	}
}

func TestValidateMaster(t *testing.T) {
	for pw, ok := range map[string]bool{
		"":                             false,
		"short":                        false,
		"eleven char":                  false,
		"twelve chars":                 true,
		strings.Repeat("я", 11):        false, // 22 bytes, 11 characters
		strings.Repeat("я", 12):        true,
		"correct horse battery staple": true,
	} {
		if err := ValidateMaster(pw); (err == nil) != ok {
			t.Errorf("ValidateMaster(%q) = %v", pw, err)
		}
	}
}

// TestSaveFormat: the file is age with one scrypt stanza at WorkFactor and
// the content is versioned JSON without empty tenants.
func TestSaveFormat(t *testing.T) {
	fresh(t)
	WorkFactor = 11
	defer func() { WorkFactor = 10 }()
	d := &Data{Tenants: map[string]map[string]string{"empty": {}}}
	d.Set("lab", "web", "pw")
	if err := Save("correct horse battery", d); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(paths.VaultFile())
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(raw), "\n")
	if lines[0] != "age-encryption.org/v1" {
		t.Fatalf("not an age file: %q", lines[0])
	}
	if f := strings.Fields(lines[1]); len(f) != 4 || f[0] != "->" || f[1] != "scrypt" || f[3] != "11" {
		t.Fatalf("stanza %q: want scrypt at work factor 11", lines[1])
	}
	if !strings.HasPrefix(lines[3], "---") {
		t.Fatalf("more than one recipient: %q", lines[3])
	}
	Forget()
	got, err := Open("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if got.Version != 1 || len(got.Tenants) != 1 || got.Tenants["lab"]["web"] != "pw" {
		t.Fatalf("content %+v", got)
	}
}

func TestOpenErrors(t *testing.T) {
	const master = "correct horse battery"
	write := func(t *testing.T, b []byte) {
		t.Helper()
		if err := os.MkdirAll(paths.ConfigRoot(), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(paths.VaultFile(), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	encrypt := func(t *testing.T, plain string) []byte {
		t.Helper()
		r, err := age.NewScryptRecipient(master)
		if err != nil {
			t.Fatal(err)
		}
		r.SetWorkFactor(10)
		var buf bytes.Buffer
		w, err := age.Encrypt(&buf, r)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, plain); err != nil {
			t.Fatal(err)
		}
		if err := w.Close(); err != nil {
			t.Fatal(err)
		}
		return buf.Bytes()
	}

	t.Run("not age", func(t *testing.T) {
		fresh(t)
		write(t, []byte("tenants: {}\n"))
		if _, err := Open(master); err == nil || errors.Is(err, ErrBadPassword) || errors.Is(err, ErrNoVault) {
			t.Fatalf("got %v, want a decrypt error", err)
		}
	})
	t.Run("not json", func(t *testing.T) {
		fresh(t)
		write(t, encrypt(t, "tenants: {}"))
		if _, err := Open(master); err == nil || !strings.Contains(err.Error(), "vault content") {
			t.Fatalf("got %v, want a content error", err)
		}
	})
	t.Run("truncated", func(t *testing.T) {
		fresh(t)
		b := encrypt(t, `{"version":1,"tenants":{"lab":{"web":"pw"}}}`)
		write(t, b[:len(b)-10])
		if _, err := Open(master); err == nil || errors.Is(err, ErrBadPassword) {
			t.Fatalf("got %v, want a decrypt error: the master password is right", err)
		}
	})
	t.Run("empty json", func(t *testing.T) {
		fresh(t)
		write(t, encrypt(t, `{}`))
		d, err := Open(master)
		if err != nil || d.Version != 1 || d.Tenants == nil {
			t.Fatalf("%+v %v", d, err)
		}
		d.Set("lab", "web", "pw") // Tenants is ready to use
	})
	t.Run("unreadable config", func(t *testing.T) {
		fresh(t)
		file := filepath.Join(t.TempDir(), "file")
		if err := os.WriteFile(file, nil, 0o600); err != nil {
			t.Fatal(err)
		}
		t.Setenv("XDG_CONFIG_HOME", file)
		if _, err := Open(master); err == nil || errors.Is(err, ErrNoVault) {
			t.Fatalf("got %v, want the stat error", err)
		}
		if Exists() {
			t.Fatal("Exists under a file")
		}
		if err := Save(master, &Data{}); err == nil {
			t.Fatal("Save under a file")
		}
	})
}

// TestFailedOpenNotCached: a wrong master password is not remembered as a
// result, and does not drop the cache of the right one.
func TestFailedOpenNotCached(t *testing.T) {
	fresh(t)
	d := &Data{}
	d.Set("lab", "web", "pw")
	if err := Save("correct horse battery", d); err != nil {
		t.Fatal(err)
	}
	before := decrypts()
	for range 2 {
		if _, err := Open("wrong master password"); !errors.Is(err, ErrBadPassword) {
			t.Fatalf("wrong master: %v", err)
		}
	}
	if got, err := Open("correct horse battery"); err != nil || got.Tenants["lab"]["web"] != "pw" {
		t.Fatalf("%+v %v", got, err)
	}
	if n := decrypts() - before; n != 0 {
		t.Fatalf("%d decryptions: a wrong master dropped the cache", n)
	}
}

// TestSaveCopies: the cache keeps its own copy of what was saved, so that
// a caller changing its data after Save does not change the vault.
func TestSaveCopies(t *testing.T) {
	fresh(t)
	d := &Data{}
	d.Set("lab", "web", "saved")
	if err := Save("correct horse battery", d); err != nil {
		t.Fatal(err)
	}
	d.Set("lab", "web", "changed")
	d.Set("lab", "db", "added")
	got, err := Open("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if got.Tenants["lab"]["web"] != "saved" || len(got.Tenants["lab"]) != 1 {
		t.Fatalf("the cache follows the caller's data: %+v", got.Tenants)
	}
}

// TestOpenSeesReplacedFile: another sx process saving the vault replaces
// the file; the cache must not hide that, even when the new file has the
// same size and modification time.
func TestOpenSeesReplacedFile(t *testing.T) {
	fresh(t)
	d := &Data{}
	d.Set("lab", "web", "old-pw")
	if err := Save("correct horse battery", d); err != nil {
		t.Fatal(err)
	}
	if _, err := Open("correct horse battery"); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(paths.VaultFile())
	if err != nil {
		t.Fatal(err)
	}

	// the other process saves with the same master password; this one
	// keeps its cache of the old file
	opened.mu.Lock()
	master, mod, size, data, file := opened.master, opened.mod, opened.size, opened.data, opened.file
	opened.mu.Unlock()
	d.Set("lab", "web", "new-pw")
	if err := Save("correct horse battery", d); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(paths.VaultFile(), fi.ModTime(), fi.ModTime()); err != nil {
		t.Fatal(err)
	}
	opened.mu.Lock()
	opened.master, opened.mod, opened.size, opened.data, opened.file = master, mod, size, data, file
	opened.mu.Unlock()
	if fi2, _ := os.Stat(paths.VaultFile()); fi2.Size() != fi.Size() || !fi2.ModTime().Equal(fi.ModTime()) {
		t.Fatal("test setup: the new file differs in size or time")
	}

	got, err := Open("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	if pw := got.Tenants["lab"]["web"]; pw != "new-pw" {
		t.Fatalf("Open returned the replaced vault: %q", pw)
	}
}

// TestOpenConcurrent: concurrent Opens each get their own copy (run with
// -race).
func TestOpenConcurrent(t *testing.T) {
	fresh(t)
	d := &Data{}
	d.Set("lab", "web", "pw")
	if err := Save("correct horse battery", d); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			got, err := Open("correct horse battery")
			if err != nil {
				t.Error(err)
				return
			}
			if pw := got.Tenants["lab"]["web"]; pw != "pw" {
				t.Errorf("got %q", pw)
			}
			got.Set("lab", "web", fmt.Sprint(i))
		}()
	}
	wg.Wait()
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

func TestScryptLock(t *testing.T) {
	fresh(t)
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	const master = "correct horse battery"
	if err := Save(master, &Data{}); err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(filepath.Join(paths.RuntimeDir(), "scrypt.lock"), os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
		t.Fatal(err)
	}
	old := scryptWait
	scryptWait = 80 * time.Millisecond
	defer func() { scryptWait = old }()
	if _, err := Open(master); err != nil {
		t.Fatalf("cache hit waited for scrypt: %v", err)
	}
	for op, fn := range map[string]func() error{
		"open": func() error { _, err := Open(master); return err },
		"save": func() error { return Save(master, &Data{}) },
	} {
		Forget()
		start := time.Now()
		err := fn()
		if elapsed := time.Since(start); err == nil || !strings.Contains(err.Error(), "vault busy") || elapsed < scryptWait || elapsed > time.Second {
			t.Errorf("%s: expected bounded wait, got %v after %s", op, err, elapsed)
		}
	}
	if err := unix.Flock(int(f.Fd()), unix.LOCK_UN); err != nil {
		t.Fatal(err)
	}
	if _, err := Open("wrong password"); !errors.Is(err, ErrBadPassword) {
		t.Fatal(err)
	}
	if _, err := Open(master); err != nil {
		t.Fatal(err)
	}
}

func TestCancelScrypt(t *testing.T) {
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		release := make(chan struct{})
		defer close(release)
		_, err := withScrypt(ctx, func() (int, error) {
			cancel()
			<-release
			return 1, nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled derivation: %v", err)
		}
		f, err := os.Open(filepath.Join(paths.RuntimeDir(), "scrypt.lock"))
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		if err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB); err != nil {
			t.Fatalf("lock still held: %v", err)
		}

		ctx, cancel = context.WithCancel(t.Context())
		defer cancel()
		go func() {
			synctest.Wait()
			cancel()
		}()
		_, err = withScrypt(ctx, func() (int, error) {
			t.Error("derivation started after cancellation")
			return 1, nil
		})
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("canceled lock wait: %v", err)
		}
	})
}
