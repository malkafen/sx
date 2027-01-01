package app

import (
	"errors"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/askpass"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/history"
	"github.com/malkafen/sx/internal/paths"
)

func nextEvent(t *testing.T, s *Session) Event {
	t.Helper()
	select {
	case ev := <-s.Events():
		return ev
	case <-time.After(10 * time.Second):
		t.Fatal("waiting for session event")
		return Event{}
	}
}

func shareConnection(t *testing.T) {
	t.Helper()
	old := ShareConnection
	ShareConnection = true
	t.Cleanup(func() { ShareConnection = old })
}

func TestStartCleanup(t *testing.T) {
	e := setup(t)
	shareConnection(t)
	// A long test directory would disable ControlMaster on macOS.
	dir, err := os.MkdirTemp("/tmp", "sx-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	t.Setenv("XDG_RUNTIME_DIR", dir)
	t.Setenv("FAKE_MODE", "ask")
	t.Setenv("FAKE_PW", "typed")
	t.Setenv("FAKE_CONTROLPATH", "none")
	t.Setenv("FAKE_G_FAIL", "")
	if err := AddHost("lab", config.Host{Name: "example.com", Host: "192.0.2.1"}); err != nil {
		t.Fatal(err)
	}
	writeFile(t, paths.UserSSHConfig(), "Include "+paths.GeneratedSSHConfig()+"\n")
	start := func() (*Session, error) {
		t.Helper()
		s, err := Prepare(Request{Tenant: "lab", Target: "user@example.com"})
		if err != nil {
			t.Fatal(err)
		}
		creds := []askpass.Cred{{User: "deploy", HostName: "192.0.2.1", Password: "test"}}
		s.creds = creds
		err = s.Start(24, 80)
		if len(s.creds) != 0 || creds[0].Password != "" {
			t.Error("Start retained credentials")
		}
		return s, err
	}
	checkFiles := func() {
		t.Helper()
		noPrivateConfig(t)
		if logs, err := filepath.Glob(filepath.Join(paths.RuntimeDir(), "ssh-*.log")); err != nil || len(logs) != 0 {
			t.Errorf("remaining logs %v, %v", logs, err)
		}
	}

	prog := SSHProg
	SSHProg = filepath.Join(dir, "missing")
	if _, err := start(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("missing ssh: %v", err)
	}
	checkFiles()
	SSHProg = prog

	s, err := start()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { s.Close(); s.Finish() }()
	p := nextEvent(t, s).Prompt
	if p == nil {
		t.Fatal("expected password prompt")
	}
	args := e.argv()
	if !s.ownMux || s.mux == "" || !hasOpt(args, "ControlPath", s.mux) ||
		!hasOpt(args, "ControlMaster", "auto") || !hasOpt(args, "ControlPersist", "no") {
		t.Fatalf("ControlMaster arguments %q", args)
	}
	socket, err := net.Listen("unix", s.mux)
	if err != nil {
		t.Fatal(err)
	}
	defer socket.Close()
	for _, opt := range []string{"-E", "-F"} {
		i := slices.Index(args, opt)
		if i < 0 || i+1 >= len(args) || !strings.HasPrefix(args[i+1], paths.RuntimeDir()+"/ssh-") {
			t.Fatalf("missing private %s path in %q", opt, args)
		}
		if _, err := os.Stat(args[i+1]); err != nil {
			t.Fatal(err)
		}
	}
	p.Answer("typed")
	if ev := nextEvent(t, s); ev != (Event{Authed: true}) {
		t.Fatalf("expected authentication, got %+v", ev)
	}
	if name, err := s.SaveAddress(); name == "" || err != nil {
		t.Fatalf("SaveAddress: %q, %v", name, err)
	}
	if ev := nextEvent(t, s); ev != (Event{Exited: true}) {
		t.Fatalf("expected exit, got %+v", ev)
	}
	if _, err := os.Stat(s.mux); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("own socket after exit: %v", err)
	}
	checkFiles()
	if r := s.Finish(); !r.Authed || !r.Saved || r.Err != nil {
		t.Fatalf("Finish: %+v", r)
	}
}

func TestShareConnectionProbe(t *testing.T) {
	e := setup(t)
	shareConnection(t)
	path := filepath.Join(t.TempDir(), "cm")
	writeFile(t, path, "")
	t.Setenv("FAKE_CONTROLPATH", path)
	for _, tc := range []struct{ fail, mux string }{{"", path}, {"1", ""}} {
		t.Setenv("FAKE_G_FAIL", tc.fail)
		s, r := e.connect("refused", "192.0.2.1")
		if r.Err != nil || r.Code != 255 || s.ownMux || s.mux != tc.mux {
			t.Errorf("probe failure %q: mux %q, result %+v", tc.fail, s.mux, r)
		}
		for _, arg := range e.argv() {
			if strings.HasPrefix(arg, "Control") {
				t.Errorf("probe failure %q: unexpected %s", tc.fail, arg)
			}
		}
		if _, err := os.Stat(path); err != nil {
			t.Error(err)
		}
	}
}

func TestAsk(t *testing.T) {
	for _, tc := range []struct {
		kind, text, want, action, answer string
		ok                               bool
	}{
		{"none", "Touch key", PromptNotice, "", "", true},
		{"confirm", "Continue (yes/no)?", PromptConfirm, "answer", "yes", true},
		{"", "Continue (yes/no)?", PromptYesNo, "refuse", "", false},
		{"", "Password:", PromptSecret, "exit", "", false},
	} {
		t.Run(tc.want, func(t *testing.T) {
			s := &Session{events: make(chan Event), stop: make(chan struct{})}
			done := make(chan struct{})
			go func() {
				defer close(done)
				answer, ok, handled := s.ask(askpass.Prompt{Kind: tc.kind, Text: tc.text + " \r\n"})
				if !handled || ok != tc.ok || answer != tc.answer {
					t.Errorf("ask returned %q, %t, %t", answer, ok, handled)
				}
			}()
			p := nextEvent(t, s).Prompt
			if p == nil || p.Kind != tc.want || p.Text != tc.text {
				t.Fatalf("prompt %+v", p)
			}
			switch tc.action {
			case "answer":
				p.Answer("yes")
			case "refuse":
				p.Refuse()
			case "exit":
				close(s.stop)
			}
			select {
			case <-done:
			case <-time.After(10 * time.Second):
				t.Fatal("ask blocked")
			}
		})
	}
}

func TestCancelAtPrompt(t *testing.T) {
	e := setup(t)
	e.onStart = func(s *Session) {
		e.answer = func(*Prompt) { s.Cancel() }
	}
	_, r := e.connect("ask", "192.0.2.1", "-v")
	if !r.Cancelled || r.Authed || r.Saved || r.Err != nil || len(hosts(t).Hosts) != 0 {
		t.Fatalf("cancelled login: %+v", r)
	}
}

func TestFinishWithoutAuth(t *testing.T) {
	e := setup(t)
	for _, tc := range []struct {
		mode string
		code int
	}{
		{"exit0", 0},
		{"refused", 255},
	} {
		_, r := e.connect(tc.mode, "192.0.2.1")
		if r.Code != tc.code || r.Authed || r.Lost() || r.Saved || r.Err != nil || len(hosts(t).Hosts) != 0 {
			t.Errorf("%s: %+v", tc.mode, r)
		}
	}
}

func TestFinishGroupsOnce(t *testing.T) {
	e := setup(t)
	h := config.Host{Name: "web", Host: "192.0.2.1", Groups: []string{"web"}}
	if err := AddHost("lab", h); err != nil {
		t.Fatal(err)
	}
	e.onStart = func(s *Session) {
		if ev := nextEvent(t, s); !ev.Authed {
			t.Fatalf("expected login, got %+v", ev)
		}
		if name, err := s.SaveAddress(); name != "" || err != nil {
			t.Fatalf("SaveAddress: %q, %v", name, err)
		}
		if got := hosts(t).Find("web"); got == nil || !slices.Equal(got.Groups, []string{"web", "ops"}) {
			t.Fatalf("after login: %+v", got)
		}
		if err := UpdateHost("lab", *hosts(t).Find("web"), h); err != nil {
			t.Fatal(err)
		}
	}
	s, r := e.connectReq("key", Request{Tenant: "lab", Target: "web", Groups: []string{"web", "ops"}})
	if !r.Authed || r.Err != nil || !slices.Equal(r.GroupsAdded, []string{"ops"}) || !reflect.DeepEqual(s.Finish(), r) {
		t.Fatalf("Finish: %+v", r)
	}
	if got := hosts(t).Find("web"); got == nil || !slices.Equal(got.Groups, h.Groups) || len(history.Read("lab")) != 1 {
		t.Fatalf("after Finish: %+v, history %+v", got, history.Read("lab"))
	}
}

func TestHostAddedDuringLogin(t *testing.T) {
	for _, tc := range []struct{ name, mode, existing string }{
		{"", "key", ""},
		{"mine", "key", "web"},
		{"mine", "exit0", "web"},
	} {
		t.Run(tc.mode+tc.name, func(t *testing.T) {
			e := setup(t)
			e.onStart = func(s *Session) {
				if err := AddHost("lab", config.Host{Name: "web", Host: "192.0.2.1"}); err != nil {
					t.Fatal(err)
				}
				if tc.mode != "key" {
					return
				}
				if ev := nextEvent(t, s); !ev.Authed {
					t.Fatalf("expected login, got %+v", ev)
				}
				if name, err := s.SaveAddress(); name != "" || err != nil || s.Host != "web" {
					t.Fatalf("SaveAddress: %q, %v, host %q", name, err, s.Host)
				}
			}
			r := Request{Tenant: "lab", Target: "192.0.2.1", Name: tc.name, Groups: []string{"ops"}}
			if tc.mode != "key" {
				r.Args = []string{"-v"} // the login is judged by the exit code
			}
			s, res := e.connectReq(tc.mode, r)
			f := hosts(t)
			if !res.Authed || res.Err != nil || res.Host != "web" || res.Saved || s.Existing != tc.existing ||
				!slices.Equal(res.GroupsAdded, []string{"ops"}) || len(f.Hosts) != 1 || !f.Hosts[0].InGroup("ops") {
				t.Fatalf("result %+v, existing %q, hosts %+v", res, s.Existing, f.Hosts)
			}
		})
	}
}

func TestGroupsAfterFailedSave(t *testing.T) {
	e := setup(t)
	f := &config.HostsFile{Presets: map[string]config.Preset{"p": {}}}
	if err := config.SaveHosts("lab", f); err != nil {
		t.Fatal(err)
	}
	e.onStart = func(s *Session) {
		if ev := nextEvent(t, s); !ev.Authed {
			t.Fatalf("expected login, got %+v", ev)
		}
		if err := config.SaveHosts("lab", &config.HostsFile{}); err != nil {
			t.Fatal(err)
		}
		if name, err := s.SaveAddress(); name != "" || err == nil {
			t.Fatalf("SaveAddress without the preset: %q, %v", name, err)
		}
		f.Hosts = []config.Host{{Name: "web", Host: "192.0.2.1", Preset: "p"}}
		if err := config.SaveHosts("lab", f); err != nil {
			t.Fatal(err)
		}
	}
	_, res := e.connectReq("key", Request{Tenant: "lab", Target: "192.0.2.1", Preset: "p", Groups: []string{"ops"}})
	if h := hosts(t).Find("web"); res.Err != nil || res.Saved || res.Host != "web" ||
		!slices.Equal(res.GroupsAdded, []string{"ops"}) || h == nil || !h.InGroup("ops") {
		t.Fatalf("result %+v, host %+v", res, h)
	}
}

func TestJumpNotReportedWithoutSave(t *testing.T) {
	e := setup(t)
	r := Request{Tenant: "lab", Target: "192.0.2.1", Groups: []string{"bad/group"}, Args: []string{"-J", "192.0.2.2"}}
	_, res := e.connectReq("key", r)
	if !res.Authed || res.Saved || res.Host != "" || res.JumpSaved != "" || res.Err == nil ||
		!strings.HasPrefix(res.Err.Error(), "connected, but not saved: ") || len(hosts(t).Hosts) != 0 {
		t.Fatalf("result %+v, hosts %+v", res, hosts(t).Hosts)
	}
}

func TestFinishBrokenInventory(t *testing.T) {
	for _, tc := range []struct{ target, prefix string }{
		{"192.0.2.2", "connected, but not saved: "},
		{"web", "groups not added: "},
	} {
		t.Run(tc.target, func(t *testing.T) {
			e := setup(t)
			if err := AddHost("lab", config.Host{Name: "web", Host: "192.0.2.1"}); err != nil {
				t.Fatal(err)
			}
			e.onStart = func(*Session) { writeFile(t, paths.HostsFile("lab"), "version: 2\n") }
			_, r := e.connectReq("key", Request{Tenant: "lab", Target: tc.target, Groups: []string{"ops"}})
			if !r.Authed || r.Saved || len(r.GroupsAdded) != 0 || r.Err == nil || !strings.HasPrefix(r.Err.Error(), tc.prefix) {
				t.Fatalf("Finish: %+v", r)
			}
		})
	}
}

func TestLocalExitStatus(t *testing.T) {
	e := setup(t)
	sh := filepath.Join(t.TempDir(), "sh")
	t.Setenv("SHELL", sh)
	for _, code := range []int{254, 255} {
		script := fmt.Sprintf("#!/bin/sh\nexit %d\n", code)
		if err := os.WriteFile(sh, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
		_, r := e.connectReq("", Request{Tenant: "lab", Local: true})
		if !r.Authed || r.Code != code || r.Lost() {
			t.Errorf("local exit %d: code %d, authed %v, lost %v", code, r.Code, r.Authed, r.Lost())
		}
	}

	_, r := e.connect("drop", "user@example.com")
	if !r.Lost() {
		t.Errorf("expected a dropped SSH connection, got code %d, authed %v", r.Code, r.Authed)
	}
}
