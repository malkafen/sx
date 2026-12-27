package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

// global is config.yaml. Keys of older versions (save, tenant_save) are
// ignored on read and dropped on the next write.
type global struct {
	Current string `yaml:"current,omitempty"`
	Prefix  string `yaml:"prefix,omitempty"`
	Detach  *bool  `yaml:"detach,omitempty"`
	// Stats shows the load of the focused pane's host in the tab bar (on
	// by default).
	Stats *bool `yaml:"stats,omitempty"`
	OSC52 *bool `yaml:"osc52,omitempty"`
	// RenumberTabs closes the gap a closed tab leaves (off: numbers stay).
	RenumberTabs *bool `yaml:"renumber_tabs,omitempty"`
	// CloseToLast shows the tab shown before a closed one (off: its neighbour).
	CloseToLast *bool `yaml:"close_to_last,omitempty"`
	// ShareListen is where an agent reads the shared panes.
	ShareListen string `yaml:"share_listen,omitempty"`
	// Restore* control saved tabs and panes (see RestoreSettings). Kept raw
	// so that a value of the wrong type falls back to its default instead of
	// becoming zero, and is written back unchanged.
	RestoreLayout   *rawValue `yaml:"restore,omitempty"`
	RestoreText     *rawValue `yaml:"restore_text,omitempty"`
	RestoreLines    *rawValue `yaml:"restore_lines,omitempty"`
	RestoreInterval *rawValue `yaml:"restore_interval,omitempty"`
	RestoreMaxMB    *rawValue `yaml:"restore_max_mb,omitempty"`
	RestoreDays     *rawValue `yaml:"restore_days,omitempty"`
}

// rawValue keeps a YAML value undecoded; decoding it never fails.
type rawValue struct{ node *yaml.Node }

func (r *rawValue) UnmarshalYAML(n *yaml.Node) error { r.node = n; return nil }

func (r rawValue) MarshalYAML() (any, error) {
	return standaloneValue(r.node, make(map[*yaml.Node]bool)), nil
}

// An anchor on another setting may disappear or move after this value.
// Emit it at its first use. Keep later references, including cycles, as aliases.
func standaloneValue(n *yaml.Node, anchors map[*yaml.Node]bool) *yaml.Node {
	if n.Kind == yaml.AliasNode && !anchors[n.Alias] {
		n = n.Alias
	}
	if n.Anchor != "" {
		anchors[n] = true
	}
	if len(n.Content) == 0 {
		return n
	}
	out := *n
	out.Content = make([]*yaml.Node, len(n.Content))
	for i, child := range n.Content {
		out.Content[i] = standaloneValue(child, anchors)
	}
	return &out
}

// decode stores the value in p (a pointer to a pointer); false if absent or
// of another type. A non-empty tag (e.g. "!!int": yaml.v3 truncates 1.5 into
// an int) is required unless the value is null.
func (r *rawValue) decode(tag string, p any) bool {
	if r == nil || r.node == nil {
		return false
	}
	if t := r.node.ShortTag(); tag != "" && t != tag && t != "!!null" {
		return false
	}
	return r.node.Decode(p) == nil
}

func saveGlobal(g global) error {
	b, err := yaml.Marshal(g)
	if err != nil {
		return fmt.Errorf("%s: %w", paths.GlobalConfig(), err)
	}
	return writeFollowingLink(paths.GlobalConfig(), b, 0o600)
}

// writeFollowingLink replaces the file that a symlink at path points to. A
// rename over path itself would turn the link into a regular file. A dangling
// link is an error; a missing path is created.
func writeFollowingLink(path string, data []byte, perm os.FileMode) error {
	st, err := os.Lstat(path)
	if err != nil || st.Mode()&os.ModeSymlink == 0 {
		return fsutil.WriteAtomic(path, data, perm)
	}
	target, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	if err := fsutil.EnsureDir(filepath.Dir(path)); err != nil {
		return err
	}
	return fsutil.Replace(target, data, perm)
}

func loadGlobal() global {
	g, _ := readGlobal()
	return g
}

// readGlobal fails when config.yaml exists but cannot be read or parsed;
// writers must not save over it then, or the user's settings are lost.
func readGlobal() (global, error) {
	var g global
	err := readGlobalInto(&g)
	return g, err
}

func readGlobalInto(dst any) error {
	b, err := os.ReadFile(paths.GlobalConfig())
	if errors.Is(err, os.ErrNotExist) {
		if _, statErr := os.Lstat(paths.GlobalConfig()); errors.Is(statErr, os.ErrNotExist) {
			return nil
		}
	}
	if err != nil {
		return err
	}
	if err := decodeDocument(b, dst); err != nil {
		return fmt.Errorf("%s: %w", paths.GlobalConfig(), err)
	}
	return nil
}

// DetachEnabled reports whether the TUI runs under the sx server (config.yaml
// detach, on by default).
func DetachEnabled() bool {
	g := loadGlobal()
	return g.Detach == nil || *g.Detach
}

// StatsEnabled reports whether the tab bar shows the load of the focused
// pane's host (config.yaml stats, on by default).
func StatsEnabled() bool {
	g := loadGlobal()
	return g.Stats == nil || *g.Stats
}

// OSC52Enabled reports whether sessions may set the local clipboard.
func OSC52Enabled() bool {
	g := loadGlobal()
	return g.OSC52 == nil || *g.OSC52
}

// RenumberTabs reports whether the tabs after a closed one move down a
// number (config.yaml renumber_tabs, off by default).
func RenumberTabs() bool {
	g := loadGlobal()
	return g.RenumberTabs != nil && *g.RenumberTabs
}

// CloseToLast reports whether closing the shown tab shows the tab shown
// before it rather than its neighbour (config.yaml close_to_last, off by
// default).
func CloseToLast() bool {
	g := loadGlobal()
	return g.CloseToLast != nil && *g.CloseToLast
}

// DefaultShareListen keeps shared panes to this machine.
const DefaultShareListen = "127.0.0.1:0"

// ShareListen is the address (host:port, port 0 any free one) an agent
// reads the panes shared with it on.
func ShareListen() string {
	if g := loadGlobal(); g.ShareListen != "" {
		return g.ShareListen
	}
	return DefaultShareListen
}

// Restore holds the settings of saved tabs and panes.
type Restore struct {
	Layout   bool
	Text     bool
	Lines    int
	Interval time.Duration // 0: no periodic snapshots
	MaxBytes int64
	MaxAge   time.Duration
}

// Upper bounds of the restore* keys, applied before converting to durations
// and byte sizes so that they cannot overflow.
const (
	maxRestoreLines    = 1000
	maxRestoreInterval = 7 * 24 * 60 // minutes
	maxRestoreMB       = 10240
	maxRestoreDays     = 3650
)

// RestoreSettings reads the restore* keys of config.yaml; absent, negative,
// zero (restore_interval: 0 means off) or ill-typed values fall back to the
// defaults, too large ones are cut to the maximum.
func RestoreSettings() Restore {
	g := loadGlobal()
	flag := func(v *rawValue, def bool) bool {
		var p *bool
		if !v.decode("", &p) || p == nil {
			return def
		}
		return *p
	}
	num := func(v *rawValue, def, hi int, zero bool) int {
		var p *int
		if !v.decode("!!int", &p) || p == nil || *p < 0 || (*p == 0 && !zero) {
			return def
		}
		return min(*p, hi)
	}
	return Restore{
		Layout:   flag(g.RestoreLayout, true),
		Text:     flag(g.RestoreText, false),
		Lines:    num(g.RestoreLines, 100, maxRestoreLines, false),
		Interval: time.Duration(num(g.RestoreInterval, 30, maxRestoreInterval, true)) * time.Minute,
		MaxBytes: int64(num(g.RestoreMaxMB, 10, maxRestoreMB, false)) << 20,
		MaxAge:   time.Duration(num(g.RestoreDays, 30, maxRestoreDays, false)) * 24 * time.Hour,
	}
}
