package resurrect

import (
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Version of the snapshot format.
const Version = 1

// Snapshot is the saved state of all tabs.
type Snapshot struct {
	Version int       `json:"version"`
	Saved   time.Time `json:"saved"`
	Active  int       `json:"active,omitempty"` // number (Tab.Num) of the shown tab, 0 = host list
	// ActiveTenant is the tenant of the shown tab; "": older snapshots,
	// whose numbers are unique across tenants
	ActiveTenant string `json:"active_tenant,omitempty"`
	Tabs         []Tab  `json:"tabs"`
}

// Tab is one tab and its pane tree; Num is unique within its tenant.
type Tab struct {
	Num    int    `json:"num"`
	Name   string `json:"name"`
	Tenant string `json:"tenant,omitempty"` // "": the tenant of the first pane (older snapshots)
	Zoom   bool   `json:"zoom,omitempty"`
	Root   *Node  `json:"root"`
}

// TenantOf is the tenant the tab belongs to.
func (t *Tab) TenantOf() string {
	if t.Tenant != "" {
		return t.Tenant
	}
	if ps := t.Root.Panes(); len(ps) > 0 {
		return ps[0].Tenant
	}
	return ""
}

// Node is a leaf (Pane != nil) or a split of A and B: side by side when Wide, else A above B; Ratio is A's share.
type Node struct {
	Pane  *Pane   `json:"pane,omitempty"`
	Wide  bool    `json:"wide,omitempty"`
	Ratio float64 `json:"ratio,omitempty"`
	A     *Node   `json:"a,omitempty"`
	B     *Node   `json:"b,omitempty"`
}

// Pane is the connect request of one session.
type Pane struct {
	Preset      string    `json:"preset,omitempty"`
	Tenant      string    `json:"tenant"`
	Target      string    `json:"target,omitempty"`
	Args        []string  `json:"args,omitempty"`
	Name        string    `json:"name,omitempty"`
	Local       bool      `json:"local,omitempty"`
	Saved       bool      `json:"saved,omitempty"`   // Target named a saved host: not retried as an address
	Command     bool      `json:"command,omitempty"` // runs a remote command: not reconnected by itself
	Focus       bool      `json:"focus,omitempty"`
	Sync        bool      `json:"sync,omitempty"`
	Passthrough bool      `json:"passthrough,omitempty"`
	Text        []string  `json:"text,omitempty"`   // last lines, oldest first, with SGR styling
	TextAt      time.Time `json:"text_at,omitzero"` // when Text was captured; zero: Snapshot.Saved
}

// Panes returns the leaves left to right, top to bottom.
func (n *Node) Panes() []*Pane {
	if n == nil {
		return nil
	}
	if n.Pane != nil {
		return []*Pane{n.Pane}
	}
	return append(n.A.Panes(), n.B.Panes()...)
}

func (n *Node) valid() error {
	switch {
	case n == nil:
		return errors.New("missing node")
	case n.Pane != nil:
		return n.validLeaf()
	case n.A == nil || n.B == nil:
		return errors.New("split without both children")
	case !(n.Ratio > 0 && n.Ratio < 1):
		return fmt.Errorf("split ratio %v out of (0,1)", n.Ratio)
	}
	if err := n.A.valid(); err != nil {
		return err
	}
	return n.B.valid()
}

func (n *Node) validLeaf() error {
	if n.A != nil || n.B != nil {
		return errors.New("pane with children")
	}
	if n.Pane.Target == "" && !n.Pane.Local {
		return errors.New("pane without target")
	}
	return nil
}

// Valid checks the version and every tab's tree.
func (s *Snapshot) Valid() error {
	if s.Version != Version {
		return fmt.Errorf("unsupported snapshot version %d", s.Version)
	}
	type key struct {
		tenant string
		num    int
	}
	seen := map[key]bool{}
	for _, t := range s.Tabs {
		k := key{t.TenantOf(), t.Num}
		if t.Num < 1 || seen[k] {
			return fmt.Errorf("bad or duplicate tab number %d", t.Num)
		}
		seen[k] = true
		if err := t.Root.valid(); err != nil {
			return fmt.Errorf("tab %d: %w", t.Num, err)
		}
	}
	return nil
}

func contentHash(snap *Snapshot) ([sha256.Size]byte, error) {
	c := *snap
	c.Saved = time.Time{}
	b, err := json.Marshal(&c)
	return sha256.Sum256(b), err
}
