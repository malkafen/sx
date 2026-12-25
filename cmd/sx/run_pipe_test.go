package main

import (
	"bufio"
	"bytes"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
)

// TestRunClosedPipe runs sx as a child process: the Go runtime treats EPIPE on
// the real stdout and stderr differently from other files.
func TestRunClosedPipe(t *testing.T) {
	if args := os.Getenv("SX_TEST_PIPE_ARGS"); args != "" {
		os.Exit(run(strings.Fields(args), os.Stdout, os.Stderr))
	}
	dir := t.TempDir()
	for _, name := range []string{"HOME", "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_RUNTIME_DIR", "TMPDIR"} {
		t.Setenv(name, dir)
	}
	var f config.HostsFile
	for i := range 4 {
		f.Hosts = append(f.Hosts, config.Host{Name: fmt.Sprintf("web%d", i+1), Host: fmt.Sprintf("192.0.2.%d", i+1), Groups: []string{"web"}})
	}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	// Like OpenSSH the fake ignores SIGPIPE. With TEST_FINISH web1 ends at once
	// and web2 after the pipe is closed, so that --ndjson has results to write.
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(`#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && exit 0; done
trap '' PIPE
echo $$ >> "$HOME/started"
echo one
case "$TEST_FINISH $*" in 1*lab.web1*) exit 0 ;; esac
while [ ! -e "$HOME/closed" ]; do sleep 0.05; done
echo two
case "$TEST_FINISH $*" in 1*lab.web2*) exit 0 ;; esac
exec sleep 30
`), 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	started, closed := filepath.Join(dir, "started"), filepath.Join(dir, "closed")
	pids := func() []string {
		b, _ := os.ReadFile(started)
		return strings.Fields(string(b))
	}

	for _, c := range []struct {
		args     string
		running  int
		finish   string
		merged   bool // 2>&1
		buffered bool
	}{
		{args: "web1 -- x", running: 1},
		{args: "web1 -- x", running: 1, merged: true},
		{args: "-M 1k web1 -- x", running: 1},
		{args: "--script - web1", running: 1},
		{args: "--hosts web1 -- x", running: 1},
		{args: "-P 2 -g web -- x", running: 2},
		{args: "-P 2 -g web -- x", running: 2, merged: true},
		{args: "--json web2 -- x", running: 1, finish: "1", buffered: true},
		{args: "--summary --hosts web2 -- x", running: 1, finish: "1", buffered: true},
		{args: "-P 2 --ndjson -g web -- x", running: 3, finish: "1"},
	} {
		t.Run(fmt.Sprintf("%s merged=%v", c.args, c.merged), func(t *testing.T) {
			os.Remove(started)
			os.Remove(closed)
			r, w, err := os.Pipe()
			if err != nil {
				t.Fatal(err)
			}
			defer r.Close()
			var stderr bytes.Buffer
			cmd := exec.Command(os.Args[0], "-test.run=^TestRunClosedPipe$")
			cmd.Env = append(os.Environ(), "SX_TEST_PIPE_ARGS=run -t lab "+c.args, "TEST_FINISH="+c.finish)
			cmd.Stdin, cmd.Stdout, cmd.Stderr = strings.NewReader("true\n"), w, &stderr
			if c.merged {
				cmd.Stderr = w
			}
			err = cmd.Start()
			w.Close()
			if err != nil {
				t.Fatal(err)
			}
			done := make(chan struct{})
			go func() {
				_ = cmd.Wait()
				close(done)
			}()
			t.Cleanup(func() {
				_ = cmd.Process.Kill()
				for _, pid := range pids() {
					if n, err := strconv.Atoi(pid); err == nil {
						_ = syscall.Kill(n, syscall.SIGKILL)
					}
				}
				<-done
			})

			if !c.buffered {
				if line, err := bufio.NewReader(r).ReadString('\n'); err != nil {
					t.Fatalf("first line %q: %v", line, err)
				}
			}
			for deadline := time.Now().Add(20 * time.Second); len(pids()) < c.running; time.Sleep(5 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("ssh did not start")
				}
			}
			r.Close()
			if err := os.WriteFile(closed, nil, 0600); err != nil {
				t.Fatal(err)
			}
			select {
			case <-done:
			case <-time.After(20 * time.Second):
				t.Fatal("sx did not stop")
			}

			if code := cmd.ProcessState.ExitCode(); code != 1 {
				t.Errorf("exit %d, stderr %q", code, stderr.String())
			}
			if !c.merged && strings.Count(stderr.String(), "broken pipe\n") != 1 {
				t.Errorf("stderr %q", stderr.String())
			}
			if n := len(pids()); n != c.running {
				t.Errorf("%d hosts started, want %d", n, c.running)
			}
			for _, pid := range pids() {
				n, err := strconv.Atoi(pid)
				if err != nil {
					t.Fatal(err)
				}
				if err := syscall.Kill(n, 0); err != syscall.ESRCH {
					t.Errorf("ssh %d is still running: %v", n, err)
				}
			}
			if left := snapshotFiles(t); len(left) != 0 {
				t.Errorf("snapshot left: %v", left)
			}
			if left, _ := filepath.Glob(filepath.Join(paths.RuntimeDir(), "askpass-*")); len(left) != 0 {
				t.Errorf("askpass sockets left: %v", left)
			}
		})
	}
}

func TestRunSlowReader(t *testing.T) {
	for _, target := range []string{"web1", "-g web"} {
		t.Run(target, func(t *testing.T) {
			snapshotSetup(t, `#!/bin/sh
for arg in "$@"; do [ "$arg" = -G ] && exit 0; done
echo first
while [ ! -e "$HOME/ready" ]; do sleep 0.01; done
echo last
`)
			saveRoute(t, "192.0.2.1", "192.0.2.12")
			r, w := io.Pipe()
			defer r.Close()
			var stderr bytes.Buffer
			done := make(chan int, 1)
			go func() {
				done <- run(strings.Fields("run -t lab -T 60 "+target+" -- report"), w, &stderr)
				w.Close()
			}()

			// Leave the first Write blocked while ssh puts the last line in
			// its pipe and exits, independent of the kernel pipe capacity.
			var first [1]byte
			if _, err := io.ReadFull(r, first[:]); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(os.Getenv("HOME"), "ready"), nil, 0600); err != nil {
				t.Fatal(err)
			}
			time.Sleep(2500 * time.Millisecond)
			rest, err := io.ReadAll(r)
			got := string(first[:]) + string(rest)
			if code := <-done; code != 0 || err != nil || stderr.Len() != 0 {
				t.Fatalf("exit %d, read %v, stderr %q", code, err, stderr.String())
			}
			if target == "web1" {
				if got != "first\nlast\n" {
					t.Errorf("output %q", got)
				}
			} else {
				for _, host := range []string{"web1", "web2"} {
					if !strings.Contains(got, host+" | first\n") || !strings.Contains(got, host+" | last\n") {
						t.Errorf("incomplete output %q", got)
					}
				}
			}
		})
	}
}
