package server

import (
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func testSocketPath(t *testing.T) string {
	t.Helper()
	sock, err := SocketPath()
	if err != nil {
		t.Fatal(err)
	}
	return sock
}

func TestSocketPathLimit(t *testing.T) {
	limit := len(syscall.RawSockaddrUnix{}.Path) - 1
	base := "/" + strings.Repeat("r", limit-len("/sx/server.sock")-1)
	t.Setenv("XDG_RUNTIME_DIR", base)
	if got, want := testSocketPath(t), filepath.Join(base, "sx", "server.sock"); got != want {
		t.Fatalf("at limit: got %q, want %q", got, want)
	}
	t.Setenv("XDG_RUNTIME_DIR", base+"a")
	first := testSocketPath(t)
	if len(first) > limit {
		t.Fatalf("socket path too long: %q", first)
	}
	info, err := os.Lstat(filepath.Dir(first))
	if err != nil || !info.IsDir() || info.Mode().Perm() != 0o700 {
		t.Fatalf("socket directory: %v, %v", info, err)
	}
	t.Setenv("TMPDIR", base+"tmp")
	if got := testSocketPath(t); got != first {
		t.Fatalf("different TMPDIR changed socket: %q", got)
	}
	t.Setenv("XDG_RUNTIME_DIR", base+"b")
	if testSocketPath(t) == first {
		t.Fatal("different runtime directories share the same socket")
	}
}

func TestSocketDirRejectsUnsafePath(t *testing.T) {
	dir := t.TempDir()
	link := filepath.Join(dir, "link")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	if err := ensureSocketDir(link); err == nil {
		t.Fatal("accepted symlink")
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := ensureSocketDir(dir); err == nil {
		t.Fatal("accepted public directory")
	}
}

func TestServerLongRuntime(t *testing.T) {
	dir, err := filepath.Abs(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, strings.Repeat("r", 110)))
	sock := testSocketPath(t)
	cmd := exec.CommandContext(t.Context(), "/bin/sh", "-c", `
echo READY
read -r first
echo detach >&3
read -r second
echo "$first:$second"`)
	done := make(chan error, 1)
	go func() {
		_, err := Serve(sock, cmd)
		done <- err
	}()
	a := attach(t, sock, "")
	a.wait(t, "READY")
	io.WriteString(a.in, "one\n")
	if r := a.end(t); r.Detached != "detached" {
		t.Fatalf("detach: %+v", r)
	}
	b := attach(t, testSocketPath(t), "")
	io.WriteString(b.in, "two\n")
	b.wait(t, "one:two")
	if r := b.end(t); r.Code != 0 || r.Detached != "" {
		t.Fatalf("exit: %+v", r)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
