// Package vault stores host passwords of all tenants in one file encrypted
// with age (scrypt) under a master password that is typed only into the sx TUI.
package vault

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"sort"

	"filippo.io/age"

	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

// WorkFactor is the scrypt log2(N); lowered only in tests.
var WorkFactor = 18

// MinMasterLen is the minimum master password length.
const MinMasterLen = 12

var (
	ErrBadPassword = errors.New("wrong master password")
	ErrNoVault     = errors.New("vault does not exist")
)

// Data is the decrypted vault content: tenant -> host -> password.
type Data struct {
	Version int                          `json:"version"`
	Tenants map[string]map[string]string `json:"tenants"`
}

func (d *Data) normalize() {
	d.Version = 1
	if d.Tenants == nil {
		d.Tenants = map[string]map[string]string{}
	}
	for t, m := range d.Tenants {
		if len(m) == 0 {
			delete(d.Tenants, t)
		}
	}
}

// Get returns the password of host in tenant t.
func (d *Data) Get(t, host string) (string, bool) {
	pw, ok := d.Tenants[t][host]
	return pw, ok
}

// Set stores the password of host in tenant t.
func (d *Data) Set(t, host, pw string) {
	if d.Tenants == nil {
		d.Tenants = map[string]map[string]string{}
	}
	if d.Tenants[t] == nil {
		d.Tenants[t] = map[string]string{}
	}
	d.Tenants[t][host] = pw
}

// Delete removes the password of host in tenant t.
func (d *Data) Delete(t, host string) { delete(d.Tenants[t], host) }

// ValidateMaster checks a new master password.
func ValidateMaster(pw string) error {
	if len([]rune(pw)) < MinMasterLen {
		return fmt.Errorf("master password too short: at least %d characters", MinMasterLen)
	}
	return nil
}

// PasswordNames returns host names of tenant t with stored passwords.
func (d *Data) PasswordNames(t string) []string {
	var out []string
	for k := range d.Tenants[t] {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}

// Exists reports whether the vault has been created.
func Exists() bool {
	_, err := os.Stat(paths.VaultFile())
	return err == nil
}

// Open decrypts the vault.
func Open(master string) (*Data, error) {
	b, err := os.ReadFile(paths.VaultFile())
	if os.IsNotExist(err) {
		return nil, ErrNoVault
	}
	if err != nil {
		return nil, err
	}
	id, err := age.NewScryptIdentity(master)
	if err != nil {
		return nil, err
	}
	r, err := age.Decrypt(bytes.NewReader(b), id)
	if err != nil {
		var nm *age.NoIdentityMatchError
		if errors.As(err, &nm) {
			return nil, ErrBadPassword
		}
		return nil, fmt.Errorf("decrypt vault: %w", err)
	}
	plain, err := io.ReadAll(r)
	if err != nil {
		return nil, ErrBadPassword
	}
	var d Data
	if err := json.Unmarshal(plain, &d); err != nil {
		return nil, fmt.Errorf("vault content: %w", err)
	}
	d.normalize()
	return &d, nil
}

// Save encrypts and atomically writes the vault.
func Save(master string, d *Data) error {
	d.normalize()
	rcp, err := age.NewScryptRecipient(master)
	if err != nil {
		return err
	}
	rcp.SetWorkFactor(WorkFactor)
	plain, err := json.Marshal(d)
	if err != nil {
		return err
	}
	var buf bytes.Buffer
	w, err := age.Encrypt(&buf, rcp)
	if err != nil {
		return err
	}
	if _, err := w.Write(plain); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	return fsutil.WriteAtomic(paths.VaultFile(), buf.Bytes(), 0o600)
}
