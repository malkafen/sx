package vault

import (
	"errors"
	"os"
	"strings"
	"testing"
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
