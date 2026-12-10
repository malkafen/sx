package tui

import (
	"bytes"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/server"
)

// rw is a control socket that records what the TUI writes.
type rw struct{ bytes.Buffer }

func (*rw) Read([]byte) (int, error) { select {} }

// remoteModel has tenant lab with tab 1 (web1 | local, local focused) and
// tab 2 (web2, exited), and tenant ops with tab 1 (web1).
func remoteModel(t *testing.T) (*model, map[string]*pane) {
	t.Helper()
	m := &model{tenant: "lab", control: &rw{}}
	ps := map[string]*pane{}
	add := func(tenant, key string, r app.Request) *pane {
		p := prepared(t, r)
		ps[key] = p
		return p
	}
	web1 := add("lab", "lab/web1", app.Request{Tenant: "lab", Target: "deploy@192.0.2.1"})
	local := add("lab", "lab/local", app.Request{Tenant: "lab", Local: true})
	t1 := &tab{name: "web", tenant: "lab", num: 1, root: &node{p: web1}}
	t1.split(web1, local, true)
	t1.focus = local
	web2 := add("lab", "lab/web2", app.Request{Tenant: "lab", Target: "deploy@192.0.2.2"})
	web2.done = true
	t2 := &tab{name: "web2", tenant: "lab", num: 2, root: &node{p: web2}, focus: web2}
	o := add("ops", "ops/web1", app.Request{Tenant: "ops", Target: "deploy@192.0.2.3"})
	t3 := &tab{name: "web1", tenant: "ops", num: 1, root: &node{p: o}, focus: o}
	for _, tb := range []*tab{t1, t2, t3} {
		m.insertTab(tb)
	}
	m.switchTab(1)
	return m, ps
}

func (m *model) lastReply(t *testing.T) server.Reply {
	t.Helper()
	out := m.control.(*rw).String()
	lines := strings.Split(strings.TrimSpace(out), "\n")
	last := lines[len(lines)-1]
	rest, ok := strings.CutPrefix(last, server.CtlReply+"7 ")
	if !ok {
		t.Fatalf("no reply line: %q", out)
	}
	var rep server.Reply
	if err := json.Unmarshal([]byte(rest), &rep); err != nil {
		t.Fatal(err)
	}
	return rep
}

func TestPaneRequests(t *testing.T) {
	m, ps := remoteModel(t)
	m.answer(requestMsg{"7", server.Request{Op: "panes"}})
	rep := m.lastReply(t)
	var ids []string
	for _, p := range rep.Panes {
		ids = append(ids, p.ID+" "+p.Host+" "+p.State)
	}
	if got := strings.Join(ids, ", "); got != "lab/1.1 deploy@192.0.2.1 live, lab/1.2 local live, lab/2.1 deploy@192.0.2.2 exited, ops/1.1 deploy@192.0.2.3 live" {
		t.Fatalf("panes: %s", got)
	}
	if !rep.Panes[1].Focused || rep.Panes[0].Focused || rep.Panes[3].Focused {
		t.Fatalf("focus: %+v", rep.Panes)
	}

	for id, want := range map[string]string{
		"lab/1.1": "lab/web1", "1.2": "lab/local", "1": "lab/local", "2": "lab/web2",
		"ops/1": "ops/web1", "deploy@192.0.2.2": "lab/web2", "ops/deploy@192.0.2.3": "ops/web1",
	} {
		if p, _, err := m.findPane(id, ""); err != nil || p != ps[want] {
			t.Errorf("pane %s: %v, want %s", id, err, want)
		}
	}
	if p, _, err := m.findPane("1", "ops"); err != nil || p != ps["ops/web1"] {
		t.Errorf("tab 1 of ops: %v", err)
	}
	for id, want := range map[string]string{"3": "no pane 3", "lab/1.3": "no pane", "nosuch": "no pane"} {
		if _, _, err := m.findPane(id, ""); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("pane %s: %v, want %q", id, err, want)
		}
	}

	ps["lab/local"].scr.Write([]byte("one\r\ntwo  \r\nthree\r\nfour\r\nfive\r\nsix\r\nseven"))
	m.answer(requestMsg{"7", server.Request{Op: "capture", Pane: "2"}})
	if rep := m.lastReply(t); rep.Error != "" || rep.Panes[0].ID != "lab/2.1" {
		t.Fatalf("capture of an exited pane: %+v", rep)
	}
	m.answer(requestMsg{"7", server.Request{Op: "capture", Pane: "1.2"}})
	if rep := m.lastReply(t); strings.Join(rep.Lines, "|") != "three|four|five|six|seven" || rep.Panes[0].ID != "lab/1.2" {
		t.Fatalf("capture: %+v", rep)
	}
	m.answer(requestMsg{"7", server.Request{Op: "capture", Pane: "1.2", Lines: 6}})
	if rep := m.lastReply(t); strings.Join(rep.Lines, "|") != "two|three|four|five|six|seven" {
		t.Fatalf("capture 6 lines: %+v", rep.Lines)
	}

	m.answer(requestMsg{"7", server.Request{Op: "send", Pane: "1.2", Text: "ls", Keys: []string{"enter", "C-c", "up"}}})
	if rep := m.lastReply(t); rep.Error != "" {
		t.Fatalf("send: %s", rep.Error)
	}
	var got []byte
	for end := time.Now().Add(2 * time.Second); len(got) < 7 && time.Now().Before(end); {
		select {
		case b := <-ps["lab/local"].scr.q:
			got = append(got, b...)
		case <-time.After(100 * time.Millisecond):
		}
	}
	if string(got) != "ls\r\x03\x1b[A" {
		t.Fatalf("typed %q", got)
	}
	if !strings.Contains(m.status, "sx pane send → lab/1.2") {
		t.Fatalf("status %q", m.status)
	}
	for r, want := range map[*server.Request]string{
		{Op: "send", Pane: "2", Text: "x"}:               "pane lab/2.1 (deploy@192.0.2.2) is exited",
		{Op: "send", Pane: "1.2", Keys: []string{"C-1"}}: `unknown key "C-1"`,
		{Op: "capture", Pane: "lab"}:                     "no pane lab",
		{Op: "nosuch"}:                                   `unknown request "nosuch"`,
	} {
		m.answer(requestMsg{"7", *r})
		if rep := m.lastReply(t); !strings.Contains(rep.Error, want) {
			t.Errorf("%+v: %q, want %q", *r, rep.Error, want)
		}
	}
}
