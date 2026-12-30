package sshconfig

import (
	"reflect"
	"strings"
	"testing"

	"github.com/malkafen/sx/internal/config"
)

const importConfig = `# defaults
User user
Port 22
ProxyCommand ignored
Include "first file" second # global

HoSt=web *.example.com !skip mirror db? # two aliases
  HostName = web.example.com
  HOSTNAME 192.0.2.9
  User deploy
  user=user
  port=2222
  PORT 22
  IdentityFile "~/.ssh/key #1" # primary
  IdentityFile ~/.ssh/extra
  ProxyJump gate
  ProxyJump none
  ProxyCommand ignored
  LocalCommand ignored
  controlpath '~/.ssh/control #1'
  ControlPath second
  serveraliveinterval=30
  ServerAliveInterval 60
  AddKeysToAgent confirm 1h
  IPQoS af21 cs1
  SendEnv LANG LC_* # locale
  SetEnv LABEL="one #two" MODE=test
  UserKnownHostsFile one "two words" ~/.ssh/other
  Include more # local
  CertificateFile ~/.ssh/cert\ #1

Match user deploy
  User user
  IdentityFile ignored
  Include matched
Host * !gate
  User ignored
Host gate
  HostName 192.0.2.2
  User user
  Port 2223
  ProxyJump NoNe
  ProxyJump web
  UserKnownHostsFile "/tmp/known hosts" ~/.ssh/other
Host db
  Port invalid
  ProxyJump gate
  ProxyJump web
`

func TestImportExtraOptions(t *testing.T) {
	for _, tc := range []struct{ key, first, extra string }{
		{"LocalForward", "8080 example.com:80", "8081 example.com:80"},
		{"RemoteForward", "9080", "9081"},
		{"DynamicForward", "1080", "1081"},
		{"SendEnv", "LANG", "LC_*"},
		{"SetEnv", "A=1", "B=2"},
		{"CertificateFile", "~/.ssh/one", "~/.ssh/two"},
	} {
		source := "Host web db\n " + tc.key + " " + tc.first + "\n " + strings.ToLower(tc.key) + " " + tc.extra + "\n"
		hosts, warnings := Parse(strings.NewReader(source))
		if len(hosts) != 2 || len(warnings) != 0 {
			t.Fatalf("hosts %+v, warnings %v", hosts, warnings)
		}
		for _, im := range hosts {
			want := []string{im.Host.Name + ": extra " + tc.key + " ignored"}
			if im.Host.Options[tc.key] != tc.first || !reflect.DeepEqual(im.Warnings, want) {
				t.Errorf("%s: %+v, want first value and warning %q", tc.key, im, want)
			}
		}
	}
}

func TestParseGolden(t *testing.T) {
	testHome(t)
	input := importConfig + strings.Repeat("x", (1<<20)+1) + "\nHost unread\n"
	hosts, warnings := Parse(strings.NewReader(strings.ReplaceAll(input, "\n", "\r\n")))
	web := func(name string) Imported {
		return Imported{
			Host: config.Host{
				Name: name, Host: "web.example.com", User: "deploy", Port: 2222,
				Identity: "~/.ssh/key #1", Jump: "gate",
				Options: map[string]string{
					"ControlPath":         "~/.ssh/control #1",
					"ServerAliveInterval": "30",
					"AddKeysToAgent":      "confirm 1h",
					"IPQoS":               "af21 cs1",
					"SendEnv":             "LANG LC_*",
					"SetEnv":              "'LABEL=one #two' MODE=test",
					"UserKnownHostsFile":  "'one' 'two words' '~/.ssh/other'",
					"CertificateFile":     "~/.ssh/cert #1",
				},
			},
			Warnings: []string{
				"extra IdentityFile ~/.ssh/extra ignored",
				"option ProxyCommand skipped",
				"option LocalCommand skipped",
			},
		}
	}
	want := []Imported{
		web("web"), web("mirror"),
		{Host: config.Host{
			Name: "gate", Host: "192.0.2.2", User: "user", Port: 2223, Direct: true,
			Options: map[string]string{"UserKnownHostsFile": "'/tmp/known hosts' ~/.ssh/other"},
		}},
		{Host: config.Host{Name: "db", Host: "db", Jump: "gate"}},
	}
	if !reflect.DeepEqual(hosts, want) {
		t.Errorf("hosts = %+v, want %+v", hosts, want)
	}
	wantWarnings := []string{
		"line 5: Include first file second not followed",
		"line 29: Include more not followed",
		"line 32: Match block skipped",
		"line 35: Include matched not followed",
		"line 49: bufio.Scanner: token too long; the rest of the file was not read",
	}
	if !reflect.DeepEqual(warnings, wantWarnings) {
		t.Errorf("warnings = %q, want %q", warnings, wantWarnings)
	}
}

func TestImportHostBoundaries(t *testing.T) {
	const source = `Host web db
  Port invalid
  Port 22
Host * !web db?
  User user
  ServerAliveInterval 15
Host api
  Port 2222
  User deploy
Host
  IdentityFile ignored
`
	hosts, warnings := Parse(strings.NewReader(source))
	want := []Imported{
		{Host: config.Host{Name: "web", Host: "web"}},
		{Host: config.Host{Name: "db", Host: "db"}},
		{Host: config.Host{Name: "api", Host: "api", Port: 2222, User: "deploy"}},
	}
	if !reflect.DeepEqual(hosts, want) || len(warnings) != 0 {
		t.Fatalf("hosts %+v, warnings %v", hosts, warnings)
	}
}

func TestImportForwardPaths(t *testing.T) {
	for _, key := range []string{"LocalForward", "RemoteForward"} {
		for _, value := range []string{
			`"/tmp/my socket" 127.0.0.1:80`,
			`"/tmp/my socket" "/tmp/other path"`,
			`8080 "/tmp/other path"`,
			`"/tmp/O'Brien socket" "/tmp/test socket"`,
		} {
			source := "Host web\n  " + key + " " + value + "\n"
			hosts, warnings := Parse(strings.NewReader(source))
			if len(hosts) != 1 || len(warnings) != 0 || len(hosts[0].Warnings) != 0 {
				t.Fatalf("hosts %+v, warnings %v", hosts, warnings)
			}
			h := hosts[0].Host
			if err := h.Validate(); err != nil {
				t.Fatal(err)
			}
			generated := Generate(map[string]*config.HostsFile{"lab": {Hosts: []config.Host{h}}})
			before := effectiveConfig(t, []byte(source), "web")
			after := effectiveConfig(t, generated, "lab.web")
			if !strings.Contains(before, "\n"+strings.ToLower(key)+" ") {
				t.Fatalf("missing %s in ssh -G before import", key)
			}
			for _, line := range strings.Split(before, "\n") {
				if strings.HasPrefix(line, strings.ToLower(key)+" ") && !strings.Contains(after, "\n"+line+"\n") {
					t.Errorf("lost %q after import\n%s", line, generated)
				}
			}
		}
	}
}

func TestImportLiteralOptionQuotes(t *testing.T) {
	for _, tc := range []struct{ key, value string }{
		{"ControlPath", `"/tmp/O'Brien's"`},
		{"ControlPath", `"/tmp/O'Brien's socket"`},
		{"ControlPath", `"/tmp/a\\\\b"`},
		{"CertificateFile", `"#key"`},
		{"LocalForward", `"/tmp/O'Brien.in" "/tmp/O'Brien.out"`},
		{"RemoteForward", `"/tmp/O'Brien.in" "/tmp/O'Brien.out"`},
		{"LocalForward", `8080 "/tmp/O'Brien's.sock"`},
		{"CertificateFile", `"/tmp/key's\\'name"`},
	} {
		t.Run(tc.key, func(t *testing.T) {
			source := "Host web\n  " + tc.key + " " + tc.value + "\n"
			imported, warnings := Parse(strings.NewReader(source))
			if len(imported) != 1 || len(warnings) != 0 || len(imported[0].Warnings) != 0 {
				t.Fatalf("cannot import %s", source)
			}
			h := imported[0].Host
			if err := h.Validate(); err != nil {
				t.Fatal(err)
			}
			generated := Generate(map[string]*config.HostsFile{"lab": {Hosts: []config.Host{h}}})
			before := effectiveConfig(t, []byte(source), "web")
			after := effectiveConfig(t, generated, "lab.web")
			_, rest, found := strings.Cut(before, "\n"+strings.ToLower(tc.key)+" ")
			want, _, _ := strings.Cut(rest, "\n")
			if !found || !strings.Contains(after, "\n"+strings.ToLower(tc.key)+" "+want+"\n") {
				t.Errorf("lost %q after importing %s\n%s", want, source, generated)
			}
		})
	}
}
