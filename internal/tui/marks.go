package tui

import (
	"maps"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
)

type hostRename struct {
	from, to string
}

func (r hostRename) current(name string) string {
	switch name {
	case "":
		return ""
	case r.from:
		return r.to
	case r.to:
		// A different host held this name when the mark was made.
		return ""
	default:
		return name
	}
}

func (m *model) refreshMarks(hosts []app.HostView, rename hostRename) {
	if len(m.marked) == 0 {
		return
	}
	before, after := hostIndex(m.all), hostIndex(hosts)
	kept := m.marked[:0]
	for _, name := range m.marked {
		if rename.sameRoute(name, before, after) {
			kept = append(kept, rename.current(name))
		}
	}
	m.marked = kept
}

func (r hostRename) sameRoute(name string, before, after map[string]*config.Host) bool {
	for name != "" {
		old, next := before[name], after[r.current(name)]
		if old == nil || next == nil {
			return false
		}
		settings := old.Settings()
		settings.Jump = r.current(old.Jump)
		if old.Host != next.Host || settings != next.Settings() || old.Auth != next.Auth || !maps.Equal(old.Options, next.Options) {
			return false
		}
		name = old.Jump
	}
	return true
}

func hostIndex(rows []app.HostView) map[string]*config.Host {
	index := make(map[string]*config.Host, len(rows))
	for i := range rows {
		h := &rows[i].Host
		index[h.Name] = h
	}
	return index
}
