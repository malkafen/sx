package main

import (
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/sshconfig"
)

type listedHost struct {
	Tenant  string `json:"tenant"`
	Alias   string `json:"alias"` // ssh_config alias: ssh <alias> works too
	Address string `json:"address"`
	config.Host
	LastUsed *time.Time          `json:"last_used,omitempty"`
	Policy   []config.ScopedRule `json:"policy,omitempty"`
}

func listHosts(t, filter string, asJSON bool, stdout, stderr io.Writer) int {
	if !config.TenantExists(t) && t != config.DefaultTenant {
		_ = sshconfig.SyncWithout(t)
		fmt.Fprintf(stderr, "sx: tenant %q not found\n", t)
		return exitNotRun
	}
	f, err := sshconfig.SyncTenant(t)
	if err != nil {
		fmt.Fprintln(stderr, "sx:", err)
		return exitNotRun
	}
	hosts := app.Filter(filter, app.HostViews(t, f))
	if asJSON {
		out := make([]listedHost, 0, len(hosts))
		for _, h := range hosts {
			l := listedHost{Tenant: t, Alias: h.Alias, Address: app.Addr(&h.Host), Host: h.Host, Policy: f.RulesFor(h.Host)}
			if !h.LastUsed.IsZero() {
				l.LastUsed = &h.LastUsed
			}
			out = append(out, l)
		}
		enc := json.NewEncoder(stdout)
		enc.SetIndent("", "  ")
		if err := enc.Encode(out); err != nil {
			fmt.Fprintln(stderr, "sx:", err)
			return 1
		}
		return 0
	}
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	fmt.Fprintln(w, "NAME\tADDRESS\tJUMP\tGROUPS\tNOTE")
	for _, h := range hosts {
		note := strings.Join(strings.Fields(h.Note), " ")
		fmt.Fprintf(w, "%s\t%s\t%s\t%s\t%s\n", h.Name, app.Addr(&h.Host), dash(h.Jump), dash(strings.Join(h.Groups, ",")), note)
	}
	w.Flush()
	for _, l := range strings.Split(strings.TrimSuffix(b.String(), "\n"), "\n") {
		if _, err := fmt.Fprintln(stdout, strings.TrimRight(l, " ")); err != nil {
			fmt.Fprintln(stderr, "sx:", err)
			return 1
		}
	}
	return 0
}

func dash(s string) string {
	if s == "" {
		return "-"
	}
	return s
}
