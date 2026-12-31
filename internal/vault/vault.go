// Package vault stores host passwords of all tenants in one file encrypted
// with age (scrypt) under one master password: typed in the TUI or on the terminal,
// or taken from SX_MASTER without one.
package vault

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"path/filepath"
	"runtime/debug"
	"sort"
	"sync"
	"time"

	"filippo.io/age"
	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

// WorkFactor is the scrypt log2(N); lowered only in tests.
var WorkFactor = 18

var scryptWait = 2 * time.Minute

// MinMasterLen is the minimum master password length.
const MinMasterLen = 12

var (
	ErrBadPassword = errors.New("wrong master password")
	ErrNoVault     = errors.New("vault does not exist")
)

// Data is the decrypted vault content: tenant -> host -> password.
type Data struct {
	Bindings map[string]string            `json:"bindings,omitempty"`
	Version  int                          `json:"version"`
	Tenants  map[string]map[string]string `json:"tenants"`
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
	delete(d.Bindings, t+"/"+host)
}

// Delete removes the password of host in tenant t.
func (d *Data) Delete(t, host string) {
	delete(d.Tenants[t], host)
	delete(d.Bindings, t+"/"+host)
}

// Bind records the login address a password belongs to.
func (d *Data) Bind(t, host, addr string) {
	if d.Bindings == nil {
		d.Bindings = make(map[string]string)
	}
	d.Bindings[t+"/"+host] = addr
}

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

// opened is the last vault decrypted: scrypt costs about half a second of
// CPU and 256 MiB of memory per call, and the master password is kept for
// the life of the TUI, so every connection would pay it again.
var opened struct {
	mu     sync.Mutex
	gen    uint64 // bumped by Forget, see cache
	master string
	// file, mod and size tell the file the data came from: a save by
	// another sx process replaces the file, and within the resolution of
	// the file times the new one may have the same time and size
	file     os.FileInfo
	mod      time.Time
	size     int64
	data     *Data
	decrypts int // tests count the slow path here
}

func (d *Data) clone() *Data {
	c := &Data{Bindings: maps.Clone(d.Bindings), Version: d.Version, Tenants: make(map[string]map[string]string, len(d.Tenants))}
	for t, m := range d.Tenants {
		cm := make(map[string]string, len(m))
		for h, pw := range m {
			cm[h] = pw
		}
		c.Tenants[t] = cm
	}
	return c
}

// Forget drops the decrypted vault: the next Open decrypts again. sx calls
// it when the master password is forgotten, so that locking the vault does
// not leave the passwords in memory.
func Forget() {
	opened.mu.Lock()
	opened.gen++
	opened.master, opened.file, opened.mod, opened.size, opened.data = "", nil, time.Time{}, 0, nil
	opened.mu.Unlock()
}

// The test seams run between the slow work and the cache update, so that a
// test can put a Forget in the window where a stale write would refill the
// cache.
var (
	afterDecrypt func()
	afterWrite   func()
)

// cache stores d for later Opens unless Forget ran since gen was read: a
// decrypt or a save that started before the lock must not outlive it.
func cache(gen uint64, master string, fi os.FileInfo, d *Data) {
	opened.mu.Lock()
	if opened.gen == gen {
		opened.master, opened.file, opened.mod, opened.size, opened.data = master, fi, fi.ModTime(), fi.Size(), d.clone()
	}
	opened.mu.Unlock()
}

func cachedVault(master string, fi os.FileInfo) (*Data, uint64) {
	opened.mu.Lock()
	gen := opened.gen
	if c := opened.data; c != nil && opened.master == master && os.SameFile(opened.file, fi) &&
		opened.mod.Equal(fi.ModTime()) && opened.size == fi.Size() {
		d := c.clone()
		opened.mu.Unlock()
		return d, gen
	}
	opened.mu.Unlock()
	return nil, gen
}

// Open decrypts the vault. The decrypted vault is kept for as long as the
// file and the master password are unchanged; callers get their own copy.
func Open(master string) (*Data, error) {
	return OpenContext(context.Background(), master)
}

// OpenContext is like Open but stops waiting for the lock or scrypt on cancellation.
func OpenContext(ctx context.Context, master string) (*Data, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	fi, err := os.Stat(paths.VaultFile())
	if os.IsNotExist(err) {
		return nil, ErrNoVault
	}
	if err != nil {
		return nil, err
	}
	d, gen := cachedVault(master, fi)
	if d != nil {
		return d, nil
	}
	d, err = decrypt(ctx, master)
	if err != nil {
		return nil, err
	}
	if afterDecrypt != nil {
		afterDecrypt()
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	cache(gen, master, fi, d)
	opened.mu.Lock()
	opened.decrypts++
	opened.mu.Unlock()
	return d, nil
}

// Keep the lock file in place. Removing it would let a new opener lock a
// different inode while waiters still use the old one.
func withScrypt[T any](ctx context.Context, derive func() (T, error)) (T, error) {
	var zero T
	dir := paths.RuntimeDir()
	if err := fsutil.EnsureDir(dir); err != nil {
		return zero, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "scrypt.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return zero, err
	}
	defer f.Close()
	if err := waitScryptLock(ctx, f); err != nil {
		return zero, err
	}
	// Return scrypt's 256 MiB workspace before another process allocates its own.
	if ctx.Done() == nil {
		defer debug.FreeOSMemory()
		return derive()
	}
	// Only the derivation is uninterruptible. Keep lock ownership here so
	// a canceled command can release it and exit without waiting for scrypt.
	var result T
	var deriveErr error
	done := make(chan struct{})
	go func() {
		defer close(done)
		if ctx.Err() == nil {
			result, deriveErr = derive()
			debug.FreeOSMemory()
		}
	}()
	select {
	case <-ctx.Done():
		return zero, ctx.Err()
	case <-done:
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		return result, deriveErr
	}
}

func waitScryptLock(ctx context.Context, f *os.File) error {
	deadline := time.Now().Add(scryptWait)
	for {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
		if err == nil {
			return nil
		}
		if err != unix.EWOULDBLOCK && err != unix.EINTR {
			return err
		}
		left := time.Until(deadline)
		if left <= 0 {
			return errors.New("vault busy: timed out waiting for scrypt")
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(min(left, 25*time.Millisecond)):
		}
	}
}

func decrypt(ctx context.Context, master string) (*Data, error) {
	b, err := os.ReadFile(paths.VaultFile())
	if os.IsNotExist(err) {
		return nil, ErrNoVault
	}
	if err != nil {
		return nil, err
	}
	r, err := withScrypt(ctx, func() (io.Reader, error) {
		id, err := age.NewScryptIdentity(master)
		if err != nil {
			return nil, err
		}
		return age.Decrypt(bytes.NewReader(b), id)
	})
	if err != nil {
		var nm *age.NoIdentityMatchError
		if errors.As(err, &nm) {
			return nil, ErrBadPassword
		}
		return nil, fmt.Errorf("decrypt vault: %w", err)
	}
	// the header is authenticated with the master password: past it, an
	// error is a damaged file, not a wrong password
	plain, err := io.ReadAll(r)
	if err != nil {
		return nil, fmt.Errorf("decrypt vault: %w", err)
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
	opened.mu.Lock()
	gen := opened.gen
	opened.mu.Unlock()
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
	w, err := withScrypt(context.Background(), func() (io.WriteCloser, error) {
		return age.Encrypt(&buf, rcp)
	})
	if err != nil {
		return err
	}
	if _, err := w.Write(plain); err != nil {
		return err
	}
	if err := w.Close(); err != nil {
		return err
	}
	if err := fsutil.WriteAtomic(paths.VaultFile(), buf.Bytes(), 0o600); err != nil {
		return err
	}
	if fi, err := os.Stat(paths.VaultFile()); err == nil {
		if afterWrite != nil {
			afterWrite()
		}
		cache(gen, master, fi, d)
	}
	return nil
}
