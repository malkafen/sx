package config

import (
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"
)

// Host is one SSH destination.
type Host struct {
	Name           string            `yaml:"name" json:"name"`
	Host           string            `yaml:"host" json:"host"`
	Preset         string            `yaml:"preset,omitempty" json:"preset,omitempty"`
	Direct         bool              `yaml:"direct,omitempty" json:"direct,omitempty"`
	Port           int               `yaml:"port,omitempty" json:"port,omitempty"`
	User           string            `yaml:"user,omitempty" json:"user,omitempty"`
	Identity       string            `yaml:"identity,omitempty" json:"identity,omitempty"`
	Jump           string            `yaml:"jump,omitempty" json:"jump,omitempty"`
	NoDefaults     bool              `yaml:"no_defaults,omitempty" json:"no_defaults,omitempty"`
	RequireBinding bool              `yaml:"require_binding,omitempty" json:"-"`
	Auth           string            `yaml:"auth,omitempty" json:"auth,omitempty"`
	Groups         []string          `yaml:"groups,omitempty" json:"groups,omitempty"`
	Note           string            `yaml:"note,omitempty" json:"note,omitempty"`
	Options        map[string]string `yaml:"options,omitempty" json:"options,omitempty"`
}

// IsPassword reports password authentication.
func (h *Host) IsPassword() bool { return h.Auth == "password" }

// ParseGroups splits a list like "prod, web" into groups, without repeats.
func ParseGroups(s string) ([]string, error) {
	var out []string
	for _, g := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ' ' }) {
		if !groupRe.MatchString(g) {
			return nil, fmt.Errorf("invalid group %q: use [A-Za-z0-9_.-], up to 32 chars", g)
		}
		if !slices.Contains(out, g) {
			out = append(out, g)
		}
	}
	return out, nil
}

// InGroup reports group membership.
func (h *Host) InGroup(g string) bool {
	for _, x := range h.Groups {
		if x == g {
			return true
		}
	}
	return false
}

// allowedOptions maps lower-case ssh_config keys to canonical names. Keys that
// execute local commands are intentionally absent.
var allowedOptions = map[string]string{}

func init() {
	for _, k := range []string{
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
		allowedOptions[strings.ToLower(k)] = k
	}
}

// CanonicalOption returns the canonical name of an allowed ssh_config option.
func CanonicalOption(k string) (string, bool) {
	c, ok := allowedOptions[strings.ToLower(k)]
	return c, ok
}

// Validate checks a single host (references are checked by HostsFile.Validate).
func (h *Host) Validate() error {
	if !hostRe.MatchString(h.Name) {
		return fmt.Errorf("invalid host name %q: use [A-Za-z0-9._-], must not start with '.'", h.Name)
	}
	if h.Host == "" || !safeRe.MatchString(h.Host) || strings.HasPrefix(h.Host, "-") {
		return fmt.Errorf("host %s: invalid address %q", h.Name, h.Host)
	}
	if err := h.Settings().validate(); err != nil {
		return fmt.Errorf("host %s: %w", h.Name, err)
	}
	switch h.Auth {
	case "", "key", "password":
	default:
		return fmt.Errorf("host %s: auth must be key or password", h.Name)
	}
	for _, g := range h.Groups {
		if !groupRe.MatchString(g) {
			return fmt.Errorf("host %s: invalid group %q", h.Name, g)
		}
	}
	if strings.ContainsAny(h.Note, "\n\r") {
		return fmt.Errorf("host %s: note must be one line", h.Name)
	}
	return h.validateOptions()
}

func (h *Host) validateOptions() error {
	for _, k := range slices.Sorted(maps.Keys(h.Options)) {
		v := h.Options[k]
		c, ok := CanonicalOption(k)
		if !ok {
			return fmt.Errorf("host %s: ssh option %q is not allowed", h.Name, k)
		}
		if c != k {
			return fmt.Errorf("host %s: write option as %q", h.Name, c)
		}
		if v == "" || strings.ContainsAny(v, "\"\n\r\x00") {
			return fmt.Errorf("host %s: invalid value for %s", h.Name, k)
		}
	}
	return nil
}

// ParseAddress parses [user@]host[:port], with IPv6 as [addr]:port.
// Only User, Host and Port are set. An omitted port is zero.
func ParseAddress(s string) (Host, error) {
	user, s, err := splitUser(s)
	if err != nil {
		return Host{}, err
	}
	host, suffix, err := splitPortSuffix(s)
	if err != nil {
		return Host{}, err
	}
	var port int
	if suffix != "" {
		port, err = strconv.Atoi(suffix[1:])
		if err != nil || port < 1 || port > 65535 {
			return Host{}, fmt.Errorf("invalid port in %q", s)
		}
	}
	if host == "" {
		return Host{}, fmt.Errorf("empty host in %q", s)
	}
	return Host{User: user, Host: host, Port: port}, nil
}

func splitUser(s string) (user, address string, err error) {
	i := strings.LastIndex(s, "@")
	if i < 0 {
		return "", s, nil
	}
	user, address = s[:i], s[i+1:]
	if user == "" {
		return "", "", fmt.Errorf("empty user in address")
	}
	if strings.Contains(user, "@") {
		return "", "", fmt.Errorf("invalid user %q: unexpected @", user)
	}
	return user, address, nil
}

func splitPortSuffix(s string) (host, suffix string, err error) {
	host = s
	if strings.HasPrefix(s, "[") {
		end := strings.Index(s, "]")
		if end < 0 {
			return "", "", fmt.Errorf("invalid address %q", s)
		}
		host = s[1:end]
		suffix = s[end+1:]
		if suffix != "" && !strings.HasPrefix(suffix, ":") {
			return "", "", fmt.Errorf("invalid address %q", s)
		}
	} else if strings.Count(s, ":") == 1 {
		i := strings.Index(s, ":")
		host, suffix = s[:i], s[i:]
	}
	return host, suffix, nil
}

// HasAddress reports whether h points at user@host:port (port 0 = 22).
func (h *Host) HasAddress(user, host string, port int) bool {
	norm := func(p int) int {
		if p == 0 {
			return 22
		}
		return p
	}
	return strings.EqualFold(h.Host, host) && h.User == user && norm(h.Port) == norm(port)
}
