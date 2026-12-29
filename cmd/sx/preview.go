package main

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"strconv"
	"strings"

	"github.com/malkafen/sx/internal/app"
)

func (o *runOptions) previewRequest(t string) app.Request {
	if !o.sel.Active() {
		return commandRequest(t, o.preset, o.rest[0], o.rest[1:])
	}
	return app.Request{Tenant: t, Preset: o.preset, Args: append([]string{"--"}, o.command...)}
}

func (o *runOptions) previewRun(t string, stdout io.Writer, diag runDiagnostics) int {
	routes, err := app.Preview(o.previewRequest(t), o.sel, o.script)
	if err != nil {
		return diag.fail("prepare_failed", err)
	}
	if err := o.writePreview(t, routes, stdout); err != nil {
		fmt.Fprintln(diag.Writer, "sx:", err)
		return 1
	}
	return 0
}

func (o *runOptions) writePreview(t string, routes []app.Route, stdout io.Writer) error {
	enc := json.NewEncoder(stdout)
	if o.asJSON {
		return enc.Encode(struct {
			Tenant string      `json:"tenant"`
			Count  int         `json:"count"`
			Hosts  []app.Route `json:"hosts"`
		}{t, len(routes), routes})
	}
	if o.ndjson {
		for _, route := range routes {
			if err := enc.Encode(route); err != nil {
				return err
			}
		}
		return nil
	}
	if _, err := fmt.Fprintf(stdout, "%s: %d host(s)\n", t, len(routes)); err != nil {
		return err
	}
	for _, route := range routes {
		if _, err := fmt.Fprintf(stdout, "%s  vault=%t\n", previewRoute(route), route.NeedsVault); err != nil {
			return err
		}
	}
	return nil
}

func previewRoute(route app.Route) string {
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
	return line
}
