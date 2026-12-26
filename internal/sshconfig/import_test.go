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
