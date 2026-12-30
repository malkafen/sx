package share

import (
	"math"
	"net/http"
	"net/http/httptest"
	"slices"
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
