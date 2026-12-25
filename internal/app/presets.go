package app

import (
	"strconv"

	"github.com/malkafen/sx/internal/config"
)

func (a *adhoc) rawHost() config.Host {
	h := config.Host{Host: a.host, Port: a.port, User: a.user,
		Jump: a.jump, Preset: a.preset, Direct: a.direct || a.foreignJmp != ""}
	if n := len(a.identities); n > 0 {
		h.Identity = a.identities[n-1]
	}
	return h
}

// Both ssh and scp accept -o, but their port and login flags differ.
func connectionOptions(t string, p config.Preset) []string {
	var opts []string
	if p.User != "" {
		opts = append(opts, "-o", "User="+p.User)
	}
	if p.Port != 0 {
		opts = append(opts, "-o", "Port="+strconv.Itoa(p.Port))
	}
	if p.Identity != "" {
		opts = append(opts, "-o", "IdentityFile="+p.Identity, "-o", "IdentitiesOnly=yes")
	}
	if p.Jump != "" {
		opts = append(opts, "-o", "ProxyJump="+config.Alias(t, p.Jump))
	} else if p.Direct {
		opts = append(opts, "-o", "ProxyJump=none")
	}
	return opts
}

// Do not repeat a value already supplied on the SSH command line.
func (a *adhoc) missing(p config.Preset) config.Preset {
	if a.user != "" {
		p.User = ""
	}
	if a.port != 0 {
		p.Port = 0
	}
	if len(a.identities) > 0 {
		p.Identity = ""
	}
	if a.jump != "" || a.direct || a.foreignJmp != "" {
		p.Jump, p.Direct = "", false
	}
	return p
}
