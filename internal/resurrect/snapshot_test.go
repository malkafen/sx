package resurrect

import (
	"bytes"
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"
)

func TestTreeErrors(t *testing.T) {
	leaf := &Node{Pane: &Pane{Local: true}}
	empty := &Node{Pane: &Pane{}}
	split := func(r float64) *Node { return &Node{Ratio: r, A: leaf, B: leaf} }
	for _, tt := range []struct {
		name string
		root *Node
		want string
	}{
		{"missing", nil, "missing node"},
		{"pane with A", &Node{Pane: &Pane{}, A: leaf}, "pane with children"},
		{"pane with B", &Node{Pane: &Pane{}, B: leaf}, "pane with children"},
		{"target", empty, "pane without target"},
		{"missing A", &Node{B: empty}, "split without both children"},
		{"missing B", &Node{A: empty}, "split without both children"},
		{"zero before children", &Node{A: empty, B: empty}, "split ratio 0 out of (0,1)"},
		{"one", split(1), "split ratio 1 out of (0,1)"},
		{"negative", split(-0.5), "split ratio -0.5 out of (0,1)"},
		{"above one", split(1.5), "split ratio 1.5 out of (0,1)"},
		{"NaN", split(math.NaN()), "split ratio NaN out of (0,1)"},
		{"A before B", &Node{Ratio: 0.5, A: empty, B: &Node{}}, "pane without target"},
		{"nested B", &Node{Ratio: 0.5, A: leaf, B: split(1)}, "split ratio 1 out of (0,1)"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			s := Snapshot{Version: Version, Tabs: []Tab{{Num: 7, Root: tt.root}}}
			want := "tab 7: " + tt.want
			if err := s.Valid(); err == nil || err.Error() != want {
				t.Fatalf("Valid: %v, want %q", err, want)
			}
		})
	}
	for _, r := range []float64{math.Nextafter(0, 1), math.Nextafter(1, 0)} {
		s := Snapshot{Version: Version, Tabs: []Tab{{Num: 1, Root: split(r)}}}
		if err := s.Valid(); err != nil {
			t.Errorf("ratio %v: %v", r, err)
		}
	}
}

func TestTabErrors(t *testing.T) {
	first := sample().Tabs[0]
	for _, tt := range []struct {
		name string
		snap Snapshot
		want string
	}{
		{"version first", Snapshot{Version: 42, Tabs: []Tab{{}}}, "unsupported snapshot version 42"},
		{"zero before tree", Snapshot{Version: Version, Tabs: []Tab{{}}}, "bad or duplicate tab number 0"},
		{"negative", Snapshot{Version: Version, Tabs: []Tab{{Num: -3, Root: first.Root}}}, "bad or duplicate tab number -3"},
		{"duplicate before tree", Snapshot{Version: Version, Tabs: []Tab{first, {Num: 1, Tenant: "lab"}}}, "bad or duplicate tab number 1"},
		{"tab order", Snapshot{Version: Version, Tabs: []Tab{{Num: 9}, {}}}, "tab 9: missing node"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			if err := tt.snap.Valid(); err == nil || err.Error() != tt.want {
				t.Fatalf("Valid: %v, want %q", err, tt.want)
			}
		})
	}
	second := first
	second.Tenant = "other"
	s := Snapshot{Version: Version, Tabs: []Tab{first, second}}
	if err := s.Valid(); err != nil {
		t.Fatalf("same number in different tenants: %v", err)
	}
}

func TestTabPanes(t *testing.T) {
	tab := sample().Tabs[1]
	root := tab.Root
	root.A.Pane.Tenant = "first"
	root.B.A.Pane.Tenant = "second"
	want := []*Pane{root.A.Pane, root.B.A.Pane, root.B.B.Pane}
	if got := root.Panes(); !reflect.DeepEqual(got, want) {
		t.Errorf("Panes: %v, want %v", got, want)
	}
	if got := tab.TenantOf(); got != "first" {
		t.Errorf("first pane: got %q", got)
	}
	tab.Tenant = "explicit"
	if got := tab.TenantOf(); got != "explicit" {
		t.Errorf("explicit tenant: got %q", got)
	}
	if got := (&Tab{}).TenantOf(); got != "" {
		t.Errorf("no panes: got %q", got)
	}
}

func TestSnapshotJSON(t *testing.T) {
	s := sample()
	s.Version = Version
	s.Saved = time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	s.ActiveTenant = "lab"
	s.Tabs[1].Tenant = "lab"
	web := s.Tabs[0].Root.Pane
	web.Preset, web.Saved = "work", true
	s.Tabs[1].Root.A.Pane.TextAt = s.Saved.Add(-time.Second)
	want := `{"version":1,"saved":"2026-01-02T03:04:05Z","active":2,"active_tenant":"lab","tabs":[` +
		`{"num":1,"name":"web1","root":{"pane":{"preset":"work","tenant":"lab","target":"deploy@example.com","saved":true,"focus":true}}},` +
		`{"num":2,"name":"db","tenant":"lab","zoom":true,"root":{"wide":true,"ratio":0.3,` +
		`"a":{"pane":{"tenant":"lab","target":"192.0.2.10","args":["-p","2222"],"text":["\u001b[1mok\u001b[m"],"text_at":"2026-01-02T03:04:04Z"}},` +
		`"b":{"ratio":0.5,"a":{"pane":{"tenant":"lab","name":"shell","local":true}},` +
		`"b":{"pane":{"tenant":"lab","target":"user@192.0.2.11","command":true,"sync":true,"passthrough":true}}}}}]}`
	got, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, []byte(want)) {
		t.Fatalf("JSON:\n%s\nwant:\n%s", got, want)
	}
}

func TestLoadLegacy(t *testing.T) {
	const doc = `{"version":1,"saved":"2025-02-03T04:05:06Z","active":4,"tabs":[` +
		`{"num":4,"name":"web","root":{"pane":{"tenant":"lab","target":"example.com","text":["hello"]}}}]}`
	s, _ := newStore(t)
	id := newIdentity(t)
	writeFile(t, s.KeyFile, []byte(id.String()+"\n"))
	want := &Snapshot{
		Version: 1, Saved: time.Date(2025, 2, 3, 4, 5, 6, 0, time.UTC), Active: 4,
		Tabs: []Tab{{Num: 4, Name: "web", Root: &Node{Pane: &Pane{
			Tenant: "lab", Target: "example.com", Text: []string{"hello"},
		}}}},
	}
	writeFile(t, snapshotPath(s, want.Saved), encrypt(t, id, doc))
	got, err := s.Load()
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("Load: %+v, %v, want %+v", got, err, want)
	}
}
