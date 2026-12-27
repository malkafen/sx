package sshconfig

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"testing"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

func TestSnapshotIncludeChange(t *testing.T) {
	f := &config.HostsFile{Hosts: []config.Host{{Name: "web", Host: "192.0.2.1"}}}
	for _, mode := range []string{"saved", "explicit", "user"} {
		t.Run(mode, func(t *testing.T) {
			testHome(t)
			finish := replaceAfterOpen(t)
			var path string
			var remove func()
			var err error
			switch mode {
			case "saved":
				path, remove, err = Snapshot("lab", f, "lab.web")
			case "explicit":
				path, remove, err = ExplicitConfig(context.Background(), []string{"db.example.com"})
			case "user":
				path, remove, err = ExplicitUserConfig(context.Background(), []string{"db.example.com"})
			}
			if err != nil {
				t.Fatal(err)
			}
			if remove == nil {
				t.Fatal("no snapshot")
			}
			defer remove()
			if err := finish(); err != nil {
				t.Fatal(err)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			aliases := filepath.Join(filepath.Dir(path), "aliases")
			if !strings.Contains(string(data), aliases) || !strings.Contains(string(data), "ConnectTimeout 33") {
				t.Fatal("snapshot lost the checked Include or user options")
			}
		})
	}
}

// Replace the path while the reader still has the original file open.
func replaceAfterOpen(t *testing.T) func() error {
	t.Helper()
	path := paths.UserSSHConfig()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := syscall.Mkfifo(path, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path+".new", []byte("Host *\n  ConnectTimeout 44\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	original := IncludeLine() + "\nHost *\n  ConnectTimeout 33\n"
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	var err error
	go func() {
		defer close(done)
		err = sendOriginal(ctx, path, original)
	}()
	finish := func() error {
		cancel()
		<-done
		return err
	}
	t.Cleanup(func() { finish() })
	return finish
}

func sendOriginal(ctx context.Context, path, original string) error {
	for ctx.Err() == nil {
		w, err := os.OpenFile(path, os.O_WRONLY|syscall.O_NONBLOCK, 0)
		if errors.Is(err, syscall.ENXIO) {
			runtime.Gosched()
			continue
		}
		if err != nil {
			return err
		}
		if err = os.Rename(path+".new", path); err == nil {
			_, err = w.WriteString(original)
		}
		if closeErr := w.Close(); err == nil {
			return closeErr
		}
		return err
	}
	return ctx.Err()
}

func TestSnapshotIncludeChangeLinked(t *testing.T) {
	testHome(t)
	for _, dir := range []string{paths.ConfigRoot(), filepath.Dir(paths.UserSSHConfig())} {
		if err := os.MkdirAll(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	link := filepath.Join(filepath.Dir(paths.UserSSHConfig()), "sx-link")
	if err := os.Symlink(paths.ConfigRoot(), link); err != nil {
		t.Fatal(err)
	}
	line := "Include other ~/.ssh/sx-link/ssh_config\n"
	if err := os.WriteFile(paths.UserSSHConfig(), []byte(line+line), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := readIncludedConfig(false, "lab.web")
	if cfg == nil {
		t.Fatal("linked Include not recognized")
	}
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	path, remove, err := privateConfig([]byte("Host lab.web\n  HostName 192.0.2.1\n"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer remove()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	want := "Include other " + filepath.Join(filepath.Dir(path), "aliases") + "\n"
	if strings.Count(string(data), want) != 2 {
		t.Fatal("lost a linked Include")
	}
}

func TestSnapshotIncludeChangeNoReader(t *testing.T) {
	testHome(t)
	finish := replaceAfterOpen(t)
	if !errors.Is(finish(), context.Canceled) {
		t.Fatal("writer did not stop without a reader")
	}
}

func TestSnapshotIncludeChangeAppeared(t *testing.T) {
	testHome(t)
	dir := filepath.Dir(paths.UserSSHConfig())
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(paths.ConfigRoot(), 0700); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, "sx-link")
	line := "Include ~/.ssh/sx-link/ssh_config ~/.config/sx/ssh_config\n"
	if err := os.WriteFile(paths.UserSSHConfig(), []byte(line), 0600); err != nil {
		t.Fatal(err)
	}
	cfg := readIncludedConfig(false, "lab.web")
	if cfg == nil {
		t.Fatal("direct Include not recognized")
	}
	if err := os.Symlink(paths.ConfigRoot(), link); err != nil {
		t.Fatal(err)
	}
	path, remove, err := privateConfig([]byte("Host lab.web\n  HostName 192.0.2.1\n"), cfg)
	if err != nil {
		t.Fatal(err)
	}
	defer remove()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	aliases := filepath.Join(filepath.Dir(path), "aliases")
	if !strings.HasPrefix(string(data), "Include "+aliases+" "+aliases+"\n") {
		t.Fatal("new symlink precedes the checked aliases")
	}
}
