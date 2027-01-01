package server

import (
	"crypto/sha256"
	"fmt"
	"os"
	"path/filepath"
	"syscall"

	"github.com/malkafen/sx/internal/paths"
)

// SocketPath returns the server address and prepares a private fallback directory
// when the runtime path and terminating NUL do not fit in sun_path.
func SocketPath() (string, error) {
	sock := filepath.Join(paths.RuntimeDir(), "server.sock")
	if len(sock) < len(syscall.RawSockaddrUnix{}.Path) {
		return sock, nil
	}
	dir := fmt.Sprintf("/tmp/sx-server-%d", os.Geteuid())
	if err := ensureSocketDir(dir); err != nil {
		return "", err
	}
	return filepath.Join(dir, fmt.Sprintf("%x.sock", sha256.Sum256([]byte(sock)))), nil
}

// A predictable name in /tmp may already belong to someone else. Check it
// before dialing, including on the client that never starts a server.
func ensureSocketDir(dir string) error {
	if err := os.Mkdir(dir, 0o700); err != nil && !os.IsExist(err) {
		return err
	}
	info, err := os.Lstat(dir)
	if err != nil {
		return err
	}
	if !info.IsDir() || info.Mode().Perm() != 0o700 || int(info.Sys().(*syscall.Stat_t).Uid) != os.Geteuid() {
		return fmt.Errorf("unsafe socket directory %s", dir)
	}
	return nil
}
