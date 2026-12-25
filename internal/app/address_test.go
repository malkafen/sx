package app

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
)

func TestDraftHost(t *testing.T) {
	setup(t)
	if err := AddHost("lab", config.Host{Name: "gate", Host: "192.0.2.1", User: "user"}); err != nil {
		t.Fatal(err)
	}
	args := strings.Fields("@vpn -nweb +web,ops -l deploy -p2222 -ikey -J user@192.0.2.1 -- echo @other")
	h, err := DraftHost("lab", "user@example.com:2200", args)
	want := config.Host{Name: "web", Host: "example.com", User: "deploy", Port: 2222, Identity: "key",
		Preset: "vpn", Jump: "gate", Groups: []string{"web", "ops"}}
	if err != nil || !reflect.DeepEqual(h, want) {
		t.Fatalf("draft %+v, %v, want %+v", h, err, want)
	}
	h, err = DraftHost("lab", "example.com", []string{"-Jnone"})
	if err != nil || !h.Direct || h.Jump != "" || len(hosts(t).Hosts) != 1 {
		t.Fatalf("direct draft %+v, %v", h, err)
	}
}

func TestDraftHostErrors(t *testing.T) {
	setup(t)
	for _, tc := range []struct{ args, want string }{
		{"@", "use one @preset"},
		{"@vpn +web @other", "use one @preset"},
		{"-n", "-n needs a name"},
		{"-n .web", `invalid host name ".web": use [A-Za-z0-9._-], must not start with '.'`},
		{"+web,bad/group", `invalid group "bad/group": use [A-Za-z0-9_.-], up to 32 chars`},
		{"-vp 2222", "the form accepts only SSH options -l, -p, -i and -J"},
		{"-i key -iother", "use -i once in the form"},
		{"-p22 -p 2222", "use -p once in the form"},
		{"-J 192.0.2.1", "save the jump host first"},
		{"-l", "option -l needs a value"},
	} {
		if _, err := DraftHost("lab", "example.com", strings.Fields(tc.args)); err == nil || err.Error() != tc.want {
			t.Errorf("%s: got %v, want %q", tc.args, err, tc.want)
		}
	}
}

func TestAddressOptions(t *testing.T) {
	setup(t)
	f := &config.HostsFile{Hosts: []config.Host{{Name: "gate", Host: "192.0.2.1"}}}
	for _, tc := range []struct{ jump, want string }{
		{"-Jgate", "-Jlab.gate"},
		{"-J gate", "-J lab.gate"},
		{"-vJgate", "-v -Jlab.gate"},
	} {
		args := strings.Fields("-vp 2222 -p22 -ldeploy -l user -o ConnectTimeout=5 " + tc.jump)
		a, out, err := parseAdhoc(f, "lab", "user@example.com:2200", args)
		want := "-v -p 2222 -p 22 -l deploy -l user -o ConnectTimeout=5 " + tc.want
		if err != nil || a.port != 2222 || a.user != "deploy" || a.jump != "gate" || !slices.Equal(out, strings.Fields(want)) {
			t.Errorf("%s: address %+v, options %q, %v", tc.jump, a, out, err)
		}
	}
	for _, tc := range []struct{ args, want string }{
		{"-p0", `invalid port "0"`},
		{"-vp 65536", `invalid port "65536"`},
		{"-p22 -p bad", `invalid port "bad"`},
		{"-vo User=deploy", `ssh option "User" is not allowed`},
		{"-vJ", "option -J needs a value"},
		{"-Jgate -J none", "use -J once"},
		{"-J none -Jgate", "use -J once"},
		{"-J192.0.2.2 -vJ gate", "use -J once"},
		{"-Jgate,,192.0.2.2", `invalid jump ""`},
		{"-J user@192.0.2.1:0,gate", `invalid jump "user@192.0.2.1:0"`},
	} {
		_, _, err := parseAdhoc(f, "lab", "example.com", strings.Fields(tc.args))
		if err == nil || err.Error() != tc.want {
			t.Errorf("%s: got %v, want %q", tc.args, err, tc.want)
		}
	}
}

func TestPrepareLoginOverride(t *testing.T) {
	e := setup(t)
	f := config.HostsFile{Hosts: []config.Host{
		{Name: "gate", Host: "192.0.2.1", User: "user", Auth: "password"},
		{Name: "web", Host: "192.0.2.2", User: "user", Auth: "password", Jump: "gate"},
	}}
	if err := config.SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		req  Request
		want string
	}{
		{Request{Target: "gate", Args: []string{"-Jweb"}}, "host gate: jump loop via web"},
		{Request{Target: "web", Preset: "missing"}, `unknown preset "missing"`},
		{Request{Target: "example.com", SavedOnly: true}, `"example.com" is not a saved host of tenant lab`},
	} {
		tc.req.Tenant = "lab"
		if _, err := Prepare(tc.req); err == nil || err.Error() != tc.want {
			t.Errorf("%+v: got %v, want %q", tc.req, err, tc.want)
		}
	}
	for _, args := range []string{"-l deploy", "-p2222"} {
		s, r := e.connect("password", "web", strings.Fields(args)...)
		if !slices.Equal(s.PasswordHosts(), []string{"gate"}) || !r.Authed || r.ManualPassword || r.Err != nil ||
			!hasOpt(e.argv(), "PreferredAuthentications", "publickey,keyboard-interactive,password") {
			t.Errorf("%s: password hosts %v, result %+v, args %q", args, s.PasswordHosts(), r, e.argv())
		}
	}
}
