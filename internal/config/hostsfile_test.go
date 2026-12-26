package config

import (
	"errors"
	"os"
	"reflect"
	"slices"
	"strings"
	"syscall"
	"testing"

	"github.com/malkafen/sx/internal/paths"
)

func TestHostsFileValidationOrder(t *testing.T) {
	web := Host{Name: "web", Host: "example.com"}
	bad := Host{Name: "web"}
	unknown := Host{Name: "web", Host: "example.com", Preset: "gone"}
	missing := Host{Name: "app", Host: "192.0.2.1", Jump: "gone"}
	gate := Host{Name: "gate", Host: "192.0.2.2", Jump: "gate"}
	policy := &Policy{Hosts: map[string]Rule{"absent": {Mode: ModeDeny}}}
	for _, tc := range []struct {
		name string
		file HostsFile
		want string
	}{
		{"defaults", HostsFile{Defaults: Preset{Port: -1}, Presets: map[string]Preset{"!": {}}},
			"preset defaults: invalid port -1"},
		{"default jump", HostsFile{Defaults: Preset{Jump: "gone"}, Hosts: []Host{bad}},
			`preset defaults: jump host "gone" not found in tenant`},
		{"preset name", HostsFile{Presets: map[string]Preset{"!": {Port: -1}}, Hosts: []Host{bad}},
			`invalid preset name "!"`},
		{"preset settings", HostsFile{Presets: map[string]Preset{"lab": {User: "-bad"}}, Hosts: []Host{unknown}},
			`preset lab: invalid user "-bad"`},
		{"preset jump", HostsFile{Presets: map[string]Preset{"lab": {Jump: "gone"}}, Hosts: []Host{bad}},
			`preset lab: jump host "gone" not found in tenant`},
		{"unknown before host", HostsFile{Hosts: []Host{{Name: "web", Preset: "gone"}}},
			`host web: unknown preset "gone"`},
		{"unknown before duplicate", HostsFile{Hosts: []Host{web, unknown}},
			`host web: unknown preset "gone"`},
		{"host before duplicate", HostsFile{Hosts: []Host{web, bad}},
			`host web: invalid address ""`},
		{"file order", HostsFile{Hosts: []Host{bad, unknown}},
			`host web: invalid address ""`},
		{"duplicate before next host", HostsFile{Hosts: []Host{web, web, unknown}},
			`duplicate host "web"`},
		{"duplicate before chain", HostsFile{Hosts: []Host{missing, web, web}},
			`duplicate host "web"`},
		{"missing jump", HostsFile{Hosts: []Host{missing, gate}, Policy: policy},
			`host app: jump host "gone" not found in tenant`},
		{"loop", HostsFile{Hosts: []Host{{Name: "web", Host: "h", Jump: "gate"}, gate}, Policy: policy},
			"host web: jump loop via gate"},
		{"policy", HostsFile{Hosts: []Host{web}, Policy: policy},
			`policy: host "absent" not found in tenant`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkError(t, tc.file.Validate(), tc.want)
		})
	}
}

func TestJumpChain(t *testing.T) {
	f := HostsFile{
		Defaults: Preset{User: "user", Jump: "gate"},
		Presets:  map[string]Preset{"lab": {Jump: "proxy", User: "deploy"}},
		Hosts: []Host{
			{Name: "gate", Host: "192.0.2.1"},
			{Name: "proxy", Host: "192.0.2.2"},
			{Name: "web", Host: "example.com", Preset: "lab"},
		},
	}
	want := []*Host{
		{Name: "web", Host: "example.com", Preset: "lab", User: "deploy", Jump: "proxy"},
		{Name: "proxy", Host: "192.0.2.2", User: "user", Jump: "gate"},
		{Name: "gate", Host: "192.0.2.1", User: "user", Direct: true},
	}
	got, err := f.Chain("web")
	if err != nil || len(got) != len(want) {
		t.Fatalf("Chain returned %d hosts, %v", len(got), err)
	}
	for i, h := range got {
		if !reflect.DeepEqual(h, want[i]) {
			t.Errorf("hop %d = %+v, want %+v", i, h, want[i])
		}
	}
	if f.Hosts[2].Jump != "" || f.Hosts[1].User != "" || f.Hosts[0].Direct {
		t.Fatal("Chain changed the stored hosts")
	}
}

func TestChainErrors(t *testing.T) {
	for _, tc := range []struct {
		name, jump, want string
		notFound         bool
	}{
		{"absent", "", `host "absent": not found`, true},
		{"web", "gone", `host web: jump host "gone" not found in tenant`, false},
		{"web", "proxy", "host web: jump loop via proxy", false},
	} {
		t.Run(tc.name+"/"+tc.jump, func(t *testing.T) {
			f := HostsFile{Hosts: []Host{
				{Name: "web", Host: "example.com", Jump: "proxy"},
				{Name: "proxy", Host: "192.0.2.1", Jump: "gate"},
				{Name: "gate", Host: "192.0.2.2", Jump: tc.jump},
			}}
			got, err := f.Chain(tc.name)
			checkError(t, err, tc.want)
			if got != nil || errors.Is(err, ErrNotFound) != tc.notFound {
				t.Errorf("chain = %v, ErrNotFound = %v", got, errors.Is(err, ErrNotFound))
			}
		})
	}
}

func TestUpsert(t *testing.T) {
	a := Host{Name: "web", Host: "example.com"}
	b := Host{Name: "gate", Host: "192.0.2.1", User: "user"}
	c := Host{Name: "db", Host: "192.0.2.2"}
	f := HostsFile{Hosts: []Host{a, b, c}}
	updated := Host{Name: "gate", Host: "192.0.2.3", Port: 2222}
	f.Upsert(updated)
	if !reflect.DeepEqual(f.Hosts, []Host{a, updated, c}) {
		t.Fatalf("after update: %+v", f.Hosts)
	}
	added := Host{Name: "app", Host: "192.0.2.4"}
	f.Upsert(added)
	if !reflect.DeepEqual(f.Hosts, []Host{a, updated, c, added}) {
		t.Fatalf("after insert: %+v", f.Hosts)
	}
}

func viaGateway(name string) HostsFile {
	return HostsFile{
		Version:  1,
		Defaults: Preset{Jump: name, User: "user"},
		Presets:  map[string]Preset{"lab": {Jump: name, Port: 2222}, "other": {Jump: "db"}},
		Hosts: []Host{
			{Name: "web", Host: "example.com", Jump: name},
			{Name: name, Host: "192.0.2.1"},
			{Name: "app", Host: "192.0.2.2", Jump: "db"},
			{Name: "db", Host: "192.0.2.3", Jump: name},
		},
		Policy: &Policy{Hosts: map[string]Rule{name: {Mode: ModeDeny}, "web": {Mode: ModeReadonly}}},
	}
}

func TestUsedAsJump(t *testing.T) {
	f := viaGateway("gate")
	want := []string{"tenant defaults", "preset lab", "web", "db"}
	if got := f.UsedAsJump("gate"); !slices.Equal(got, want) {
		t.Errorf("UsedAsJump(gate) = %q, want %q", got, want)
	}
	if got := f.UsedAsJump("web"); len(got) != 0 {
		t.Errorf("UsedAsJump(web) = %q, want none", got)
	}
}

func TestRemove(t *testing.T) {
	web := Host{Name: "web", Host: "example.com"}
	db := Host{Name: "db", Host: "192.0.2.1"}
	app := Host{Name: "app", Host: "192.0.2.2"}
	f := HostsFile{
		Hosts:  []Host{web, db, app},
		Policy: &Policy{Hosts: map[string]Rule{"web": {Mode: ModeReadonly}, "db": {Mode: ModeDeny}}},
	}
	want := HostsFile{
		Hosts:  []Host{web, app},
		Policy: &Policy{Hosts: map[string]Rule{"web": {Mode: ModeReadonly}}},
	}
	if !f.Remove("db") || !reflect.DeepEqual(f, want) {
		t.Fatalf("remove db: %+v, policy %+v", f, f.Policy)
	}
	if f.Remove("db") || !reflect.DeepEqual(f, want) {
		t.Fatalf("absent: %+v, policy %+v", f, f.Policy)
	}
}

func TestReplaceReferences(t *testing.T) {
	for _, name := range []string{"edge", "gate"} {
		t.Run(name, func(t *testing.T) {
			f := viaGateway("gate")
			h := Host{Name: name, Host: "192.0.2.4", Jump: "gate", User: "deploy"}
			if err := f.Replace("gate", h); err != nil {
				t.Fatal(err)
			}
			want := viaGateway(name)
			want.Hosts[1] = Host{Name: name, Host: "192.0.2.4", Jump: name, User: "deploy"}
			if !reflect.DeepEqual(f, want) {
				t.Errorf("got %+v, policy %+v; want %+v, policy %+v", f, f.Policy, want, want.Policy)
			}
		})
	}
}

func TestReplaceErrors(t *testing.T) {
	for _, tc := range []struct {
		old, want string
		notFound  bool
	}{
		{"absent", `host "absent": not found`, true},
		{"gate", `host "web" already exists`, false},
	} {
		t.Run(tc.old, func(t *testing.T) {
			f := viaGateway("gate")
			err := f.Replace(tc.old, Host{Name: "web", Host: "192.0.2.4", Jump: tc.old})
			checkError(t, err, tc.want)
			if errors.Is(err, ErrNotFound) != tc.notFound {
				t.Errorf("ErrNotFound = %v", errors.Is(err, ErrNotFound))
			}
			if !reflect.DeepEqual(f, viaGateway("gate")) {
				t.Errorf("changed on error: %+v, policy %+v", f, f.Policy)
			}
		})
	}
}

func TestFreeName(t *testing.T) {
	long := strings.Repeat("a", 56)
	f := HostsFile{Hosts: []Host{{Name: "host"}, {Name: "web"}, {Name: "web-2"}, {Name: "web-4"}, {Name: long}}}
	for _, tc := range []struct{ base, want string }{
		{"", "host-2"},
		{"...---", "host-2"},
		{"..host:_test--", "host-_test"},
		{"-web.", "web-3"},
		{long + "more", long + "-2"},
		{strings.Repeat("b", 80), strings.Repeat("b", 56)},
	} {
		if got := f.FreeName(tc.base); got != tc.want {
			t.Errorf("FreeName(%q) = %q, want %q", tc.base, got, tc.want)
		}
	}
}

func TestLoadHosts(t *testing.T) {
	for _, tc := range []struct {
		name, data string
		want       *HostsFile
		message    string
	}{
		{"absent", "", &HostsFile{Version: 1}, ""},
		{"zero", "version: 0\nhosts: [{name: web, host: example.com}]\n",
			&HostsFile{Version: 1, Hosts: []Host{{Name: "web", Host: "example.com"}}}, ""},
		{"unsupported", "version: 2\nhosts: [{name: web}]\n", nil, "unsupported version 2"},
		{"broken", "hosts: [\n", nil, "yaml: line 1: did not find expected node content"},
		{"invalid", "version: 1\nhosts: [{name: web}]\n", nil, `host web: invalid address ""`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			configHome(t)
			path := paths.HostsFile("lab")
			if tc.data != "" {
				writeFile(t, path, tc.data)
			}
			got, err := LoadHosts("lab")
			if tc.message != "" {
				checkError(t, err, path+": "+tc.message)
			} else if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
			if tc.data == "" {
				checkMissing(t, path)
			}
		})
	}
}

func TestLoadHostsReadError(t *testing.T) {
	configHome(t)
	path := paths.HostsFile("lab")
	if err := os.MkdirAll(path, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, err := LoadHosts("lab"); got != nil || !errors.Is(err, syscall.EISDIR) {
		t.Errorf("LoadHosts = %+v, %v, want nil and EISDIR", got, err)
	}
}

func TestSaveHosts(t *testing.T) {
	configHome(t)
	app := Host{Name: "app", Host: "192.0.2.2", User: "deploy"}
	db := Host{Name: "db", Host: "192.0.2.1"}
	web := Host{Name: "web", Host: "example.com", Port: 2222}
	f := HostsFile{Version: 2, Hosts: []Host{web, app, db}}
	if err := SaveHosts("lab", &f); err != nil {
		t.Fatal(err)
	}
	if f.Version != 1 || !reflect.DeepEqual(f.Hosts, []Host{app, db, web}) {
		t.Errorf("saved file in memory: %+v", f)
	}
	checkFile(t, paths.HostsFile("lab"), `# sx hosts for tenant lab. Secrets are never stored here.
version: 1
hosts:
    - name: app
      host: 192.0.2.2
      user: deploy
    - name: db
      host: 192.0.2.1
    - name: web
      host: example.com
      port: 2222
`)
}

func TestSaveInvalidHosts(t *testing.T) {
	configHome(t)
	path := paths.HostsFile("lab")
	f := HostsFile{Version: 2, Hosts: []Host{{Name: "web"}, {Name: "app", Host: "example.com"}}}
	const want = `host web: invalid address ""`
	checkError(t, SaveHosts("lab", &f), want)
	checkMissing(t, path)
	writeFile(t, path, "version: 1\n")
	checkError(t, SaveHosts("lab", &f), want)
	checkFile(t, path, "version: 1\n")
	if f.Version != 2 || f.Hosts[0].Name != "web" {
		t.Errorf("invalid file changed in memory: %+v", f)
	}
}

func TestLoadHostsRejectsFractionalNumbers(t *testing.T) {
	configHome(t)
	for _, data := range []string{
		"version: 1.9",
		"hosts: [{name: web, host: example.com, port: 22.9}]",
		"hosts: [{name: web, host: example.com, port: -0.5}]",
		"defaults: {port: 2.5}",
		"presets: {proxy: {port: 22.99}}",
		"number: &n 1.9\nversion: *n",
		"values: &v {port: 22.5}\nhosts: [{name: web, host: example.com, <<: *v}]",
	} {
		writeFile(t, paths.HostsFile("lab"), data+"\n")
		if f, err := LoadHosts("lab"); err == nil || f != nil {
			t.Errorf("accepted %q: %+v, %v", data, f, err)
		}
	}
}

func TestLoadHostsIntegerAliases(t *testing.T) {
	configHome(t)
	data := "version: 1\nnumber: &n 2222\ndefaults: {port: *n}\nhosts: [{name: web, host: example.com, port: *n, options: {ConnectTimeout: 1.5}}]\n"
	writeFile(t, paths.HostsFile("lab"), data)
	f, err := LoadHosts("lab")
	if err != nil {
		t.Fatal(err)
	}
	if f.Defaults.Port != 2222 || f.Hosts[0].Port != 2222 || f.Hosts[0].Options["ConnectTimeout"] != "1.5" {
		t.Errorf("loaded %+v", f)
	}
}

func TestHostsFileMapValidationOrder(t *testing.T) {
	for _, tc := range []struct {
		name string
		file HostsFile
		want string
	}{
		{"options", HostsFile{Hosts: []Host{{Name: "web", Host: "example.com", Options: map[string]string{"BadZ": "yes", "BadA": "no"}}}}, `host web: ssh option "BadA" is not allowed`},
		{"presets", HostsFile{Presets: map[string]Preset{"z": {Port: -1}, "a": {Port: -1}}}, "preset a: invalid port -1"},
		{"groups", HostsFile{Policy: &Policy{Groups: map[string]Rule{"z!": {}, "a!": {}}}}, `policy: invalid group "a!"`},
		{"hosts", HostsFile{Policy: &Policy{Hosts: map[string]Rule{"z": {}, "a": {}}}}, `policy: host "a" not found in tenant`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for range 50 {
				checkError(t, tc.file.Validate(), tc.want)
			}
		})
	}
}
