package app

import (
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/askpass"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/history"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/vault"
)

// fakeSSH writes its argv to $FAKE_ARGS and, depending on $FAKE_MODE,
// reports authentication in the -E log and exits.
const fakeSSH = `#!/bin/sh
for a in "$@"; do
  [ "$a" = "-G" ] || continue
  [ -n "$FAKE_G_FAIL" ] && exit 1
  echo "controlpath ${FAKE_CONTROLPATH:-none}"
  echo "connecttimeout ${FAKE_CONNECTTIMEOUT:-none}"
  echo "serveraliveinterval ${FAKE_SERVERALIVE:-0}"
  exit 0
done
printf '%s\n' "$@" > "$FAKE_ARGS"
log=
prev=
for a in "$@"; do
  [ "$prev" = "-E" ] && log=$a
  prev=$a
done
case "$FAKE_MODE" in
  key)      [ -n "$log" ] && echo 'Authenticated to h ([10.0.0.1]:22) using "publickey".' >> "$log"; exit 0 ;;
  password) [ -n "$log" ] && echo 'Authenticated to h ([10.0.0.1]:22) using "password".' >> "$log"; exit 0 ;;
  drop)     [ -n "$log" ] && echo 'Authenticated to h ([10.0.0.1]:22) using "publickey".' >> "$log"; exit 255 ;;
  refused)  [ -n "$log" ] && echo 'user@h: Permission denied (publickey).' >> "$log"; exit 255 ;;
  exit0)    exit 0 ;;
  ask)      echo BANNER
            ans=$("$SSH_ASKPASS" "u@h's password: ") || exit 255
            [ "$ans" = "$FAKE_PW" ] || { echo 'u@h: Permission denied (password).' >> "$log"; exit 255; }
            echo 'Authenticated to h ([10.0.0.1]:22) using "password".' >> "$log"
            echo SHELL-OUTPUT; exit 0 ;;
  hostkey)  ans=$(SSH_ASKPASS_PROMPT= "$SSH_ASKPASS" "The authenticity of host 'h' can't be established.
Are you sure you want to continue connecting (yes/no/[fingerprint])? ")
            [ "$ans" = yes ] || { echo 'Host key verification failed.' >> "$log"; exit 255; }
            echo 'Authenticated to h ([10.0.0.1]:22) using "publickey".' >> "$log"; exit 0 ;;
  hang)     sleep 30; exit 0 ;;
  output)   echo SHELL-OUTPUT; sleep 1; exit 0 ;;
  run)      echo "OUT:$(cat)"; echo ERR >&2; exit 7 ;;
esac
exit 1
`

type env struct {
	t       *testing.T
	args    string
	answer  func(p *Prompt) // answers ssh questions; nil refuses them
	out     syncBuf         // what reached the screen after login
	seen    []*Prompt
	onStart func(s *Session)
}

// syncBuf is a strings.Builder safe for the ssh output goroutine.
type syncBuf struct {
	mu sync.Mutex
	b  strings.Builder
}

func (b *syncBuf) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.b.Write(p)
}

func (b *syncBuf) String() string { b.mu.Lock(); defer b.mu.Unlock(); return b.b.String() }
func (b *syncBuf) Len() int       { return len(b.String()) }
func (b *syncBuf) Reset()         { b.mu.Lock(); b.b.Reset(); b.mu.Unlock() }

func TestMain(m *testing.M) {
	if askpass.IsClient() { // ssh runs the test binary as askpass
		os.Exit(askpass.ClientMain(os.Args[1:]))
	}
	os.Exit(m.Run())
}

func setup(t *testing.T) *env {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("XDG_CONFIG_HOME", filepath.Join(dir, "cfg"))
	t.Setenv("XDG_STATE_HOME", filepath.Join(dir, "state"))
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(dir, "run"))
	vault.WorkFactor = 10
	prog := filepath.Join(dir, "ssh")
	if err := os.WriteFile(prog, []byte(fakeSSH), 0o755); err != nil {
		t.Fatal(err)
	}
	old := SSHProg
	SSHProg = prog
	t.Cleanup(func() { SSHProg = old })
	e := &env{t: t, args: filepath.Join(dir, "args")}
	t.Setenv("FAKE_ARGS", e.args)
	if err := config.CreateTenant("lab"); err != nil {
		t.Fatal(err)
	}
	return e
}

// TestConcurrentEdits: hosts and passwords saved at the same time (as by
// several sx processes) are all kept.
func TestConcurrentEdits(t *testing.T) {
	setup(t)
	const master = "correct horse battery"
	if err := CreateVault(master); err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			name := "h" + string(rune('a'+i))
			if err := AddHost("lab", config.Host{Name: name, Host: "192.0.2.1"}); err != nil {
				t.Error(err)
			}
			if err := SetPassword("lab", master, name, "pw"); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	hs, _ := Hosts("lab")
	names := make([]string, len(hs))
	for i, h := range hs {
		names[i] = h.Name
		if h.Auth != "password" {
			t.Errorf("%s: auth %q", h.Name, h.Auth)
		}
	}
	if len(names) != 8 {
		t.Fatalf("hosts: %v", names)
	}
	pws, err := Passwords("lab", master, names)
	if err != nil || len(pws) != 8 {
		t.Fatalf("passwords: %d %v", len(pws), err)
	}
}

func (e *env) connect(mode, target string, args ...string) (*Session, Result) {
	e.t.Helper()
	return e.connectReq(mode, Request{Tenant: "lab", Target: target, Args: args})
}

func (e *env) connectReq(mode string, r Request) (*Session, Result) {
	e.t.Helper()
	e.t.Setenv("FAKE_MODE", mode)
	s, err := Prepare(r)
	if err != nil {
		e.t.Fatalf("prepare %s: %v", r.Target, err)
	}
	if err := s.Start(24, 80); err != nil {
		e.t.Fatal(err)
	}
	if e.onStart != nil {
		e.onStart(s)
	}
	e.out.Reset()
	for ev := range s.Events() {
		switch {
		case ev.Prompt != nil:
			e.seen = append(e.seen, ev.Prompt)
			if e.answer != nil {
				e.answer(ev.Prompt)
			} else {
				ev.Prompt.Refuse()
			}
		case ev.Authed:
			s.Attach(&e.out)
		case ev.Exited:
			return s, s.Finish()
		}
	}
	return s, s.Result
}

func (e *env) argv() []string {
	b, _ := os.ReadFile(e.args)
	return strings.Split(strings.TrimRight(string(b), "\n"), "\n")
}

func hasOpt(argv []string, k, v string) bool {
	for i, a := range argv {
		if a == "-o" && i+1 < len(argv) && argv[i+1] == k+"="+v {
			return true
		}
	}
	return false
}

// ports lists the -p values before the "--" that ends ssh options.
func ports(argv []string) []string {
	var out []string
	for i, a := range argv {
		if a == "--" {
			break
		}
		if a == "-p" && i+1 < len(argv) {
			out = append(out, argv[i+1])
		}
	}
	return out
}

// TestAdhocPort checks that a port in the address reaches ssh as -p with a
// plain [user@]host destination, that an explicit -p wins, and that the
// saved host keeps host, user and port.
func TestAdhocPort(t *testing.T) {
	for _, c := range []struct {
		target string
		args   []string
		dest   string
		ports  []string
		host   string
		user   string
		port   int
	}{
		{"deploy@192.0.2.5:2222", nil, "deploy@192.0.2.5", []string{"2222"}, "192.0.2.5", "deploy", 2222},
		{"192.0.2.5:2222", nil, "192.0.2.5", []string{"2222"}, "192.0.2.5", "", 2222},
		{"192.0.2.5", nil, "192.0.2.5", nil, "192.0.2.5", "", 0},
		{"[2001:db8::1]:2222", nil, "2001:db8::1", []string{"2222"}, "2001:db8::1", "", 2222},
		{"[2001:db8::1]", nil, "2001:db8::1", nil, "2001:db8::1", "", 0},
		{"user@[2001:db8::1]:22", nil, "user@2001:db8::1", []string{"22"}, "2001:db8::1", "user", 22},
		{"deploy@192.0.2.5:2222", []string{"-p", "2200"}, "deploy@192.0.2.5", []string{"2200"}, "192.0.2.5", "deploy", 2200},
		{"192.0.2.5:2222", []string{"-p2200"}, "192.0.2.5", []string{"2200"}, "192.0.2.5", "", 2200},
	} {
		t.Run(c.target+" "+strings.Join(c.args, " "), func(t *testing.T) {
			e := setup(t)
			_, r := e.connect("key", c.target, c.args...)
			argv := e.argv()
			if argv[len(argv)-2] != "--" || argv[len(argv)-1] != c.dest {
				t.Fatalf("destination: %q", argv)
			}
			if got := ports(argv); strings.Join(got, ",") != strings.Join(c.ports, ",") {
				t.Fatalf("ports %q, want %q: %q", got, c.ports, argv)
			}
			h := hosts(t).Find(r.Host)
			if !r.Saved || h == nil || h.Host != c.host || h.User != c.user || h.Port != c.port {
				t.Fatalf("saved %+v %+v", r, h)
			}
			// the same address again uses the saved host
			s, r := e.connect("key", c.target, c.args...)
			if s.Host != h.Name || r.Saved || len(hosts(t).Hosts) != 1 {
				t.Fatalf("duplicate: %+v %+v", r, hosts(t).Hosts)
			}
		})
	}
}

// TestSessionTargetIsSavedAddress checks that Target reports the address
// that is saved, not the one typed when -p or -l override it.
func TestSessionTargetIsSavedAddress(t *testing.T) {
	for _, c := range []struct {
		target string
		args   []string
		want   string
	}{
		{"deploy@192.0.2.5:2222", nil, "deploy@192.0.2.5:2222"},
		{"deploy@192.0.2.5:2222", []string{"-p", "22"}, "deploy@192.0.2.5"},
		{"deploy@192.0.2.5:22", []string{"-p", "2200"}, "deploy@192.0.2.5:2200"},
		{"192.0.2.5", []string{"-l", "user"}, "user@192.0.2.5"},
		{"[2001:db8::1]:2222", nil, "[2001:db8::1]:2222"},
	} {
		t.Run(c.want, func(t *testing.T) {
			e := setup(t)
			s, _ := e.connect("key", c.target, c.args...)
			if got := s.Target(); got != c.want {
				t.Fatalf("Target() = %q, want %q", got, c.want)
			}
		})
	}
}

func TestAdhocOptionNeedsValue(t *testing.T) {
	for _, flag := range []string{"-J", "-l", "-i", "-p"} {
		for _, args := range [][]string{{flag}, {flag, ""}} {
			t.Run(flag+"/"+strings.Join(args, ","), func(t *testing.T) {
				_, _, err := parseAdhoc(&config.HostsFile{}, "global", "example.com", args)
				if err == nil || err.Error() != "option "+flag+" needs a value" {
					t.Fatalf("parseAdhoc(%q) error = %v", args, err)
				}
			})
		}
	}
}

func TestSSHRouteOptions(t *testing.T) {
	e := setup(t)
	for _, h := range []config.Host{
		{Name: "gate", Host: "192.0.2.1"},
		{Name: "web1", Host: "192.0.2.2", User: "user"},
	} {
		if err := AddHost("lab", h); err != nil {
			t.Fatal(err)
		}
	}
	for _, tc := range []struct{ target, args, want string }{
		{"web1", "-vp 2222 -vl deploy -vJ gate", "-v -p 2222 -v -l deploy -v -J lab.gate"},
		{"web1", "-p 2222 -p2323 -ldeploy -l user -Jgate", "-p 2222 -p 2323 -l deploy -l user -Jlab.gate"},
		{"user@192.0.2.3:2200", "-vvp2222 -p 2323 -vldeploy -l user -vJgate", "-vv -p 2222 -p 2323 -v -l deploy -l user -v -Jlab.gate"},
	} {
		r := Request{Tenant: "lab", Target: tc.target, Args: strings.Fields(tc.args)}
		routes, err := Preview(r, Selection{}, false)
		if err != nil {
			t.Fatal(err)
		}
		got := routes[0]
		if got.User != "deploy" || got.Port != 2222 || len(got.Jumps) != 1 || got.Jumps[0].Name != "gate" {
			t.Errorf("%s: preview %+v", tc.args, got)
		}
		e.connectReq("key", r)
		if args := strings.Join(e.argv(), " "); !strings.Contains(args, tc.want+" -- ") {
			t.Errorf("%s: ssh arguments %s", tc.args, args)
		}
	}
	for _, args := range []string{"-vJ none -Jgate", "-vvp", "-vl", "-vi", "-vJ", "-vo User=deploy"} {
		r := Request{Tenant: "lab", Target: "web1", Args: strings.Fields(args)}
		if _, err := Prepare(r); err == nil {
			t.Errorf("accepted %s", args)
		}
	}
}

func TestAdhocInvalidUser(t *testing.T) {
	for target, want := range map[string]string{
		"@host": "empty user", "user@@host": "invalid user", "a b@c": "invalid user",
		"user\n@host": "invalid user", "user@bad\thost": "invalid address",
	} {
		_, _, err := parseAdhoc(&config.HostsFile{}, "global", target, nil)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "probe") {
			t.Errorf("%q: error = %v, want %q without probe", target, err, want)
		}
	}
}

// TestConnectTimeout checks the default ConnectTimeout=15 sx adds via -o:
// present when ssh -G reports none in effect, absent when one already is
// (host options, ssh_config, or the user's own -o), and never added if
// ssh -G fails (e.g. a very old ssh).
func TestConnectTimeout(t *testing.T) {
	e := setup(t)

	_, r := e.connect("refused", "root@10.0.0.1")
	if r.Authed {
		t.Fatalf("%+v", r)
	}
	if !hasOpt(e.argv(), "ConnectTimeout", "15") {
		t.Fatalf("default ConnectTimeout not added: %q", e.argv())
	}

	t.Setenv("FAKE_CONNECTTIMEOUT", "30")
	_, r = e.connect("refused", "root@10.0.0.1")
	if hasOpt(e.argv(), "ConnectTimeout", "15") {
		t.Fatalf("default ConnectTimeout added although already set: %q", e.argv())
	}
	t.Setenv("FAKE_CONNECTTIMEOUT", "")

	t.Setenv("FAKE_G_FAIL", "1")
	_, r = e.connect("refused", "root@10.0.0.1")
	if r.Err != nil {
		t.Fatalf("ssh -G failure must not fail the connection: %v", r.Err)
	}
	if hasOpt(e.argv(), "ConnectTimeout", "15") {
		t.Fatalf("default ConnectTimeout added although ssh -G failed: %q", e.argv())
	}
}

// liveMux makes ssh -G report a ControlPath with a socket on it, as of a
// running ControlMaster.
func liveMux(t *testing.T) {
	t.Helper()
	dir, err := os.MkdirTemp("", "sxmux")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	p := filepath.Join(dir, "cm")
	l, err := net.Listen("unix", p)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	t.Setenv("FAKE_CONTROLPATH", p)
}

// TestMuxAttachesAtOutput: over a live ControlMaster the login is reported
// at the first output, and a silent session is stopped after muxWait and
// reported as not logged in.
func TestMuxAttachesAtOutput(t *testing.T) {
	e := setup(t)
	liveMux(t)
	old := muxWait
	muxWait = 300 * time.Millisecond
	t.Cleanup(func() { muxWait = old })

	_, r := e.connect("output", "root@10.0.0.1")
	if !r.Authed || !strings.Contains(e.out.String(), "SHELL-OUTPUT") {
		t.Fatalf("output session: %+v, screen %q", r, e.out.String())
	}

	start := time.Now()
	_, r = e.connect("hang", "root@10.0.0.1")
	if r.Authed || !strings.Contains(r.LastLine, "no answer over the ControlMaster connection") {
		t.Fatalf("silent session: %+v", r)
	}
	if time.Since(start) > 10*time.Second {
		t.Fatalf("silent session stopped after %v", time.Since(start))
	}
}

// TestServerAliveInterval checks the default ServerAliveInterval=10 sx adds
// via -o: present when ssh -G reports none in effect, absent when one
// already is, and never added if ssh -G fails.
func TestServerAliveInterval(t *testing.T) {
	e := setup(t)

	e.connect("refused", "root@10.0.0.1")
	if !hasOpt(e.argv(), "ServerAliveInterval", "10") {
		t.Fatalf("default ServerAliveInterval not added: %q", e.argv())
	}

	t.Setenv("FAKE_SERVERALIVE", "30")
	e.connect("refused", "root@10.0.0.1")
	if hasOpt(e.argv(), "ServerAliveInterval", "10") {
		t.Fatalf("default ServerAliveInterval added although already set: %q", e.argv())
	}
	t.Setenv("FAKE_SERVERALIVE", "")

	t.Setenv("FAKE_G_FAIL", "1")
	e.connect("refused", "root@10.0.0.1")
	if hasOpt(e.argv(), "ServerAliveInterval", "10") {
		t.Fatalf("default ServerAliveInterval added although ssh -G failed: %q", e.argv())
	}
}

func hosts(t *testing.T) *config.HostsFile {
	t.Helper()
	f, err := config.LoadHosts("lab")
	if err != nil {
		t.Fatal(err)
	}
	return f
}

func TestSplitLine(t *testing.T) {
	for _, c := range []struct {
		args         []string
		name         string
		groups, rest []string
	}{
		{nil, "", nil, nil},
		{[]string{"+prod", "-p", "2222", "+web,db", "+prod"}, "", []string{"prod", "web", "db"}, []string{"-p", "2222"}},
		{[]string{"-J", "+x", "+y"}, "", []string{"y"}, []string{"-J", "+x"}},
		{[]string{"+a", "--", "echo", "+b"}, "", []string{"a"}, []string{"--", "echo", "+b"}},
		{[]string{"ls", "+b"}, "", nil, []string{"ls", "+b"}},
		{[]string{"-n", "web1", "-p", "2222", "+prod"}, "web1", []string{"prod"}, []string{"-p", "2222"}},
		{[]string{"-nweb1", "--", "ls", "-n", "x"}, "web1", nil, []string{"--", "ls", "-n", "x"}},
	} {
		parts, err := new(Request).SplitLine(c.args)
		if err != nil || parts.Name != c.name || !slices.Equal(parts.Groups, c.groups) || !slices.Equal(parts.Rest, c.rest) {
			t.Errorf("SplitLine(%q) = %q, %q, %q, %v", c.args, parts.Name, parts.Groups, parts.Rest, err)
		}
	}
	for _, bad := range [][]string{{"+ok", "+no/pe"}, {"-n", "no/pe"}, {"+a", "-n"}} {
		if _, err := new(Request).SplitLine(bad); err == nil {
			t.Errorf("SplitLine(%q) accepted", bad)
		}
	}
}

func TestConnectGroups(t *testing.T) {
	e := setup(t)
	_, r := e.connectReq("refused", Request{Tenant: "lab", Target: "root@10.0.0.1", Groups: []string{"prod"}})
	if r.Saved || len(hosts(t).Hosts) != 0 {
		t.Fatalf("refused login saved: %+v", r)
	}
	_, r = e.connectReq("key", Request{Tenant: "lab", Target: "root@10.0.0.1", Groups: []string{"prod", "web"}})
	if h := hosts(t).Find("10.0.0.1"); !r.Saved || h == nil || !slices.Equal(h.Groups, []string{"prod", "web"}) || r.GroupsAdded != nil {
		t.Fatalf("new address: %+v %+v", r, hosts(t).Hosts)
	}
	// the same address and the saved name get the missing groups only
	_, r = e.connectReq("key", Request{Tenant: "lab", Target: "root@10.0.0.1", Groups: []string{"web", "db"}})
	if h := hosts(t).Find("10.0.0.1"); r.Saved || !slices.Equal(h.Groups, []string{"prod", "web", "db"}) || !slices.Equal(r.GroupsAdded, []string{"db"}) {
		t.Fatalf("same address: %+v %+v", r, h)
	}
	_, r = e.connectReq("refused", Request{Tenant: "lab", Target: "10.0.0.1", Groups: []string{"ops"}})
	if h := hosts(t).Find("10.0.0.1"); h.InGroup("ops") {
		t.Fatalf("failed login added groups: %+v", h)
	}
	_, r = e.connectReq("key", Request{Tenant: "lab", Target: "10.0.0.1", Groups: []string{"ops"}})
	if h := hosts(t).Find("10.0.0.1"); !h.InGroup("ops") || !slices.Equal(r.GroupsAdded, []string{"ops"}) {
		t.Fatalf("saved name: %+v %+v", r, h)
	}
}

func TestAutosave(t *testing.T) {
	e := setup(t)

	_, r := e.connect("refused", "root@10.0.0.1")
	if r.Authed || r.Host != "" || len(hosts(t).Hosts) != 0 {
		t.Fatalf("refused login saved: %+v", r)
	}
	if !strings.Contains(r.LastLine, "Permission denied") {
		t.Fatalf("last line %q", r.LastLine)
	}

	_, r = e.connect("key", "root@10.0.0.1:2222", "-i", "~/.ssh/k")
	h := hosts(t).Find("10.0.0.1-2222")
	if !r.Authed || !r.Saved || r.Host != "10.0.0.1-2222" || h == nil {
		t.Fatalf("not saved: %+v %+v", r, hosts(t).Hosts)
	}
	if h.User != "root" || h.Port != 2222 || h.Identity != "~/.ssh/k" {
		t.Fatalf("saved %+v", h)
	}
	if recs := history.Read("lab"); len(recs) != 1 || recs[0].Host != h.Name {
		t.Fatalf("history %+v", recs)
	}
	argv := e.argv()
	if argv[len(argv)-2] != "--" || argv[len(argv)-1] != "root@10.0.0.1" || strings.Join(ports(argv), ",") != "2222" {
		t.Fatalf("argv %q", argv)
	}

	// same address again: the saved host is used, no duplicate
	s, r := e.connect("key", "10.0.0.1", "-l", "root", "-p", "2222")
	if s.Host != "10.0.0.1-2222" || r.Saved || len(hosts(t).Hosts) != 1 {
		t.Fatalf("duplicate: %+v %+v", r, hosts(t).Hosts)
	}
	if argv := e.argv(); argv[len(argv)-1] != "lab.10.0.0.1-2222" {
		t.Fatalf("saved host not used: %q", argv)
	}
	// a contradicting key makes a new host
	_, r = e.connect("key", "root@10.0.0.1:2222", "-i", "~/.ssh/other")
	if r.Host != "10.0.0.1-2222-2" {
		t.Fatalf("contradicting key: %+v", r)
	}

	// connection dropped after login (reboot): still saved
	_, r = e.connectReq("drop", Request{Tenant: "lab", Target: "deploy@10.0.0.2", Name: "web"})
	if !r.Saved || r.Host != "web" || r.Code != 255 {
		t.Fatalf("drop: %+v", r)
	}

	// user's own -v: exit code decides
	_, r = e.connect("exit0", "10.0.0.3", "-v")
	if !r.Saved {
		t.Fatalf("-v exit 0: %+v", r)
	}
	for _, a := range e.argv() {
		if a == "-E" {
			t.Fatal("-E added although the user set -v")
		}
	}
	_, r = e.connect("refused", "10.0.0.4", "-q")
	if r.Saved || hosts(t).Find("10.0.0.4") != nil {
		t.Fatalf("-q exit 255 saved: %+v", r)
	}
}

func TestUnsavableIdentity(t *testing.T) {
	e := setup(t)
	const target, key = "user@192.0.2.11", "/tmp/key dir/id"
	if _, err := DraftHost("lab", target, []string{"-i", key}); err == nil || !strings.Contains(err.Error(), "identity") {
		t.Errorf("draft: %v", err)
	}
	t.Setenv("FAKE_MODE", "key")
	s, err := Prepare(Request{Tenant: "lab", Target: target, Args: []string{"-i", key, "-J", "192.0.2.12"}})
	if err != nil {
		t.Fatal(err)
	}
	if err := s.Start(24, 80); err != nil {
		t.Fatal(err)
	}
	if ev := <-s.Events(); !ev.Authed {
		t.Errorf("expected login, got %+v", ev)
	}
	const want = "connected, but not saved: invalid identity path"
	if name, err := s.SaveAddress(); name != "" || err == nil || !strings.HasPrefix(err.Error(), want) {
		t.Errorf("SaveAddress: %q, %v", name, err)
	}
	r := s.Finish()
	if !r.Authed || r.Saved || r.Host != "" || r.JumpSaved != "" || r.Err == nil || !strings.HasPrefix(r.Err.Error(), want) {
		t.Errorf("Finish: %+v", r)
	}
	if argv := e.argv(); !slices.Contains(argv, key) || argv[len(argv)-1] != target {
		t.Errorf("ssh arguments: %q", argv)
	}
	_, r = e.connect("exit0", target, "-v", "-i", key, "-i", "~/.ssh/second")
	if !r.Authed || r.Saved || r.Err == nil || !strings.HasPrefix(r.Err.Error(), want) {
		t.Errorf("multiple keys: %+v", r)
	}
	if got := hosts(t).Hosts; len(got) != 0 {
		t.Errorf("saved %+v", got)
	}
}

func TestAutosaveJumpAndPassword(t *testing.T) {
	e := setup(t)
	if err := AddHost("lab", config.Host{Name: "bastion", Host: "b.lan", User: "jump"}); err != nil {
		t.Fatal(err)
	}
	s, r := e.connect("password", "app@10.1.0.5", "-J", "bastion", "--", "uptime")
	if !s.HasCommand() || !r.ManualPassword {
		t.Fatalf("%+v", r)
	}
	h := hosts(t).Find("10.1.0.5")
	if h == nil || h.Jump != "bastion" || h.User != "app" {
		t.Fatalf("jump not saved: %+v", hosts(t).Hosts)
	}
	argv := strings.Join(e.argv(), " ")
	if !strings.Contains(argv, "-J lab.bastion") || !strings.HasSuffix(argv, "-- app@10.1.0.5 uptime") {
		t.Fatalf("argv %s", argv)
	}
	// -J naming a foreign (unsaved) single address is saved as its own
	// host and linked from the target. The explicit user makes the target's
	// saved name differ from the raw address, exercising the
	// findCompatible path on reconnect below.
	_, r = e.connect("key", "pwuser@10.1.0.6", "-J", "user@other.example:2200")
	h = hosts(t).Find("10.1.0.6")
	jh := hosts(t).Find("other.example-2200")
	if h == nil || jh == nil || h.Jump != jh.Name || r.JumpSaved != jh.Name {
		t.Fatalf("foreign jump not saved: host=%+v jump=%+v result=%+v", h, jh, r)
	}
	if jh.User != "user" || jh.Port != 2200 {
		t.Fatalf("jump host %+v", jh)
	}
	if !strings.Contains(strings.Join(e.argv(), " "), "-J user@other.example:2200") {
		t.Fatalf("foreign jump not passed to ssh: %q", e.argv())
	}

	// the same foreign-jump request again resolves to the saved target
	// (through its saved jump): no duplicate host, no new "jump saved" report.
	before := len(hosts(t).Hosts)
	s2, r := e.connect("key", "pwuser@10.1.0.6", "-J", "user@other.example:2200")
	if s2.Host != h.Name || r.Saved || r.JumpSaved != "" || len(hosts(t).Hosts) != before {
		t.Fatalf("reconnect not deduped: host=%s saved=%v result=%+v hosts=%+v", s2.Host, r.Saved, r, hosts(t).Hosts)
	}
	if argv := strings.Join(e.argv(), " "); strings.Contains(argv, "user@other.example") {
		t.Fatalf("raw foreign jump passed instead of the saved alias: %s", argv)
	}

	// a different target with the same foreign jump reuses the saved
	// jump host, no duplicate and no new "jump saved" report.
	_, r = e.connect("key", "pwuser@10.1.0.7", "-J", "user@other.example:2200")
	if len(hosts(t).Hosts) != before+1 || r.JumpSaved != "" {
		t.Fatalf("jump host duplicated or re-saved: hosts=%+v result=%+v", hosts(t).Hosts, r)
	}
	if h := hosts(t).Find("10.1.0.7"); h == nil || h.Jump != jh.Name {
		t.Fatalf("reused jump not linked: %+v", h)
	}

	// a multi-hop -J list cannot name a single host: the target is saved
	// without a jump and the result carries a warning.
	_, r = e.connect("key", "10.1.0.8", "-J", "a.example,b.example")
	if h := hosts(t).Find("10.1.0.8"); h == nil || h.Jump != "" {
		t.Fatalf("multi-hop jump: %+v", h)
	}
	if r.JumpSaved != "" || !IsWarning(r.Err) || !strings.Contains(r.Err.Error(), "not saved") {
		t.Fatalf("multi-hop jump warning: %+v", r)
	}
	if !strings.Contains(strings.Join(e.argv(), " "), "-J a.example,b.example") {
		t.Fatal("multi-hop jump not passed to ssh")
	}

	for _, bad := range [][]string{{"-o", "ProxyCommand=nc %h %p"}, {"-oLocalCommand=id"}} {
		if _, err := Prepare(Request{Tenant: "lab", Target: "10.0.0.9", Args: bad}); err == nil {
			t.Errorf("%v accepted", bad)
		}
	}
	for _, bad := range []string{"-oProxyCommand=x", "a b", "u@h:99999", ""} {
		if _, err := Prepare(Request{Tenant: "lab", Target: bad}); err == nil {
			t.Errorf("target %q accepted", bad)
		}
	}
}

func TestLoginQuestionsAndOutput(t *testing.T) {
	e := setup(t)
	t.Setenv("FAKE_PW", "typed-secret")
	e.answer = func(p *Prompt) { p.Answer("typed-secret") }
	_, r := e.connect("ask", "u@10.2.0.1")
	if len(e.seen) != 1 || e.seen[0].Kind != PromptSecret || e.seen[0].Text != "u@h's password:" {
		t.Fatalf("prompts %+v", e.seen)
	}
	if !r.Saved || !r.ManualPassword || r.Typed != "typed-secret" {
		t.Fatalf("%+v", r)
	}
	if out := e.out.String(); !strings.Contains(out, "BANNER") || !strings.Contains(out, "SHELL-OUTPUT") {
		t.Fatalf("output after login %q", out)
	}

	// wrong answer: no terminal handed over, not saved
	e.answer = func(p *Prompt) { p.Answer("wrong") }
	e.out.Reset()
	_, r = e.connect("ask", "u@10.2.0.2")
	if r.Authed || r.Saved || e.out.Len() != 0 || !strings.Contains(r.LastLine, "Permission denied") {
		t.Fatalf("%+v out=%q", r, e.out.String())
	}

	// unknown host key: yes/no question
	e.seen = nil
	e.answer = func(p *Prompt) { p.Answer("no") }
	_, r = e.connect("hostkey", "10.2.0.3")
	if len(e.seen) != 1 || e.seen[0].Kind != PromptYesNo || r.Authed || !strings.Contains(r.LastLine, "verification failed") {
		t.Fatalf("%+v %+v", e.seen, r)
	}
	e.answer = func(p *Prompt) { p.Answer("yes") }
	if _, r = e.connect("hostkey", "10.2.0.3"); !r.Saved {
		t.Fatalf("%+v", r)
	}

	// cancelled while connecting
	e.onStart = func(s *Session) { go func() { time.Sleep(200 * time.Millisecond); s.Cancel() }() }
	start := time.Now()
	_, r = e.connect("hang", "10.2.0.4")
	if !r.Cancelled || r.Authed || r.Saved || time.Since(start) > 10*time.Second {
		t.Fatalf("%+v", r)
	}
}

func TestHostsByName(t *testing.T) {
	setup(t)
	for _, n := range []string{"zeta", "Beta", "alpha"} {
		if err := AddHost("lab", config.Host{Name: n, Host: n + ".lan"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := history.Append("lab", history.Record{Host: "zeta", Op: "ssh"}); err != nil {
		t.Fatal(err)
	}
	hs, _ := Hosts("lab")
	var got []string
	for _, h := range hs {
		got = append(got, h.Name)
	}
	if strings.Join(got, " ") != "alpha Beta zeta" {
		t.Fatalf("order: %v", got)
	}
}

func TestHostsRenameRemove(t *testing.T) {
	setup(t)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(AddHost("lab", config.Host{Name: "b", Host: "b.lan"}))
	must(AddHost("lab", config.Host{Name: "w", Host: "w.lan", Jump: "b"}))
	if AddHost("lab", config.Host{Name: "w", Host: "x"}) == nil {
		t.Fatal("duplicate name accepted")
	}
	if AddHost("lab", config.Host{Name: "x", Host: "x", Jump: "nope"}) == nil {
		t.Fatal("unknown jump accepted")
	}
	must(history.Append("lab", history.Record{Host: "b", Op: "ssh"}))
	if RemoveHost("lab", "b") == nil {
		t.Fatal("removed a jump host in use")
	}
	must(UpdateHost("lab", *hosts(t).Find("b"), config.Host{Name: "bastion", Host: "b.lan", Groups: []string{"infra"}}))
	f := hosts(t)
	if f.Find("w").Jump != "bastion" || f.Find("bastion") == nil {
		t.Fatalf("%+v", f.Hosts)
	}
	if recs := history.Read("lab"); len(recs) != 1 || recs[0].Host != "bastion" {
		t.Fatalf("history not renamed: %+v", recs)
	}
	hs, _ := Hosts("lab")
	if hs[0].Name != "bastion" || hs[0].LastUsed.IsZero() {
		t.Fatalf("hosts: %+v", hs)
	}
	must(RemoveHost("lab", "w"))
	must(RemoveHost("lab", "bastion"))
	if len(hosts(t).Hosts) != 0 || len(history.Read("lab")) != 0 {
		t.Fatal("not removed")
	}
	if CopyName("lab", "x") != "x" {
		t.Fatal("copy name")
	}
}

func TestVaultOps(t *testing.T) {
	setup(t)
	const m1, m2 = "first master pw", "second master pw"
	if err := AddHost("lab", config.Host{Name: "db", Host: "db.lan"}); err != nil {
		t.Fatal(err)
	}
	if err := SetPassword("lab", "short", "db", "x"); err == nil {
		t.Fatal("short master accepted for a new vault")
	}
	if err := SetPassword("lab", m1, "db", "pw1"); err != nil {
		t.Fatal(err)
	}
	if !hosts(t).Find("db").IsPassword() {
		t.Fatal("auth not switched to password")
	}
	if _, err := Passwords("lab", "wrong master pw", []string{"db"}); err != vault.ErrBadPassword {
		t.Fatalf("wrong master: %v", err)
	}
	if moved, err := RenamePasswordHost("lab", m1, *hosts(t).Find("db"), config.Host{Name: "db1", Host: "db.lan", Auth: "password"}, PasswordReplacement{}); err != nil || !moved {
		t.Fatalf("password move: %t, %v", moved, err)
	}
	if err := ChangeMaster(m1, m2); err != nil {
		t.Fatal(err)
	}
	pw, err := Passwords("lab", m2, []string{"db1", "db"})
	if err != nil || pw["db1"] != "pw1" || len(pw) != 1 {
		t.Fatalf("%v %v", pw, err)
	}
	if err := RemoveHost("lab", "db1"); err != nil {
		t.Fatal(err)
	}
	if err := AddHost("lab", config.Host{Name: "x", Host: "x"}); err != nil {
		t.Fatal(err)
	}
	if err := SetPassword("lab", m2, "x", "pw2"); err != nil {
		t.Fatal(err)
	}
	d, _ := vault.Open(m2)
	if _, ok := d.Get("lab", "db1"); ok || d.Tenants["lab"]["x"] != "pw2" {
		t.Fatalf("password of removed host kept: %v", d.PasswordNames("lab"))
	}

	// one vault for all tenants; a removed tenant's passwords are dropped
	if err := CreateTenant("ops"); err != nil {
		t.Fatal(err)
	}
	if err := AddHost("ops", config.Host{Name: "x", Host: "ops-x"}); err != nil {
		t.Fatal(err)
	}
	if err := SetPassword("ops", m2, "x", "ops-pw"); err != nil {
		t.Fatal(err)
	}
	if a, _ := Passwords("lab", m2, []string{"x"}); a["x"] != "pw2" {
		t.Fatalf("lab: %v", a)
	}
	if b, _ := Passwords("ops", m2, []string{"x"}); b["x"] != "ops-pw" {
		t.Fatalf("ops: %v", b)
	}
	if err := RemoveTenant("ops"); err != nil {
		t.Fatal(err)
	}
	if err := PruneVault(m2); err != nil {
		t.Fatal(err)
	}
	if d, _ := vault.Open(m2); d.Tenants["ops"] != nil {
		t.Fatalf("removed tenant kept: %v", d.Tenants)
	}
	if err := DeletePassword("lab", m2, "x"); err != nil {
		t.Fatal(err)
	}
	if ok, _ := HasPassword("lab", m2, "x"); ok {
		t.Fatal("not deleted")
	}

	// the session asks for the vault only for password hosts
	s, err := Prepare(Request{Tenant: "lab", Target: "x"})
	if err != nil || !s.NeedsVault() || len(s.PasswordHosts()) != 1 {
		t.Fatalf("%v", err)
	}
}

func TestTenants(t *testing.T) {
	setup(t)
	if err := CreateTenant("lab"); err == nil {
		t.Fatal("existing tenant created again")
	}
	if err := CreateTenant("ops"); err != nil {
		t.Fatal(err)
	}
	if NextTenant("lab", 1) != "ops" || NextTenant("lab", -1) != "ops" || NextTenant("ops", 1) != "lab" {
		t.Fatal("next tenant")
	}
	if err := RemoveTenant("ops"); err != nil {
		t.Fatal(err)
	}
	if TenantExists("ops") {
		t.Fatal("not removed")
	}
}

func TestPrepareExistingAddress(t *testing.T) {
	setup(t)
	if err := AddHost("lab", config.Host{Name: "web1", Host: "w.lan", User: "deploy"}); err != nil {
		t.Fatal(err)
	}
	s, err := Prepare(Request{Tenant: "lab", Target: "deploy@w.lan", Name: "other"})
	if err != nil || s.Host != "web1" || s.Existing != "web1" {
		t.Fatalf("%+v %v", s, err)
	}
	s, err = Prepare(Request{Tenant: "lab", Target: "deploy@w.lan"})
	if err != nil || s.Existing != "" || s.NamedHost() {
		t.Fatalf("an address is not a named host: %+v %v", s, err)
	}
	s, err = Prepare(Request{Tenant: "lab", Target: "web1"})
	if err != nil || !s.NamedHost() || !HostExists("lab", "web1") || HostExists("lab", "w.lan") || HostExists("other", "web1") {
		t.Fatalf("named %+v %v", s, err)
	}
}

func TestImportJumpChains(t *testing.T) {
	setup(t)
	file := filepath.Join(t.TempDir(), "config")
	cfg := `Host web1
  HostName 192.0.2.1
  ProxyJump gateway
Host gateway
  HostName 192.0.2.2
  ProxyJump edge
Host edge
  HostName 192.0.2.3
Host via-invalid
  ProxyJump invalid
Host invalid
  Port 99999
Host loop1
  ProxyJump loop2
Host loop2
  ProxyJump loop1
Host via-loop
  ProxyJump loop1
Host edge
  HostName 192.0.2.4
`
	if err := os.WriteFile(file, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := ImportSSHConfig("lab", file, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(res.Added, []string{"web1", "gateway", "edge"}) || len(res.Skipped) != 6 {
		t.Fatalf("import: %+v", res)
	}
	for i, want := range []string{"not found", "invalid port", "jump loop", "jump loop", "jump loop", "name exists"} {
		if !strings.Contains(res.Skipped[i].Reason, want) {
			t.Errorf("skipped %v, want %q", res.Skipped[i], want)
		}
	}
	f, err := config.LoadHosts("lab")
	if err != nil {
		t.Fatal(err)
	}
	chain, err := f.Chain("web1")
	if err != nil || len(chain) != 3 || chain[0].Host != "192.0.2.1" || chain[1].Host != "192.0.2.2" || chain[2].Host != "192.0.2.3" {
		t.Fatalf("chain: %+v, %v", chain, err)
	}
}

func TestImportSkipReasons(t *testing.T) {
	setup(t)
	if err := AddHost("lab", config.Host{Name: "web1", Host: "w.lan"}); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(t.TempDir(), "config")
	cfg := "Host web1\n  HostName a.lan\nHost via\n  HostName v.lan\n  ProxyJump nowhere.lan\nHost ok\n  HostName o.lan\n"
	if err := os.WriteFile(file, []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	res, err := ImportSSHConfig("lab", file, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for _, s := range res.Skipped {
		got[s.Name] = s.Reason
	}
	if got["web1"] != "name exists" || got["via"] == "" || got["via"] == "name exists" || len(res.Added) != 1 {
		t.Fatalf("%+v", res)
	}
}

func TestLastLineKeepsRefusal(t *testing.T) {
	l := &lastLine{w: io.Discard}
	l.Write([]byte("pwuser@h: Permission denied (publickey,password).\nDisconnected from h port 22\n"))
	if got := l.get(); !strings.Contains(got, "Permission denied") {
		t.Fatal(got)
	}
	l = &lastLine{w: io.Discard}
	l.Write([]byte("Connection refused\nDisconnected from h port 22\n"))
	if got := l.get(); !strings.HasPrefix(got, "Disconnected") {
		t.Fatal(got)
	}
}

// TestRun covers a command run without the TUI: stdin, stdout and stderr of
// ssh are the caller's, the exit code is ssh's, a new address is not saved,
// and without a terminal ssh questions are refused at once.
func TestRun(t *testing.T) {
	e := setup(t)
	t.Setenv("FAKE_MODE", "run")
	s, err := Prepare(Request{Tenant: "lab", Target: "u@203.0.113.5", Args: []string{"--", "uptime"}})
	if err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code, err := s.Run(t.Context(), strings.NewReader("IN"), &out, &errOut, false)
	if err != nil || code != 7 || out.String() != "OUT:IN\n" || errOut.String() != "ERR\n" {
		t.Fatalf("code %d, err %v, stdout %q, stderr %q", code, err, out.String(), errOut.String())
	}
	args, _ := os.ReadFile(e.args)
	if a := string(args); !strings.Contains(a, "ConnectTimeout=15") || !strings.HasSuffix(a, "u@203.0.113.5\nuptime\n") || strings.Contains(a, "-E\n") {
		t.Fatalf("ssh args:\n%s", a)
	}
	if f, _ := config.LoadHosts("lab"); f == nil || len(f.Hosts) != 0 {
		t.Fatalf("a command saved %v", f.Hosts)
	}

	t.Setenv("FAKE_MODE", "ask")
	s, err = Prepare(Request{Tenant: "lab", Target: "u@203.0.113.5", Args: []string{"--", "uptime"}})
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan int, 1)
	go func() {
		code, _ := s.Run(t.Context(), strings.NewReader(""), io.Discard, io.Discard, false)
		done <- code
	}()
	select {
	case code := <-done:
		if code != 255 {
			t.Fatalf("refused password: exit %d", code)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("a question without a terminal waits for an answer")
	}
}

func TestTailReason(t *testing.T) {
	for _, c := range []struct{ out, want string }{
		{"$ ls\r\nfile\r\n$ Connection to web1 closed by remote host.\r\nConnection to web1 closed.\r\n",
			"Connection to web1 closed by remote host."},
		{"\x1b[32muser@web1\x1b[0m:~$ Timeout, server web1 not responding.\r\n", "Timeout, server web1 not responding."},
		{"$ \r\nclient_loop: send disconnect: Broken pipe\r\nConnection to web1 closed.\r\n",
			"client_loop: send disconnect: Broken pipe"},
		{"$ exit 255\r\nlogout\r\nConnection to web1 closed.\r\n", "Connection to web1 closed."},
		{"$ exit 255\r\nlogout\r\n", ""},
		{"Connection to old closed.\r\n1\r\n2\r\n3\r\n4\r\n", ""},
	} {
		tl := &tail{w: io.Discard}
		_, _ = tl.Write([]byte(c.out))
		if got := tl.reason(); got != c.want {
			t.Errorf("reason(%q) = %q, want %q", c.out, got, c.want)
		}
	}
}

func TestLostWhy(t *testing.T) {
	for reason, want := range map[string]string{
		"Connection to web1 closed by remote host.":          "closed by remote host",
		"Connection closed by 192.0.2.1 port 22":             "closed by remote host",
		"Connection reset by 192.0.2.1 port 22":              "reset by peer",
		"Timeout, server web1 not responding.":               "timeout",
		"client_loop: send disconnect: Broken pipe":          "broken pipe",
		"Received disconnect from 192.0.2.1 port 22:2: bye":  "disconnected",
		"ssh_dispatch_run_fatal: Connection to 192.0.2.1: x": "x",
		"Connection to web1 closed.":                         "",
		"":                                                   "",
	} {
		if got := (Result{Reason: reason}).LostWhy(); got != want {
			t.Errorf("LostWhy(%q) = %q, want %q", reason, got, want)
		}
	}
}

func TestLocalShell(t *testing.T) {
	e := setup(t)
	t.Setenv("SSH_ASKPASS", "")
	sh := filepath.Join(t.TempDir(), "sh")
	script := "#!/bin/sh\necho \"term=$TERM askpass=$SSH_ASKPASS\"\nexit 3\n"
	if err := os.WriteFile(sh, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("SHELL", sh)
	s, r := e.connectReq("", Request{Tenant: "lab", Local: true})
	if !r.Authed || r.Code != 3 || r.Host != "" || r.Saved || s.Label() != LocalLabel {
		t.Fatalf("result %+v label %q", r, s.Label())
	}
	if out := e.out.String(); !strings.Contains(out, "term=xterm-256color askpass=\r") {
		t.Fatalf("output %q", out)
	}
	if _, err := os.Stat(e.args); err == nil {
		t.Fatal("ssh ran")
	}
	if f, _ := config.LoadHosts("lab"); len(f.Hosts) != 0 {
		t.Fatalf("saved %+v", f.Hosts)
	}
}

// TestRestoredSession: the placeholder of a restored pane answers from its
// request and does nothing else, without blocking.
func TestRestoredSession(t *testing.T) {
	s := Restored(Request{Tenant: "lab", Target: "web1", Args: []string{"-p", "2222", "--", "uptime"}, Groups: []string{"prod"}}, true)
	if !s.Restored() || s.Label() != "web1" || s.Tenant() != "lab" || !s.HasCommand() || s.Host != "" || !s.NamedHost() {
		t.Fatalf("restored %+v", s)
	}
	if r := s.Retry(); r.Target != "web1" || r.Groups != nil || strings.Join(r.Args, " ") != "-p 2222 -- uptime" {
		t.Fatalf("retry %+v", r)
	}
	s.Close()
	s.Cancel()
	s.Resize(24, 80)
	done := make(chan Result, 1)
	go func() { done <- s.Finish() }()
	select {
	case r := <-done:
		if r.Authed || r.Code != 0 || r.Err != nil {
			t.Fatalf("result %+v", r)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("Finish blocks")
	}
	if _, err := s.Sample(context.Background()); err != ErrNoSample {
		t.Fatalf("sample: %v", err)
	}
	if s.Output() != "" {
		t.Fatal("output")
	}
	l := Restored(Request{Tenant: "lab", Target: "ignored", Local: true}, true)
	if l.Label() != LocalLabel || !l.Retry().Local || l.HasCommand() || l.NamedHost() {
		t.Fatalf("local %+v", l.Retry())
	}
	if _, err := l.Sample(context.Background()); err != ErrNoSample {
		t.Fatalf("local sample: %v", err)
	}
	if (&Session{}).Restored() {
		t.Fatal("a prepared session is not restored")
	}
}

func TestFilterExactWords(t *testing.T) {
	hosts := []HostView{
		{Host: config.Host{Name: "web1", Host: "10.0.1.15", Groups: []string{"prod"}}},
		{Host: config.Host{Name: "w-pr-od", Host: "10.0.1.16"}},
		{Host: config.Host{Name: "db1", Host: "10.0.2.1", Note: "Production DB"}},
	}
	for _, c := range []struct{ q, want string }{
		{"'prod", "web1,db1"},
		{"'PROD web", "web1"},
		{"'prod 'db", "db1"},
		{"'nothing", ""},
		{"'", "web1,w-pr-od,db1"},
	} {
		var got []string
		for _, h := range Filter(c.q, hosts) {
			got = append(got, h.Name)
		}
		if g := strings.Join(got, ","); g != c.want {
			t.Errorf("%q: got %s, want %s", c.q, g, c.want)
		}
	}
	if ExactQuery("u@web1 -p 22") || !ExactQuery("web 'prod") {
		t.Error("ExactQuery")
	}
}

// TestSavedHostJumpAlias: -J naming a host of the tenant reaches ssh as its
// alias also when the target is a saved host, so a name that another tenant
// has too (no short alias in ssh_config) still resolves.
func TestSavedHostJumpAlias(t *testing.T) {
	e := setup(t)
	if err := config.CreateTenant("other"); err != nil {
		t.Fatal(err)
	}
	for _, tn := range []string{"lab", "other"} {
		if err := AddHost(tn, config.Host{Name: "bastion", Host: "192.0.2.9"}); err != nil {
			t.Fatal(err)
		}
	}
	if err := AddHost("lab", config.Host{Name: "web1", Host: "192.0.2.5"}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		args []string
		want string
	}{
		{[]string{"-J", "bastion"}, "-J lab.bastion -- lab.web1"},
		{[]string{"-Jbastion"}, "-Jlab.bastion -- lab.web1"},
		{[]string{"-J", "user@other.example:2200"}, "-J user@other.example:2200 -- lab.web1"},
	} {
		e.connect("key", "web1", c.args...)
		if argv := strings.Join(e.argv(), " "); !strings.HasSuffix(argv, c.want) {
			t.Errorf("%q: argv %s, want it to end with %q", c.args, argv, c.want)
		}
	}
}

func TestPresetConnections(t *testing.T) {
	e := setup(t)
	f := config.HostsFile{
		Defaults: config.Preset{User: "user", Port: 2222},
		Presets:  map[string]config.Preset{"vpn": {Jump: "gateway"}, "direct": {User: "deploy", Direct: true, Port: 22}},
		Hosts:    []config.Host{{Name: "gateway", Host: "192.0.2.1", Auth: "password"}},
	}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	r := Request{Tenant: "lab", Target: "10.0.0.1", Preset: "vpn", Name: "web"}
	s, res := e.connectReq("key", r)
	if !res.Saved || res.Err != nil || !slices.Equal(s.PasswordHosts(), []string{"gateway"}) {
		t.Fatalf("%+v", res)
	}
	args := strings.Join(e.argv(), " ")
	for _, opt := range []string{"User=user", "Port=2222", "ProxyJump=lab.gateway"} {
		if !strings.Contains(args, opt) {
			t.Errorf("missing %s in %s", opt, args)
		}
	}
	h := hosts(t).Find("web")
	if h == nil || h.Preset != "vpn" || h.User != "" || h.Port != 0 || h.Jump != "" {
		t.Fatalf("stored %+v", h)
	}
	if _, res = e.connectReq("key", r); res.Saved || res.Host != "web" {
		t.Fatal("duplicate host")
	}
	if err := SavePreset("lab", "vpn", nil); err == nil {
		t.Fatal("removed preset in use")
	}
	if err := SavePreset("lab", "", &config.Preset{User: "deploy", Port: 2200}); err != nil {
		t.Fatal(err)
	}
	views, err := Hosts("lab")
	if err != nil || views[1].User != "deploy" || views[1].Port != 2200 || views[1].Jump != "gateway" {
		t.Fatalf("%+v %v", views, err)
	}
	s, err = Prepare(Request{Tenant: "lab", Target: "web", Preset: "direct", Args: []string{"-l", "user", "-p22"}})
	if err != nil || len(s.chain) != 1 || s.chain[0].User != "user" || s.chain[0].Port != 22 || !slices.Contains(s.opts, "ProxyJump=none") || s.Retry().Preset != "direct" {
		t.Fatalf("direct: %v %v", s, err)
	}
	for _, bad := range []Request{{Tenant: "lab", Target: "web", Preset: "missing"}, {Tenant: "lab", Target: "gateway", Preset: "vpn"}} {
		if _, err := Prepare(bad); err == nil {
			t.Fatalf("accepted %+v", bad)
		}
	}
}

func TestPrepareGroup(t *testing.T) {
	setup(t)
	f := config.HostsFile{
		Presets: make(map[string]config.Preset),
		Hosts: []config.Host{
			{Name: "gateway", Host: "192.0.2.1", Auth: "password", Groups: []string{"prod"}},
			{Name: "web", Host: "192.0.2.2", Groups: []string{"web", "prod"}},
			{Name: "db", Host: "192.0.2.3"},
		},
	}
	groups, command := []string{"prod", "web"}, []string{"grep", "--", "-x"}
	for _, jump := range []string{"gateway", "db"} {
		f.Presets["vpn"] = config.Preset{Jump: jump}
		if err := config.SaveHosts("lab", &f); err != nil {
			t.Fatal(err)
		}
		if jobs, _, err := PrepareGroup("lab", "", Selection{}, command); err == nil || len(jobs) > 0 {
			t.Fatal("empty selection must fail")
		}
		jobs, snapshot, err := PrepareGroup("lab", "vpn", Selection{Groups: groups}, command)
		if err == nil {
			remove, err := snapshot()
			if err != nil {
				t.Fatal(err)
			}
			defer remove()
		}
		if err != nil || len(jobs) != 2 || jobs[0].Host != "gateway" || jobs[1].Host != "web" {
			t.Fatalf("got %+v, %v", jobs, err)
		}
		if (jobs[0].Err != nil) != (jump == "gateway") {
			t.Fatalf("jump via %s: %v", jump, jobs[0].Err)
		}
		s := jobs[1].Session
		if jobs[1].Err != nil || s == nil || !slices.Equal(s.command, command) ||
			!slices.Contains(s.opts, "ProxyJump=lab."+jump) || (jump == "gateway") != slices.Contains(s.PasswordHosts(), "gateway") {
			t.Fatalf("web via %s: %+v, %v", jump, s, jobs[1].Err)
		}
	}
}

func TestCopyPasswordBindings(t *testing.T) {
	setup(t)
	const master = "test master phrase"
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "gateway", Host: "192.0.2.1", Auth: "password"},
		{Name: "web", Host: "192.0.2.2", Auth: "password", Jump: "gateway"},
	}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	if err := SetPassword("lab", master, "gateway", "first"); err != nil {
		t.Fatal(err)
	}
	s, err := PrepareCopy(t.Context(), "lab", "", "web")
	if err != nil {
		t.Fatal(err)
	}
	f.Hosts[0].Host, f.Hosts[1].Host = "203.0.113.1", "203.0.113.2"
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	if err := SetPassword("lab", master, "web", "second"); err != nil {
		t.Fatal(err)
	}
	pw, err := s.Passwords(t.Context(), master)
	if err != nil || len(pw) != 1 || pw["gateway"] != "first" {
		t.Fatalf("expected only the original gateway password: %v", err)
	}
}

func TestPresetPasswordBinding(t *testing.T) {
	setup(t)
	const master = "test master phrase"
	if err := AddHost("lab", config.Host{Name: "web", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	if err := SavePreset("lab", "", &config.Preset{User: "user"}); err != nil {
		t.Fatal(err)
	}
	if err := SetPassword("lab", master, "web", "test"); err != nil {
		t.Fatal(err)
	}
	if err := SavePreset("lab", "alt", &config.Preset{User: "deploy"}); err != nil {
		t.Fatal(err)
	}
	s, err := Prepare(Request{Tenant: "lab", Target: "web", Preset: "alt"})
	if err != nil || s.NeedsVault() || !s.changedLogin {
		t.Fatalf("one-off login: %v", err)
	}
	for _, user := range []string{"deploy", "user"} {
		if err := SavePreset("lab", "", &config.Preset{User: user}); err != nil {
			t.Fatal(err)
		}
		pw, err := Passwords("lab", master, []string{"web"})
		if err != nil || (len(pw) > 0) != (user == "user") {
			t.Fatalf("wrong binding for %s: %v", user, err)
		}
	}
}

func TestGatewayAddressAndForeignJump(t *testing.T) {
	e := setup(t)
	f := config.HostsFile{
		Defaults: config.Preset{User: "user", Port: 2200, Identity: "~/.ssh/work", Jump: "gateway"},
		Hosts:    []config.Host{{Name: "gateway", Host: "192.0.2.1"}},
	}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	s, r := e.connect("key", "192.0.2.1")
	if s.Host != "gateway" || r.Saved || len(s.chain) != 1 || !s.chain[0].Direct {
		t.Fatal("gateway was not reused")
	}
	req := Request{Tenant: "lab", Name: "web", Target: "192.0.2.5", Args: []string{"-J", "deploy@192.0.2.9"}}
	_, r = e.connectReq("key", req)
	if !r.Saved || r.JumpSaved == "" {
		t.Fatalf("first connection: %+v", r)
	}
	s, r = e.connectReq("key", req)
	if r.Saved || len(s.chain) != 2 || len(hosts(t).Hosts) != 3 {
		t.Fatal("duplicated route")
	}
	gw := s.chain[1]
	if gw.User != "deploy" || gw.Port != 0 || gw.Identity != "" || gw.Jump != "" {
		t.Fatalf("gateway inherited settings: %+v", gw)
	}
}

func TestLegacyPasswordAfterEdit(t *testing.T) {
	setup(t)
	const master = "test master phrase"
	h := config.Host{Name: "web", Host: "192.0.2.1", Auth: "password", User: "user"}
	if err := AddHost("lab", h); err != nil {
		t.Fatal(err)
	}
	d := &vault.Data{}
	d.Set("lab", "web", "test")
	if err := vault.Save(master, d); err != nil {
		t.Fatal(err)
	}
	if pw, err := Passwords("lab", master, []string{"web"}); err != nil || len(pw) != 1 {
		t.Fatal("legacy password unavailable")
	}
	h.User = "deploy"
	if err := UpdateHost("lab", *hosts(t).Find("web"), h); err != nil {
		t.Fatal(err)
	}
	if pw, err := Passwords("lab", master, []string{"web"}); err != nil || len(pw) != 0 {
		t.Fatal("legacy password reused after login change")
	}
}

func TestSelectionErrorOrder(t *testing.T) {
	f := &config.HostsFile{Hosts: []config.Host{
		{Name: "web1", Groups: []string{"web"}},
		{Name: "db1", Groups: []string{"db"}},
	}}
	sel := Selection{
		Hosts:   []string{"db1", "missing"},
		Groups:  []string{"bad", "web", "other"},
		Require: []string{"red"},
		Exclude: []string{"blue"},
		Pattern: regexp.MustCompile("1"),
	}
	check := func(want string) {
		t.Helper()
		if names, err := sel.names(f, "lab"); names != nil || err == nil || err.Error() != want {
			t.Fatalf("%+v: got %v, %v, want %q", sel, names, err, want)
		}
	}
	check(`"missing" is not a saved host of tenant lab`)
	sel.Hosts = []string{"db1"}
	check("no hosts in the groups bad, other of tenant lab")
	sel.Groups = []string{"web"}
	check(`unknown required group "red" in tenant lab`)
	sel.Require = nil
	check(`unknown excluded group "blue" in tenant lab`)
	sel.Hosts = []string{"web1"}
	sel.Exclude = []string{"db"}
	check("no hosts match the filters in tenant lab")
	sel.Exclude = nil
	check("no hosts match --regex in tenant lab")
	sel.Pattern = nil
	sel.Hosts = []string{"db1"}
	check("no hosts in the groups web of tenant lab")
}

func TestDoctor(t *testing.T) {
	setup(t)
	t.Setenv("PATH", paths.Home())
	if err := os.WriteFile(SSHProg, []byte("#!/bin/sh\necho other\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	self, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	self, err = filepath.EvalSymlinks(self)
	if err != nil {
		t.Fatal(err)
	}
	binary := Check{"binary", true, self}
	if w := writableBy(self); w != "" {
		binary = Check{"binary", false, self + " is " + w + "; a replaced sx would see master passwords"}
	}
	want := []Check{
		{"ssh", false, "unknown ssh version: other"},
		{"include", false, "~/.ssh/config does not include sx hosts (ctrl+x); sx uses ssh -F"},
		{"ssh_config", true, "~/cfg/sx/ssh_config"},
		{"permissions", true, "no group/other access"},
		binary,
	}
	if got := Doctor(); !slices.Equal(got, want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
	if _, err := AddInclude(); err != nil {
		t.Fatal(err)
	}
	want[1] = Check{"include", true, "~/.ssh/config includes ~/cfg/sx/ssh_config"}
	for _, c := range []struct {
		version string
		check   Check
	}{
		{"OpenSSH_8.3", Check{"ssh", false, "OpenSSH_8.3 (8.4+ needed for stored passwords)"}},
		{"OpenSSH_8.4", Check{"ssh", true, "OpenSSH_8.4"}},
		{"OpenSSH_9.0", Check{"ssh", true, "OpenSSH_9.0"}},
	} {
		if err := os.WriteFile(SSHProg, []byte("#!/bin/sh\necho "+c.version+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		want[0] = c.check
		if got := Doctor(); !slices.Equal(got, want) {
			t.Fatalf("got %+v, want %+v", got, want)
		}
	}
}

func TestDoctorSSHError(t *testing.T) {
	setup(t)
	t.Setenv("PATH", t.TempDir())
	if c := Doctor()[0]; c.OK || !strings.HasPrefix(c.Detail, "ssh not found: ") {
		t.Errorf("missing ssh: %+v", c)
	}
	t.Setenv("PATH", paths.Home())
	if err := os.WriteFile(SSHProg, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	if c, want := Doctor()[0], (Check{"ssh", false, "ssh -V failed: exit status 1"}); c != want {
		t.Errorf("failing ssh: got %+v, want %+v", c, want)
	}
}

func TestDoctorBrokenTenant(t *testing.T) {
	setup(t)
	t.Setenv("PATH", t.TempDir())
	if err := os.Mkdir(paths.TenantDir("empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	file := paths.HostsFile("lab")
	if err := os.WriteFile(file, []byte("version: 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(paths.GlobalConfig(), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{paths.GlobalConfig(), file} {
		if err := os.Chmod(p, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	const mode = " has mode 644, expected no group/other access"
	want := []Check{
		{"ssh_config", false, "ssh_config generated without broken tenants: [tenant lab: " + file + ": unsupported version 2]"},
		{"permissions", false, paths.GlobalConfig() + mode + "; " + file + mode},
	}
	if got := Doctor(); len(got) < 4 || !slices.Equal(got[2:4], want) {
		t.Fatalf("got %+v, want %+v", got, want)
	}
}
