package share

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

const (
	defWait  = 30 * time.Second
	maxWait  = 120 * time.Second
	defQuiet = 500 * time.Millisecond
	maxQuiet = 10 * time.Second
	defLines = 200

	// HiddenLine stands for a line written while the share was paused.
	HiddenLine = "[hidden: sharing was paused]"
)

func (s *Server) handle(w http.ResponseWriter, r *http.Request) {
	h := w.Header()
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	// a page in a browser can send requests here but, without CORS
	// headers, never read the answers; refuse them anyway
	if r.Header.Get("Origin") != "" {
		http.Error(w, "sx: not for browsers", http.StatusForbidden)
		return
	}
	sh := s.find(r.PathValue("token"))
	if sh == nil {
		http.NotFound(w, r)
		return
	}
	sh.touch()
	what, ps, paused, pauseGen := sh.state()
	if paused {
		http.Error(w, "sx: the user paused sharing; try again later", http.StatusLocked)
		return
	}
	op := r.PathValue("op")
	if op == "" {
		s.help(w, r, what, ps)
		return
	}
	if op == "panes" {
		out := []map[string]any{}
		for _, p := range ps {
			t := p.Src.Text(math.MaxInt)
			out = append(out, map[string]any{"pane": p.ID, "host": p.Host, "tab": p.Tab, "state": p.State,
				"cols": t.Cols, "rows": t.Rows, "seq": t.Seq})
		}
		writeJSON(w, map[string]any{"shared": what, "panes": out})
		return
	}
	if op != "screen" && op != "lines" && op != "wait" {
		http.Error(w, "sx: unknown path; the share's URL lists the paths", http.StatusNotFound)
		return
	}
	p, err := pick(ps, r.URL.Query().Get("pane"))
	if err != nil {
		http.Error(w, "sx: "+err.Error(), http.StatusBadRequest)
		return
	}
	switch op {
	case "screen":
		sh.screen(w, r, p, pauseGen)
	case "lines":
		sh.lines(w, r, p, pauseGen)
	case "wait":
		sh.wait(w, r, p)
	}
}

func (sh *Share) touch() {
	sh.mu.Lock()
	sh.read = time.Now()
	sh.mu.Unlock()
	select {
	case sh.srv.reads <- struct{}{}:
	default:
	}
}

func pick(ps []Pane, q string) (Pane, error) {
	if q == "" {
		switch len(ps) {
		case 0:
			return Pane{}, fmt.Errorf("no pane is shared now")
		case 1:
			return ps[0], nil
		}
		return Pane{}, fmt.Errorf("%d panes are shared: add pane=N (see panes)", len(ps))
	}
	id, err := strconv.Atoi(q)
	if err == nil {
		for _, p := range ps {
			if p.ID == id {
				return p, nil
			}
		}
	}
	return Pane{}, fmt.Errorf("no pane %s (see panes)", q)
}

func hide(p Pane, t *Text) {
	for i, l := range t.Lines {
		if l != "" && hidden(p.Pauses, t.Clear, t.First+i, l) {
			t.Lines[i] = HiddenLine
		}
	}
}

// hidden tells whether line n with text l falls under a pause.
func hidden(ps []Pause, clear uint64, n int, l string) bool {
	for _, p := range ps {
		if p.Clear != clear || n < p.From || n >= p.To+p.Rows {
			continue
		}
		if n >= p.From+p.Rows || p.Before[n] != l {
			return true
		}
	}
	return false
}

func (sh *Share) unchanged(w http.ResponseWriter, gen uint64) bool {
	sh.mu.Lock()
	ok := !sh.paused && sh.pauseGen == gen
	sh.mu.Unlock()
	if !ok {
		http.Error(w, "sx: the user paused sharing; try again later", http.StatusLocked)
	}
	return ok
}

func (sh *Share) screen(w http.ResponseWriter, r *http.Request, p Pane, gen uint64) {
	t := p.Src.Text(math.MaxInt)
	if !sh.unchanged(w, gen) {
		return
	}
	hide(p, &t)
	if r.URL.Query().Get("format") == "text" {
		writeText(w, t.Lines)
		return
	}
	var cur any
	if t.CurX >= 0 {
		cur = map[string]int{"x": t.CurX, "y": t.CurY}
	}
	writeJSON(w, map[string]any{"pane": p.ID, "host": p.Host, "state": p.State, "cols": t.Cols, "rows": t.Rows,
		"cursor": cur, "alt": t.Alt, "seq": t.Seq, "lines": t.Lines})
}

func (sh *Share) lines(w http.ResponseWriter, r *http.Request, p Pane, gen uint64) {
	q := r.URL.Query()
	n := defLines
	if v := q.Get("n"); v != "" {
		k, err := strconv.Atoi(v)
		if err != nil || k < 1 {
			http.Error(w, "sx: n is a number of lines", http.StatusBadRequest)
			return
		}
		n = k
	}
	var t Text
	reset, skipped := false, 0
	if v := q.Get("from"); v != "" {
		from, err := strconv.Atoi(v)
		if err != nil || from < 0 {
			http.Error(w, "sx: from is a line number, the next of the last answer", http.StatusBadRequest)
			return
		}
		t = p.Src.Text(from)
		if from > t.Screen { // the pane's terminal started again (a reconnect)
			reset = true
			t = p.Src.Text(0)
		} else {
			skipped = max(0, t.First-from)
		}
	} else {
		t = p.Src.Text(0)
		if k := len(t.Lines) - n; k > 0 {
			t.Lines, t.First = t.Lines[k:], t.First+k
		}
	}
	if !sh.unchanged(w, gen) {
		return
	}
	hide(p, &t)
	if q.Get("format") == "text" {
		w.Header().Set("Sx-Next", strconv.Itoa(t.Screen))
		writeText(w, t.Lines)
		return
	}
	writeJSON(w, map[string]any{"pane": p.ID, "host": p.Host, "state": p.State, "first": t.First, "next": t.Screen,
		"seq": t.Seq, "reset": reset, "skipped": skipped, "lines": t.Lines})
}

func (sh *Share) wait(w http.ResponseWriter, r *http.Request, p Pane) {
	q := r.URL.Query()
	secs := func(name string, def, hi time.Duration) (time.Duration, bool) {
		v := q.Get(name)
		if v == "" {
			return def, true
		}
		f, err := strconv.ParseFloat(v, 64)
		if err != nil || f < 0 || math.IsNaN(f) {
			return 0, false
		}
		return min(hi, time.Duration(f*float64(time.Second))), true
	}
	timeout, ok1 := secs("timeout", defWait, maxWait)
	quiet, ok2 := secs("quiet", defQuiet, maxQuiet)
	var want uint64
	var err error
	if v := q.Get("seq"); v != "" {
		want, err = strconv.ParseUint(v, 10, 64)
	}
	if !ok1 || !ok2 || err != nil {
		http.Error(w, "sx: timeout and quiet are seconds, seq the seq of an answer", http.StatusBadRequest)
		return
	}
	end := time.NewTimer(timeout)
	defer end.Stop()
	cur, ch := p.Src.Wait()
	changed := q.Get("seq") != "" && cur != want
	if !changed {
		select {
		case <-ch:
			changed = true
		case <-end.C:
		case <-r.Context().Done():
			return
		}
	}
	for changed {
		_, ch = p.Src.Wait()
		t := time.NewTimer(quiet)
		select {
		case <-ch:
			t.Stop()
			continue
		case <-t.C:
		case <-end.C:
		case <-r.Context().Done():
			t.Stop()
			return
		}
		break
	}
	cur, _ = p.Src.Wait()
	_, ps, paused, _ := sh.state()
	if paused {
		http.Error(w, "sx: the user paused sharing; try again later", http.StatusLocked)
		return
	}
	state := "closed"
	for _, x := range ps {
		if x.ID == p.ID {
			state = x.State
		}
	}
	writeJSON(w, map[string]any{"pane": p.ID, "seq": cur, "changed": changed, "state": state})
}

func (s *Server) help(w http.ResponseWriter, r *http.Request, what string, ps []Pane) {
	scheme, curl := "http", "curl -s"
	if r.TLS != nil {
		s.mu.Lock()
		scheme, curl = "https", "curl -sk --pinnedpubkey "+s.pin
		s.mu.Unlock()
	}
	base := scheme + "://" + r.Host + "/" + r.PathValue("token")
	pane := ""
	if len(ps) > 1 {
		pane = "pane=1&"
	}
	var b strings.Builder
	fmt.Fprintf(&b, `sx: a read-only view of terminal panes a person shares with you (%s).
They type and run the commands; you see their screen and cannot type.
Suggest commands to the person instead of asking to be given input.

Paths (GET), JSON unless format=text:
  %[2]s '%[3]s/panes'
      the shared panes: pane (its id), host, state, cols, rows, seq
  %[2]s '%[3]s/screen?%[4]sformat=text'
      the screen as shown; JSON also has the cursor and alt (a full-screen program)
  %[2]s '%[3]s/lines?%[4]sn=200'
      the last 200 lines of history and screen (n, default 200; 1000 lines of
      history are kept)
  %[2]s '%[3]s/lines?%[4]sfrom=N'
      lines from number N: pass "next" of the last answer to read only what is
      new. Lines before "next" are final, the rest is the live screen and may
      still change; "skipped" lines left the history before you read them;
      "reset" means the pane started again (a reconnect)
  %[2]s '%[3]s/wait?%[4]sseq=S'
      waits until the screen changes from seq S (of any answer) and then
      stays quiet for 0.5 s (quiet=, seconds), 30 s at most (timeout=, up
      to 120): the command printed its output; "changed" false on timeout
`, what, curl, base, pane)
	if len(ps) > 1 {
		b.WriteString("pane=N picks a pane; with one pane shared it may be left out.\n")
	}
	b.WriteString(`423: the person paused sharing for now; read again later.
404: no such token; another share of the same sx may still be live.
     After the last share ends sx closes the server: a refused connection
     means sharing has ended.
A pause hides the lines it wrote or scrolled and the screen lines it changed
or added: they read "` + HiddenLine + `" until they scroll away or the
screen is cleared (a full-screen program quitting counts). Lines that were
on the screen before the pause stay as they were.

Shared panes:
`)
	for _, p := range ps {
		fmt.Fprintf(&b, "  pane=%d  %s  (tab %s, %s)\n", p.ID, p.Host, p.Tab, p.State)
	}
	if len(ps) == 0 {
		b.WriteString("  none now\n")
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	_, _ = w.Write([]byte(b.String()))
}

func writeJSON(w http.ResponseWriter, v any) {
	b, err := json.Marshal(v)
	if err != nil {
		http.Error(w, "sx: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write(append(b, '\n'))
}

func writeText(w http.ResponseWriter, lines []string) {
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	var b strings.Builder
	for _, l := range lines {
		b.WriteString(l)
		b.WriteByte('\n')
	}
	_, _ = w.Write([]byte(b.String()))
}
