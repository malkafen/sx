package share

import (
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"
)

func shareForRequest(ps ...Pane) *Share {
	s := NewServer()
	sh := &Share{srv: s, token: "test", done: make(chan struct{})}
	s.shares = []*Share{sh}
	sh.SetPanes("tab", ps)
	return sh
}

func shareRequest(token, op, query string) *http.Request {
	r := httptest.NewRequest(http.MethodGet, "/"+token+"/"+op+query, nil)
	r.SetPathValue("token", token)
	r.SetPathValue("op", op)
	return r
}

func TestShareRequestOrder(t *testing.T) {
	for _, tc := range []struct {
		name, token, op string
		browser, paused bool
		status          int
		body            string
		read            bool
	}{
		{"origin before token", "other", "unknown", true, true, 403, "sx: not for browsers\n", false},
		{"origin before read", "test", "unknown", true, true, 403, "sx: not for browsers\n", false},
		{"token before path", "other", "unknown", false, false, 404, "404 page not found\n", false},
		{"pause before path", "test", "unknown", false, true, 423, "sx: the user paused sharing; try again later\n", true},
		{"path before pane", "test", "unknown", false, false, 404, "sx: unknown path; the share's URL lists the paths\n", true},
		{"pane before lines", "test", "lines", false, false, 400, "sx: no pane 7 (see panes)\n", true},
		{"empty list", "test", "panes", false, false, 200, `{"panes":[],"shared":"tab"}` + "\n", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sh := shareForRequest()
			sh.SetPaused(tc.paused)
			r := shareRequest(tc.token, tc.op, "?pane=7&n=bad")
			if tc.browser {
				r.Header.Set("Origin", "https://example.com")
			}
			w := httptest.NewRecorder()
			sh.srv.handle(w, r)
			if w.Code != tc.status || w.Body.String() != tc.body {
				t.Fatalf("got %d %q, want %d %q", w.Code, w.Body.String(), tc.status, tc.body)
			}
			h := w.Result().Header
			if h.Get("Cache-Control") != "no-store" || h.Get("X-Content-Type-Options") != "nosniff" {
				t.Fatalf("headers %v", h)
			}
			checkRead(t, sh, tc.read)
		})
	}
}

func checkRead(t *testing.T, sh *Share, want bool) {
	t.Helper()
	notified := false
	select {
	case <-sh.srv.Reads():
		notified = true
	default:
	}
	read := !sh.LastRead().IsZero()
	if notified != want || read != want {
		t.Errorf("notification %v, last read %v, want read %v", notified, sh.LastRead(), want)
	}
}

func TestShareReadBeforeOutput(t *testing.T) {
	src := &blockingSource{started: make(chan struct{}), release: make(chan struct{})}
	sh := shareForRequest(Pane{ID: 1, Src: src})
	r := shareRequest("test", "screen", "")
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		sh.srv.handle(w, r)
		close(done)
	}()
	select {
	case <-src.started:
		checkRead(t, sh, true)
	case <-time.After(30 * time.Second):
		t.Error("screen read did not start")
	}
	close(src.release)
	select {
	case <-done:
		if w.Code != http.StatusOK {
			t.Fatalf("status %d", w.Code)
		}
	case <-time.After(30 * time.Second):
		t.Fatal("screen read did not finish")
	}
}

type listedPane struct {
	fake
	requests []int
}

func (p *listedPane) Text(from int) Text {
	p.requests = append(p.requests, from)
	return p.fake.Text(from)
}

func TestSharePaneList(t *testing.T) {
	web, db := &listedPane{}, &listedPane{}
	web.seq, db.seq = 9, 2
	sh := shareForRequest(
		Pane{ID: 3, Host: "web", Tab: "one", State: "live", Src: web},
		Pane{ID: 1, Host: "db", Tab: "two", State: "exited", Src: db},
	)
	w := httptest.NewRecorder()
	sh.srv.handle(w, shareRequest("test", "panes", "?pane=3"))
	if !slices.Equal(web.requests, []int{math.MaxInt}) || !slices.Equal(db.requests, []int{math.MaxInt}) {
		t.Fatalf("viewport requests: %v, %v", web.requests, db.requests)
	}
	want := `{"panes":[{"cols":80,"host":"web","pane":3,"rows":24,"seq":9,"state":"live","tab":"one"},` +
		`{"cols":80,"host":"db","pane":1,"rows":24,"seq":2,"state":"exited","tab":"two"}],"shared":"tab"}` + "\n"
	if w.Code != http.StatusOK || w.Body.String() != want || w.Result().Header.Get("Content-Type") != "application/json" {
		t.Fatalf("panes: %d %q %v", w.Code, w.Body.String(), w.Header())
	}
}

func TestShareInvalidLineRange(t *testing.T) {
	const badCount = "sx: n is a number of lines\n"
	const badFrom = "sx: from is a line number, the next of the last answer\n"
	for _, tc := range []struct{ query, want string }{
		{"?n=bad&from=-1", badCount},
		{"?n=0&from=1", badCount},
		{"?n=-1", badCount},
		{"?from=bad", badFrom},
		{"?n=1&from=-1", badFrom},
	} {
		src := &listedPane{}
		sh := shareForRequest(Pane{ID: 1, Src: src})
		w := httptest.NewRecorder()
		sh.srv.handle(w, shareRequest("test", "lines", tc.query))
		if w.Code != http.StatusBadRequest || w.Body.String() != tc.want || len(src.requests) != 0 {
			t.Errorf("%s: got %d %q, reads %v", tc.query, w.Code, w.Body.String(), src.requests)
		}
	}
}

type growingPane struct{ listedPane }

func (p *growingPane) Text(from int) Text {
	t := p.listedPane.Text(from)
	p.add("new")
	return t
}

func TestShareLineRangeText(t *testing.T) {
	for _, tc := range []struct {
		query      string
		reads      []int
		body, next string
	}{
		{"n=1", []int{0}, "b\n", "2"},
		{"from=0&n=1", []int{0}, "h0\nh1\na\nb\n", "2"},
		{"from=1&n=1", []int{1}, "h1\na\nb\n", "2"},
		{"from=2", []int{2}, "a\nb\n", "2"},
		{"from=3&n=1", []int{3, 0}, "h0\nh1\nnew\na\nb\n", "3"},
		{"from=7&n=1", []int{7, 0}, "h0\nh1\nnew\na\nb\n", "3"},
	} {
		src := &growingPane{}
		src.hist, src.screen = []string{"h0", "h1"}, []string{"a", "b"}
		sh := shareForRequest(Pane{ID: 1, Src: src})
		w := httptest.NewRecorder()
		sh.srv.handle(w, shareRequest("test", "lines", "?format=text&"+tc.query))
		if !slices.Equal(src.requests, tc.reads) {
			t.Errorf("%s: reads %v, want %v", tc.query, src.requests, tc.reads)
		}
		h := w.Result().Header
		if w.Code != http.StatusOK || w.Body.String() != tc.body ||
			h.Get("Sx-Next") != tc.next || h.Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Errorf("%s: got %d %q, headers %v", tc.query, w.Code, w.Body.String(), h)
		}
	}
}

func TestShareDefaultLineCount(t *testing.T) {
	src := &fake{hist: make([]string, 200), screen: []string{"live"}}
	src.hist[0] = "outside the last 200 lines"
	sh := shareForRequest(Pane{ID: 1, Src: src})
	for _, query := range []string{"?format=text", "?format=text&n="} {
		w := httptest.NewRecorder()
		sh.srv.handle(w, shareRequest("test", "lines", query))
		if w.Code != http.StatusOK || w.Body.String() != strings.Repeat("\n", 199)+"live\n" {
			t.Errorf("%s: got %d %q", query, w.Code, w.Body.String())
		}
	}
}

func TestShareHelpPanes(t *testing.T) {
	web := Pane{ID: 3, Host: "web", Tab: "2 web", State: "live", Src: &fake{}}
	db := Pane{ID: 1, Host: "db", Tab: "3 db", State: "not connected", Src: &fake{}}
	const webLine = "  pane=3  web  (tab 2 web, live)\n"
	const dbLine = "  pane=1  db  (tab 3 db, not connected)\n"
	for _, tc := range []struct {
		panes       []Pane
		param, list string
	}{
		{nil, "", "  none now\n"},
		{[]Pane{web}, "", webLine},
		{[]Pane{web, db}, "pane=3&", webLine + dbLine},
		{[]Pane{db, web}, "pane=1&", dbLine + webLine},
	} {
		sh := shareForRequest(tc.panes...)
		w := httptest.NewRecorder()
		r := shareRequest("test", "", "")
		r.Host = "example.com:8123"
		sh.srv.handle(w, r)
		if w.Code != http.StatusOK || w.Result().Header.Get("Content-Type") != "text/plain; charset=utf-8" {
			t.Fatalf("help: %d %v", w.Code, w.Header())
		}
		help, list, found := strings.Cut(w.Body.String(), "\n\nShared panes:\n")
		if !found || list != tc.list {
			t.Errorf("%d panes: got list %q, want %q", len(tc.panes), list, tc.list)
		}
		if strings.Contains(help, "pane=N picks a pane") != (tc.param != "") {
			t.Errorf("%d panes: wrong pane selection hint", len(tc.panes))
		}
		for _, path := range []string{
			"panes",
			"screen?" + tc.param + "format=text",
			"lines?" + tc.param + "n=200",
			"lines?" + tc.param + "from=N",
			"wait?" + tc.param + "seq=S",
		} {
			if !strings.Contains(help, "curl -s 'http://example.com:8123/test/"+path+"'\n") {
				t.Errorf("%d panes: missing command for %s", len(tc.panes), path)
			}
		}
	}
}

func TestShareHelpAfterPaneClosed(t *testing.T) {
	second := Pane{ID: 2, State: "live", Src: &fake{screen: []string{"second"}}}
	third := Pane{ID: 3, State: "live", Src: &fake{}}
	sh := shareForRequest(Pane{ID: 1, Src: &fake{}}, second, third)
	sh.SetPanes("tab", []Pane{second, third})
	help := httptest.NewRecorder()
	sh.srv.handle(help, shareRequest("test", "", ""))
	for _, op := range []string{"screen", "lines"} {
		_, tail, ok := strings.Cut(help.Body.String(), "/test/"+op+"?")
		query, _, end := strings.Cut(tail, "'")
		if !ok || !end {
			t.Fatalf("missing %s example", op)
		}
		w := httptest.NewRecorder()
		sh.srv.handle(w, shareRequest("test", op, "?"+query))
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "second") {
			t.Errorf("%s?%s: got %d %q", op, query, w.Code, w.Body.String())
		}
	}
}
