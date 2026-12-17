package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

func previewRun(tenant, preset string, sel app.Selection, rest []string, asJSON, ndjson bool, stdout, stderr io.Writer) int {
	warnGlobalConfig(stderr)
	t := config.CurrentTenant(tenant)
	if err := config.ValidateTenant(t); err != nil {
		fmt.Fprintln(stderr, "sx:", err)
		return exitUsage
	}
	fail := func(err error) int { fmt.Fprintln(stderr, "sx:", err); return exitNotRun }
	if t != config.DefaultTenant && !config.TenantExists(t) {
		return fail(fmt.Errorf("tenant %q not found", t))
	}
	r := app.Request{Tenant: t, Preset: preset}
	if !sel.Active() {
		r = commandRequest(t, preset, rest[0], rest[1:])
	}
	routes, err := app.Preview(r, sel)
	if err != nil {
		return fail(err)
	}
	enc := json.NewEncoder(stdout)
	if asJSON {
		err = enc.Encode(struct {
			Tenant string      `json:"tenant"`
			Count  int         `json:"count"`
			Hosts  []app.Route `json:"hosts"`
		}{t, len(routes), routes})
	} else {
		if !ndjson {
			_, err = fmt.Fprintf(stdout, "%s: %d host(s)\n", t, len(routes))
		}
		for _, route := range routes {
			if err != nil {
				break
			}
			if ndjson {
				err = enc.Encode(route)
				continue
			}
			var parts []string
			for _, h := range append(route.Jumps, route.Hop) {
				addr := net.JoinHostPort(h.Host, strconv.Itoa(h.Port))
				if h.User != "" {
					addr = h.User + "@" + addr
				}
				if h.Name != "" {
					addr = h.Name + " " + addr
				}
				if h.Preset != "" {
					addr += " @" + h.Preset
				}
				parts = append(parts, addr)
			}
			line := strings.Join(parts, " -> ")
			if route.Override != "" {
				line += " --preset " + route.Override
			}
			_, err = fmt.Fprintf(stdout, "%s  vault=%t\n", line, route.NeedsVault)
		}
	}
	if err != nil {
		fmt.Fprintln(stderr, "sx:", err)
		return 1
	}
	return 0
}
