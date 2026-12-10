package server

import (
	"encoding/json"
	"errors"
	"fmt"
	"time"
)

// Request asks the TUI of a running server about its panes; see Ask.
type Request struct {
	Op     string   `json:"op"`               // "panes", "capture", "send"
	Tenant string   `json:"tenant,omitempty"` // panes: only this tenant's; else the tenant of a short Pane
	Pane   string   `json:"pane,omitempty"`   // capture, send: the pane, see sx pane -h
	Lines  int      `json:"lines,omitempty"`  // capture: this many last lines of history and screen; 0: the screen
	Text   string   `json:"text,omitempty"`   // send: typed as is
	Keys   []string `json:"keys,omitempty"`   // send: then these keys, e.g. enter, C-c, up
}

// Pane describes an open pane of the TUI.
type Pane struct {
	ID      string `json:"id"` // tenant/tab.pane, e.g. lab/2.1
	Tenant  string `json:"tenant"`
	Tab     int    `json:"tab"`  // the tab's number in the tab bar
	Pane    int    `json:"pane"` // 1.. left to right, top to bottom
	Host    string `json:"host"` // saved host name, address, or "local"
	Name    string `json:"name"` // the tab's name
	State   string `json:"state"`
	Focused bool   `json:"focused"` // the focused pane of the tab shown
	Cols    int    `json:"cols"`
	Rows    int    `json:"rows"`
}

// Reply is the TUI's answer to a Request.
type Reply struct {
	Error string   `json:"error,omitempty"`
	Panes []Pane   `json:"panes,omitempty"` // panes; capture and send: the pane
	Lines []string `json:"lines,omitempty"` // capture: plain text, oldest first
}

// askTimeout covers the server's own wait for the TUI.
const askTimeout = 15 * time.Second

// Ask sends r to the server on sock and returns the TUI's reply;
// ErrNoServer when no sx runs in the background.
func Ask(sock string, r Request) (Reply, error) {
	c, err := Dial(sock)
	if err != nil {
		return Reply{}, err
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(askTimeout))
	f := newFrameConn(c)
	f.limit = ctlMax
	req, err := json.Marshal(r)
	if err != nil {
		return Reply{}, err
	}
	if err := f.send(fRequest, req); err != nil {
		return Reply{}, err
	}
	t, p, err := f.recv()
	if err != nil {
		return Reply{}, fmt.Errorf("no reply from the running sx (an older version? restart it): %w", err)
	}
	if t != fReply {
		return Reply{}, errors.New("unexpected reply from the running sx")
	}
	var rep Reply
	if err := json.Unmarshal(p, &rep); err != nil {
		return Reply{}, err
	}
	return rep, nil
}
