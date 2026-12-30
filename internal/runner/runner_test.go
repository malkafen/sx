package runner

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/config"
)

func TestBaseArgsSyncError(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	if err := os.MkdirAll(filepath.Join(dir, "sx", "ssh_config"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := BaseArgs(t.Context()); err == nil {
		t.Fatal("accepted an unwritable generated config")
	}
}

func TestBaseArgsWithBrokenTenant(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", dir)
	broken := filepath.Join(dir, "sx", "tenants", "broken", "hosts.yaml")
	if err := os.MkdirAll(filepath.Dir(broken), 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(broken, []byte("hosts: [\n"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := BaseArgs(t.Context()); err != nil {
		t.Fatalf("healthy tenants must remain reachable: %v", err)
	}
}

func TestCredsInLoginOrder(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	const ssh = "#!/bin/sh\necho 'user deploy'\necho 'hostname 192.0.2.10'\n"
	if err := os.WriteFile(filepath.Join(dir, "ssh"), []byte(ssh), 0o700); err != nil {
		t.Fatal(err)
	}
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "gate", Host: "192.0.2.10", Port: 2222, Auth: "password"},
		{Name: "web", Host: "192.0.2.10", Port: 22, Auth: "password", Jump: "gate"},
	}}
	chain, err := f.Chain("web")
	if err != nil {
		t.Fatal(err)
	}
	creds, err := Creds(t.Context(), nil, "lab", chain, map[string]string{"gate": "first", "web": "second"})
	if err != nil {
		t.Fatal(err)
	}
	if len(creds) != 2 || creds[0].Password != "first" || creds[1].Password != "second" {
		t.Fatal("expected the jump password before the target password")
	}
}

func TestSplitSSHArgs(t *testing.T) {
	cases := []struct {
		in, opts, cmd []string
	}{
		{nil, nil, []string{}},
		{[]string{"-L", "8080:localhost:80", "-v"}, []string{"-L", "8080:localhost:80", "-v"}, []string{}},
		{[]string{"-p2222", "uptime"}, []string{"-p2222"}, []string{"uptime"}},
		{[]string{"-tt", "--", "-x"}, []string{"-tt"}, []string{"-x"}},
		{[]string{"ls", "-la"}, nil, []string{"ls", "-la"}},
		{[]string{"-vL", "1:h:2", "df"}, []string{"-vL", "1:h:2"}, []string{"df"}},
	}
	for _, c := range cases {
		o, cm := SplitSSHArgs(c.in)
		if !reflect.DeepEqual(o, c.opts) || len(cm) != len(c.cmd) || (len(cm) > 0 && !reflect.DeepEqual(cm, c.cmd)) {
			t.Errorf("%v -> %v %v", c.in, o, cm)
		}
	}
}

func TestCanWatchAuth(t *testing.T) {
	for _, c := range []struct {
		opts []string
		want bool
	}{
		{nil, true},
		{[]string{"", "-", "verbose"}, true},
		{[]string{"-", "-q"}, false},
		{[]string{"-y"}, false},
		{[]string{"-tEfile"}, false},
		{[]string{"-ivqE"}, true},
		{[]string{"-i", "-v"}, false},
		{[]string{"-o", "-v"}, false},
		{[]string{"-o"}, true},
		{[]string{"-toLoGlEvEl=INFO"}, false},
		{[]string{"-i", "k", "-t"}, true},
		{[]string{"-v"}, false},
		{[]string{"-tv"}, false},
		{[]string{"-E", "f"}, false},
		{[]string{"-o", "LogLevel=DEBUG"}, false},
		{[]string{"-oLogLevel=ERROR"}, false},
		{[]string{"-o", "ServerAliveInterval=5"}, true},
		{[]string{"-i", "vqE"}, true},
	} {
		if got := CanWatchAuth(c.opts); got != c.want {
			t.Errorf("%v: %v", c.opts, got)
		}
	}
}

func TestWatchLog(t *testing.T) {
	p := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	auths := 0
	w := WatchLog(p, &out, func(string) { auths++ })
	f, _ := os.OpenFile(p, os.O_APPEND|os.O_WRONLY, 0)
	f.WriteString("Warning: Permanently added 'h' (ED25519) to the list of known hosts.\n")
	// UpdateHostKeys noise (OpenSSH LogLevel=VERBOSE only), as seen after
	// authentication on the first connection to a host.
	f.WriteString("Learned new hostkey: ssh-rsa SHA256:aaaa\n")
	f.WriteString("Deprecating obsolete hostkey: ssh-rsa SHA256:bbbb\n")
	f.WriteString("Adding new key for h to /home/user/.ssh/known_hosts: ssh-rsa SHA256:aaaa\n")
	f.WriteString("Fixing match (hostname) for h to /home/user/.ssh/known_hosts: ssh-rsa SHA256:aaaa\n")
	f.WriteString("Fixing match (address) for h to /home/user/.ssh/known_hosts: ssh-rsa SHA256:aaaa\n")
	f.WriteString("Authenticated to h ([10.0.0.1]:22) using \"publickey\".\n")
	f.WriteString("Authenticated to h ([10.0.0.1]:22) using \"publickey\".\n")
	f.WriteString("Transferred: sent 1, received 2 bytes, in 0.1 seconds\nBytes per second: sent 1, received 2\n")
	f.WriteString("Connection to h closed by remote host.")
	f.Close()
	w.Stop()
	if auths != 1 {
		t.Fatalf("onAuth called %d times", auths)
	}
	s := out.String()
	if !strings.Contains(s, "Permanently added") || !strings.Contains(s, "closed by remote host") {
		t.Fatalf("expected lines missing:\n%s", s)
	}
	for _, hidden := range []string{
		"Authenticated", "Authenticating", "Transferred", "Bytes per",
		"Learned new hostkey", "Deprecating obsolete hostkey",
		"Adding new key for", "Fixing match (hostname)", "Fixing match (address)",
	} {
		if strings.Contains(s, hidden) {
			t.Errorf("verbose-only line %q was forwarded:\n%s", hidden, s)
		}
	}
}

// TestWatchLogBacksOff: after the login the log is read once a second, not
// ten times, so an idle session does not wake up its process all the time.
func TestWatchLogBacksOff(t *testing.T) {
	defer func(a func(time.Duration) <-chan time.Time, f, q time.Duration) {
		pollAfter, pollBusyFor, pollQuiet = a, f, q
	}(pollAfter, pollBusyFor, pollQuiet)
	pollBusyFor, pollQuiet = 5*time.Millisecond, time.Hour
	p := filepath.Join(t.TempDir(), "log")
	if err := os.WriteFile(p, []byte("Authenticated to h ([192.0.2.1]:22) using \"publickey\".\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var mu sync.Mutex
	var waits []time.Duration
	pollAfter = func(d time.Duration) <-chan time.Time {
		ch := make(chan time.Time, 1)
		time.Sleep(time.Millisecond)
		mu.Lock()
		waits = append(waits, d)
		n := len(waits)
		mu.Unlock()
		ch <- time.Now()
		if n > 100 {
			return make(chan time.Time)
		}
		return ch
	}
	w := WatchLog(p, io.Discard, func(string) {})
	defer w.Stop()
	for end := time.Now().Add(30 * time.Second); time.Now().Before(end); time.Sleep(5 * time.Millisecond) {
		mu.Lock()
		n := len(waits)
		quiet := n > 0 && waits[n-1] == pollQuiet
		mu.Unlock()
		if quiet {
			return
		}
	}
	mu.Lock()
	got := append([]time.Duration(nil), waits...)
	mu.Unlock()
	t.Fatalf("polls after the login: %v", got)
}

func TestWatchLogFragments(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "log")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	appendLog := func(s string) {
		t.Helper()
		if _, err := f.WriteString(s); err != nil {
			t.Fatal(err)
		}
	}

	polls, tick := controlLogPolls(t)
	appendLog("first\r\nAuthenti")
	var out strings.Builder
	w := WatchLog(f.Name(), &out, func(line string) { out.WriteString("<" + line + ">") })
	stop := sync.OnceFunc(w.Stop)
	defer stop()

	waitForBusyPoll(t, polls)
	appendLog("cated to example.com\r\nAuthenticated to other\nAuthenticating to host\nlast\r")
	tick <- time.Now()
	waitForBusyPoll(t, polls)
	appendLog("\n\nAuthenticated to partial")
	stop()

	const want = "first\r\n<Authenticated to example.com>last\r\n\r\nAuthenticated to partial\r\n"
	if got := out.String(); got != want {
		t.Fatalf("output and callbacks %q, want %q", got, want)
	}
}

func controlLogPolls(t *testing.T) (<-chan time.Duration, chan<- time.Time) {
	t.Helper()
	after, busyFor := pollAfter, pollBusyFor
	t.Cleanup(func() { pollAfter, pollBusyFor = after, busyFor })
	pollBusyFor = time.Hour
	polls := make(chan time.Duration, 2)
	tick := make(chan time.Time, 1)
	pollAfter = func(d time.Duration) <-chan time.Time {
		polls <- d
		return tick
	}
	return polls, tick
}

func waitForBusyPoll(t *testing.T, polls <-chan time.Duration) {
	t.Helper()
	select {
	case d := <-polls:
		if d != pollBusy {
			t.Fatalf("poll interval %v, want %v", d, pollBusy)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("log watcher did not poll")
	}
}

func TestWatchLogFinalAuth(t *testing.T) {
	const line = "Authenticated to example.com"
	for _, tc := range []struct {
		name, input, output string
		auth                []string
	}{
		{"complete", line + "\n", "", []string{line}},
		{"partial", line, line + "\r\n", nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f, err := os.CreateTemp(t.TempDir(), "log")
			if err != nil {
				t.Fatal(err)
			}
			defer f.Close()

			polls, _ := controlLogPolls(t)
			var out strings.Builder
			var auth []string
			w := WatchLog(f.Name(), &out, func(line string) { auth = append(auth, line) })
			stop := sync.OnceFunc(w.Stop)
			defer stop()

			waitForBusyPoll(t, polls)
			if _, err := f.WriteString(tc.input); err != nil {
				t.Fatal(err)
			}
			stop()
			if !reflect.DeepEqual(auth, tc.auth) || out.String() != tc.output {
				t.Fatalf("auth %q, output %q", auth, out.String())
			}
		})
	}
}
