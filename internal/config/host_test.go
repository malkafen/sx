package config

import (
	"slices"
	"strings"
	"testing"
)

func checkError(t *testing.T, err error, want string) {
	t.Helper()
	if want == "" {
		if err != nil {
			t.Fatal(err)
		}
		return
	}
	if err == nil || err.Error() != want {
		t.Fatalf("error = %v, want %q", err, want)
	}
}

func TestHostValidationOrder(t *testing.T) {
	for _, tc := range []struct {
		name string
		host Host
		want string
	}{
		{"name", Host{Name: ".web", Host: "-bad"},
			`invalid host name ".web": use [A-Za-z0-9._-], must not start with '.'`},
		{"empty address", Host{Name: "web", User: "-bad"},
			`host web: invalid address ""`},
		{"unsafe address", Host{Name: "web", Host: "bad host", Port: -1},
			`host web: invalid address "bad host"`},
		{"leading dash", Host{Name: "web", Host: "-bad", Direct: true, Jump: "gate"},
			`host web: invalid address "-bad"`},
		{"direct", Host{Name: "web", Host: "h", Direct: true, Jump: "gate", User: "-bad"},
			"host web: choose direct or a jump host"},
		{"user", Host{Name: "web", Host: "h", User: "-bad", Port: -1},
			`host web: invalid user "-bad"`},
		{"negative port", Host{Name: "web", Host: "h", Port: -1, Identity: "bad path"},
			"host web: invalid port -1"},
		{"high port", Host{Name: "web", Host: "h", Port: 65536, Auth: "agent"},
			"host web: invalid port 65536"},
		{"identity", Host{Name: "web", Host: "h", Identity: "bad path", Auth: "agent"},
			`host web: invalid identity path "bad path" (no spaces or quotes)`},
		{"auth", Host{Name: "web", Host: "h", Auth: "agent", Groups: []string{"bad group"}},
			"host web: auth must be key or password"},
		{"group", Host{Name: "web", Host: "h", Groups: []string{"prod", "bad group", "!"}, Note: "a\nb"},
			`host web: invalid group "bad group"`},
		{"newline", Host{Name: "web", Host: "h", Note: "a\nb", Options: map[string]string{"ProxyCommand": "x"}},
			"host web: note must be one line"},
		{"return", Host{Name: "web", Host: "h", Note: "a\rb", Options: map[string]string{"LogLevel": ""}},
			"host web: note must be one line"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			checkError(t, tc.host.Validate(), tc.want)
		})
	}
}

func TestHostOptions(t *testing.T) {
	const badValue = "host web: invalid value for LogLevel"
	for _, tc := range []struct{ key, value, want string }{
		{"ProxyCommand", "x", `host web: ssh option "ProxyCommand" is not allowed`},
		{"ProxyCommand", "", `host web: ssh option "ProxyCommand" is not allowed`},
		{"logLEVEL", "INFO", `host web: write option as "LogLevel"`},
		{"logLEVEL", "", `host web: write option as "LogLevel"`},
		{"LogLevel", "", badValue},
		{"LogLevel", "a\"b", badValue},
		{"LogLevel", "a\nb", badValue},
		{"LogLevel", "a\rb", badValue},
		{"LogLevel", "a\x00b", badValue},
		{"LogLevel", "INFO", ""},
		{"SendEnv", "LANG LC_*", ""},
	} {
		t.Run(tc.key+"="+tc.value, func(t *testing.T) {
			h := Host{Name: "web", Host: "example.com", Options: map[string]string{tc.key: tc.value}}
			checkError(t, h.Validate(), tc.want)
		})
	}
}

func TestHostLimits(t *testing.T) {
	h := Host{
		Name: "_A." + strings.Repeat("b", 60), Host: "example.com", Port: 65535,
		Groups: []string{strings.Repeat("g", 32)},
	}
	if err := h.Validate(); err != nil {
		t.Fatal(err)
	}
	h.Name += "c"
	checkError(t, h.Validate(), `invalid host name "`+h.Name+`": use [A-Za-z0-9._-], must not start with '.'`)
}

func TestCanonicalOption(t *testing.T) {
	for _, want := range []string{
		"AddKeysToAgent", "AddressFamily", "CertificateFile", "Ciphers", "Compression",
		"ConnectTimeout", "ConnectionAttempts", "ControlMaster", "ControlPath", "ControlPersist",
		"DynamicForward", "ExitOnForwardFailure", "ForwardAgent", "ForwardX11", "ForwardX11Trusted",
		"HostKeyAlgorithms", "HostKeyAlias", "IdentitiesOnly", "IPQoS", "KbdInteractiveAuthentication",
		"KexAlgorithms", "LocalForward", "LogLevel", "MACs", "NumberOfPasswordPrompts",
		"PasswordAuthentication", "PreferredAuthentications", "PubkeyAcceptedAlgorithms",
		"PubkeyAuthentication", "RemoteForward", "RequestTTY", "SendEnv", "ServerAliveCountMax",
		"ServerAliveInterval", "SetEnv", "StrictHostKeyChecking", "TCPKeepAlive",
		"UpdateHostKeys", "UserKnownHostsFile", "VerifyHostKeyDNS",
	} {
		for _, key := range []string{want, strings.ToLower(want), strings.ToUpper(want)} {
			if got, ok := CanonicalOption(key); !ok || got != want {
				t.Errorf("CanonicalOption(%q) = %q, %v, want %q, true", key, got, ok, want)
			}
		}
	}
	for _, key := range []string{"", "ProxyCommand", "localcommand", "User", " LogLevel", "Unknown"} {
		if got, ok := CanonicalOption(key); ok || got != "" {
			t.Errorf("CanonicalOption(%q) = %q, %v, want empty, false", key, got, ok)
		}
	}
}

func TestAddressParts(t *testing.T) {
	for _, tc := range []struct {
		in, user, host string
		port           int
		want           string
	}{
		{"example.com", "", "example.com", 0, ""},
		{"user@example.com:1", "user", "example.com", 1, ""},
		{"192.0.2.1:65535", "", "192.0.2.1", 65535, ""},
		{"2001:db8::1", "", "2001:db8::1", 0, ""},
		{"user@2001:db8::1:22", "user", "2001:db8::1:22", 0, ""},
		{"user@[2001:db8::1]", "user", "2001:db8::1", 0, ""},
		{"deploy@[2001:db8::1]:2222", "deploy", "2001:db8::1", 2222, ""},
		{"@example.com", "", "", 0, "empty user in address"},
		{"@[]:0", "", "", 0, "empty user in address"},
		{"user@@example.com", "", "", 0, `invalid user "user@": unexpected @`},
		{"user@deploy@[", "", "", 0, `invalid user "user@deploy": unexpected @`},
		{"user@[2001:db8::1", "", "", 0, `invalid address "[2001:db8::1"`},
		{"user@[::1]x:0", "", "", 0, `invalid address "[::1]x:0"`},
		{"", "", "", 0, `empty host in ""`},
		{"user@", "", "", 0, `empty host in ""`},
		{"user@:22", "", "", 0, `empty host in ":22"`},
		{"user@[]:22", "", "", 0, `empty host in "[]:22"`},
		{"user@:0", "", "", 0, `invalid port in ":0"`},
		{"user@example.com:", "", "", 0, `invalid port in "example.com:"`},
		{"user@example.com:x", "", "", 0, `invalid port in "example.com:x"`},
		{"user@example.com:-1", "", "", 0, `invalid port in "example.com:-1"`},
		{"user@[::1]:0", "", "", 0, `invalid port in "[::1]:0"`},
		{"user@[::1]:65536", "", "", 0, `invalid port in "[::1]:65536"`},
	} {
		t.Run(tc.in, func(t *testing.T) {
			user, host, port, err := ParseAddress(tc.in)
			checkError(t, err, tc.want)
			if user != tc.user || host != tc.host || port != tc.port {
				t.Errorf("got (%q, %q, %d), want (%q, %q, %d)", user, host, port, tc.user, tc.host, tc.port)
			}
		})
	}
}

func TestParseGroups(t *testing.T) {
	full := strings.Repeat("a", 32)
	for _, tc := range []struct {
		in     string
		groups []string
		want   string
	}{
		{"", nil, ""},
		{" , , ", nil, ""},
		{" prod, web,,prod Web a_1.2-3, ", []string{"prod", "web", "Web", "a_1.2-3"}, ""},
		{full, []string{full}, ""},
		{"prod,bad!,?", nil, `invalid group "bad!": use [A-Za-z0-9_.-], up to 32 chars`},
		{full + "b", nil, `invalid group "` + full + `b": use [A-Za-z0-9_.-], up to 32 chars`},
	} {
		t.Run(tc.in, func(t *testing.T) {
			got, err := ParseGroups(tc.in)
			checkError(t, err, tc.want)
			if !slices.Equal(got, tc.groups) {
				t.Errorf("groups = %q, want %q", got, tc.groups)
			}
		})
	}
}

func TestInGroup(t *testing.T) {
	h := Host{Groups: []string{"prod", "web"}}
	for _, tc := range []struct {
		group string
		want  bool
	}{{"prod", true}, {"web", true}, {"Web", false}, {"we", false}, {"", false}} {
		if got := h.InGroup(tc.group); got != tc.want {
			t.Errorf("InGroup(%q) = %v, want %v", tc.group, got, tc.want)
		}
	}
}

func TestIsPassword(t *testing.T) {
	for _, tc := range []struct {
		auth string
		want bool
	}{{"", false}, {"key", false}, {"password", true}} {
		h := Host{Name: "web", Host: "example.com", Auth: tc.auth}
		if err := h.Validate(); err != nil {
			t.Fatal(err)
		}
		if got := h.IsPassword(); got != tc.want {
			t.Errorf("auth %q: IsPassword() = %v, want %v", tc.auth, got, tc.want)
		}
	}
}

func TestAliasBeyondIPv4(t *testing.T) {
	if got := Alias("0x1", "2.3.4.5"); got != "0x1.2.3.4.5" {
		t.Errorf("alias = %q, want 0x1.2.3.4.5", got)
	}
}
