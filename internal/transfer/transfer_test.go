package transfer

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/pkg/sftp"
)

func testClient(t *testing.T) (*sftp.Client, net.Conn) {
	t.Helper()
	local, remote := net.Pipe()
	server, err := sftp.NewServer(remote)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer server.Close()
		server.Serve()
	}()
	client, err := sftp.NewClientPipe(local, local)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		client.Close()
		<-done
	})
	return client, local
}

func testFile(t *testing.T, upload bool) File {
	t.Helper()
	dir := t.TempDir()
	f := File{Source: filepath.Join(dir, "source file"), Target: filepath.Join(dir, "destination"), Upload: upload}
	put(t, f.Source, strings.Repeat("new\x00", 40000))
	put(t, f.Target, "old")
	return f
}

func put(t *testing.T, name, data string) {
	t.Helper()
	if err := os.WriteFile(name, []byte(data), 0o640); err != nil {
		t.Fatal(err)
	}
}

func read(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func bothDirections(t *testing.T, fn func(*testing.T, File)) {
	t.Helper()
	for _, direction := range []string{"upload", "download"} {
		t.Run(direction, func(t *testing.T) {
			fn(t, testFile(t, direction == "upload"))
		})
	}
}

func TestReplace(t *testing.T) {
	bothDirections(t, func(t *testing.T, f File) {
		c, _ := testClient(t)
		f.Verify, f.Backup = true, true
		src := read(t, f.Source)
		if err := os.Chmod(f.Target, 0o600); err != nil {
			t.Fatal(err)
		}
		var r Result
		var last int64
		f.Progress = func(n, total int64) error {
			if total != int64(len(src)) || n <= last || read(t, f.Target) != "old" {
				t.Errorf("progress %d/%d, previous %d", n, total, last)
			}
			last = n
			return nil
		}
		if err := f.Copy(t.Context(), c, &r); err != nil {
			t.Fatal(r, err)
		}
		if !r.Verified || !r.Committed || r.Bytes != int64(len(src)) || last != r.Bytes {
			t.Errorf("result %+v, progress %d", r, last)
		}
		if r.SHA256 != fmt.Sprintf("%x", sha256.Sum256([]byte(src))) || read(t, r.Target) != src || read(t, r.Backup) != "old" {
			t.Errorf("wrong content or digest: %+v", r)
		}
		checkMode(t, r.Target, 0o600)
	})
}

func checkMode(t *testing.T, name string, mode os.FileMode) {
	t.Helper()
	st, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	if st.Mode().Perm() != mode {
		t.Errorf("mode %v, want %v", st.Mode().Perm(), mode)
	}
}

func TestCreateInDirectory(t *testing.T) {
	bothDirections(t, func(t *testing.T, f File) {
		c, _ := testClient(t)
		f.Target = t.TempDir() + "/"
		f.Preserve, f.Verify, f.NoClobber = true, true, true
		put(t, f.Source, "")
		stamp := time.Unix(1700000000, 0)
		if err := os.Chtimes(f.Source, stamp, stamp); err != nil {
			t.Fatal(err)
		}
		var r Result
		if err := f.Copy(t.Context(), c, &r); err != nil {
			t.Fatal(r, err)
		}
		if !r.Committed || r.Target != f.Target+"source file" || r.Temporary != "" || !r.Verified || r.Bytes != 0 {
			t.Fatalf("unexpected result %+v", r)
		}
		checkMode(t, r.Target, 0o640)
		if info, err := os.Stat(r.Target); err != nil || !info.ModTime().Equal(stamp) {
			t.Errorf("info %v, error %v", info, err)
		}
	})
}

func TestConcurrentCreator(t *testing.T) {
	bothDirections(t, func(t *testing.T, f File) {
		c, _ := testClient(t)
		for _, backup := range []bool{false, true} {
			f.Backup, f.NoClobber = backup, !backup
			f.Target = filepath.Join(t.TempDir(), "new")
			f.Progress = func(n, total int64) error {
				if n == total {
					put(t, f.Target, "concurrent")
				}
				return nil
			}
			var r Result
			err := f.Copy(t.Context(), c, &r)
			if err == nil || r.Stage != "commit" || r.Committed || r.Temporary != "" || read(t, f.Target) != "concurrent" {
				t.Errorf("unsafe overwrite, backup=%t, %+v: %v", backup, r, err)
			}
		}
	})
}

func TestCorruption(t *testing.T) {
	bothDirections(t, func(t *testing.T, f File) {
		c, _ := testClient(t)
		f.Verify, f.Backup = true, true
		var r Result
		f.Progress = func(n, total int64) error {
			if n == total {
				put(t, r.Temporary, strings.Repeat("!", int(total)))
			}
			return nil
		}
		err := f.Copy(t.Context(), c, &r)
		if err == nil || r.Stage != "verify" || !strings.Contains(err.Error(), "SHA-256") {
			t.Fatal(r, err)
		}
		assertIntact(t, f, r)
	})
}

func TestDisconnect(t *testing.T) {
	bothDirections(t, func(t *testing.T, f File) {
		c, conn := testClient(t)
		f.Backup, f.Verify = true, true
		f.Progress = func(n, total int64) error {
			return conn.Close()
		}
		var r Result
		err := f.Copy(t.Context(), c, &r)
		if err == nil || r.Bytes == 0 || r.Committed || r.Backup != "" || read(t, f.Target) != "old" {
			t.Fatal(r, err)
		}
	})
}

func TestCancelBeforeCommit(t *testing.T) {
	bothDirections(t, func(t *testing.T, f File) {
		c, _ := testClient(t)
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		f.Backup = true
		f.Progress = func(n, total int64) error {
			if n == total {
				cancel()
			}
			return nil
		}
		var r Result
		if err := f.Copy(ctx, c, &r); !errors.Is(err, context.Canceled) {
			t.Fatal(r, err)
		}
		assertIntact(t, f, r)
	})
}

func assertIntact(t *testing.T, f File, r Result) {
	t.Helper()
	if r.Committed || r.Backup != "" || r.Temporary != "" || read(t, f.Target) != "old" {
		t.Fatalf("original not preserved or leftovers: %+v", r)
	}
	entries, err := os.ReadDir(filepath.Dir(f.Target))
	if err != nil || len(entries) != 2 {
		t.Errorf("unexpected directory: %v %v", entries, err)
	}
}

func TestRejectSymlink(t *testing.T) {
	bothDirections(t, func(t *testing.T, f File) {
		c, _ := testClient(t)
		original := f.Target
		f.Target += ".link"
		if err := os.Symlink(original, f.Target); err != nil {
			t.Fatal(err)
		}
		var r Result
		if err := f.Copy(t.Context(), c, &r); err == nil || r.Stage != "destination" || read(t, original) != "old" {
			t.Fatal(r, err)
		}
	})
}

func TestBackupFailure(t *testing.T) {
	bothDirections(t, func(t *testing.T, f File) {
		c, _ := testClient(t)
		// The original fits NAME_MAX but the unique backup name does not.
		target := filepath.Join(filepath.Dir(f.Target), strings.Repeat("x", 240))
		if err := os.Rename(f.Target, target); err != nil {
			t.Fatal(err)
		}
		f.Target, f.Backup = target, true
		var r Result
		if err := f.Copy(t.Context(), c, &r); err == nil || r.Stage != "backup" {
			t.Fatal(r, err)
		}
		assertIntact(t, f, r)
	})
}
