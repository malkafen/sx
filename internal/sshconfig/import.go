package sshconfig

import (
	"bufio"
	"fmt"
	"io"
	"strconv"
	"strings"

	"github.com/malkafen/sx/internal/config"
)

// Imported is a host parsed from an ssh_config file.
type Imported struct {
	Host     config.Host
	Warnings []string
}

// Parse reads concrete Host blocks (no wildcards) from an ssh_config.
// Match blocks, Include and command-executing options are skipped with a warning.
func Parse(r io.Reader) ([]Imported, []string) {
	var out []Imported
	var global []string
	var cur []int
	block := hostBlock{seen: make(map[string]bool)}
	sc := bufio.NewScanner(r)
	sc.Buffer(nil, maxLine)
	ln := 0
	for sc.Scan() {
		ln++
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, raw := splitKV(line)
		args := configArgs(raw, true)
		lk := strings.ToLower(key)
		switch lk {
		case "host":
			out, cur = block.start(out, args)
			continue
		case "match":
			block.inMatch = true
			cur = nil
			global = append(global, fmt.Sprintf("line %d: Match block skipped", ln))
			continue
		case "include":
			global = append(global, fmt.Sprintf("line %d: Include %s not followed", ln, strings.Join(args, " ")))
			continue
		}
		block.apply(out, cur, key, lk, args)
	}
	if err := sc.Err(); err != nil {
		global = append(global, fmt.Sprintf("line %d: %v; the rest of the file was not read", ln+1, err))
	}
	return out, global
}

type hostBlock struct {
	seen    map[string]bool
	inMatch bool
}

func (b *hostBlock) start(out []Imported, patterns []string) ([]Imported, []int) {
	b.inMatch = false
	clear(b.seen)
	var cur []int
	for _, pat := range patterns {
		if strings.ContainsAny(pat, "*?!") {
			continue
		}
		out = append(out, Imported{Host: config.Host{Name: pat, Host: pat}})
		cur = append(cur, len(out)-1)
	}
	return out, cur
}

func (b *hostBlock) apply(out []Imported, cur []int, key, lk string, args []string) {
	if b.inMatch || len(cur) == 0 {
		return
	}
	switch lk {
	case "hostname", "user", "port":
		if b.seen[lk] {
			return
		}
		b.seen[lk] = true
	}
	val := strings.Join(args, " ")
	for _, idx := range cur {
		out[idx].apply(key, lk, val, args)
	}
}

func (im *Imported) apply(key, lk, val string, args []string) {
	h := &im.Host
	switch lk {
	case "hostname":
		h.Host = val
	case "user":
		h.User = val
	case "port":
		if p, err := strconv.Atoi(val); err == nil {
			h.Port = p
		}
	case "identityfile":
		if h.Identity == "" {
			h.Identity = val
		} else {
			im.Warnings = append(im.Warnings, "extra IdentityFile "+val+" ignored")
		}
	case "proxyjump":
		setJump(h, val)
	default:
		im.setOption(key, val, args)
	}
}

func setJump(h *config.Host, val string) {
	if h.Jump == "" && !h.Direct {
		if strings.EqualFold(val, "none") {
			h.Direct = true
		} else {
			h.Jump = val
		}
	}
}

func (im *Imported) setOption(key, val string, args []string) {
	c, ok := config.CanonicalOption(key)
	if !ok {
		im.Warnings = append(im.Warnings, "option "+key+" skipped")
		return
	}
	h := &im.Host
	if h.Options == nil {
		h.Options = map[string]string{}
	}
	if _, set := h.Options[c]; set {
		switch c {
		case "CertificateFile", "DynamicForward", "LocalForward", "RemoteForward", "SendEnv", "SetEnv":
			im.Warnings = append(im.Warnings, h.Name+": extra "+c+" ignored")
		}
		return
	}
	h.Options[c] = importedOptionValue(c, val, args)
}

func importedOptionValue(key, val string, args []string) string {
	if argumentList(key) {
		// An unquoted list of relative paths looks like one path with spaces in YAML.
		quoteAll := key == "UserKnownHostsFile" && len(args) > 1 && !rootedPaths(args)
		val = joinArgs(args, "'", quoteAll)
	} else if key == "LocalForward" || key == "RemoteForward" {
		if joinArgs(args, "'", false) != val {
			val = joinArgs(args, "'", true)
		}
	} else {
		val = strings.ReplaceAll(val, `\`, `\\`)
		val = strings.ReplaceAll(val, `'`, `\'`)
	}
	return val
}

// maxLine is the longest ssh_config line Parse reads.
const maxLine = 1 << 20
