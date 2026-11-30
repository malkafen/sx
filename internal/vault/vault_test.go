package vault

import (
	"bytes"
	"errors"
	"os"
	"testing"

	"filippo.io/age"
)

func TestRoundTrip(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	WorkFactor = 10
	const tn = "t1"
	d := &Data{Passwords: map[string]string{"web": "s3cret"}}
	if err := Save(tn, "correct horse battery", d); err != nil {
		t.Fatal(err)
	}
	if !Exists(tn) {
		t.Fatal("not exists")
	}
	got, err := Open(tn, "correct horse battery")
	if err != nil || got.Passwords["web"] != "s3cret" {
		t.Fatalf("%+v %v", got, err)
	}
	if _, err := Open(tn, "wrong password!!"); !errors.Is(err, ErrBadPassword) {
		t.Fatalf("wrong password: %v", err)
	}
	if _, err := Open("t2", "x"); !errors.Is(err, ErrNoVault) {
		t.Fatalf("missing vault: %v", err)
	}
	raw, _ := os.ReadFile(os.Getenv("XDG_CONFIG_HOME") + "/sx/tenants/t1/vault.age")
	if len(raw) == 0 || contains(raw, "s3cret") {
		t.Fatal("vault must be encrypted")
	}
	st, _ := os.Stat(os.Getenv("XDG_CONFIG_HOME") + "/sx/tenants/t1/vault.age")
	if st.Mode().Perm() != 0o600 {
		t.Fatalf("mode %o", st.Mode().Perm())
	}
}

func TestLegacyFieldsIgnored(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	rcp, err := age.NewScryptRecipient("correct horse battery")
	if err != nil {
		t.Fatal(err)
	}
	rcp.SetWorkFactor(10)
	var buf bytes.Buffer
	w, _ := age.Encrypt(&buf, rcp)
	_, _ = w.Write([]byte(`{"version":1,"passwords":{"a":"p"},"approved":{"a":"x"},"policy":{"default":"deny"}}`))
	_ = w.Close()
	if err := os.MkdirAll(os.Getenv("XDG_CONFIG_HOME")+"/sx/tenants/old", 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(os.Getenv("XDG_CONFIG_HOME")+"/sx/tenants/old/vault.age", buf.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	d, err := Open("old", "correct horse battery")
	if err != nil || d.Passwords["a"] != "p" {
		t.Fatalf("%+v %v", d, err)
	}
	if ValidateMaster("short") == nil || ValidateMaster("long enough pw") != nil {
		t.Fatal("master length check")
	}
}

func contains(b []byte, s string) bool {
	for i := 0; i+len(s) <= len(b); i++ {
		if string(b[i:i+len(s)]) == s {
			return true
		}
	}
	return false
}
