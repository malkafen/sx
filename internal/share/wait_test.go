package share

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"testing/synctest"
	"time"
)

func TestWaitInvalidQuery(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		for _, query := range []string{
			"timeout=bad", "timeout=-0.1", "timeout=NaN",
			"quiet=bad", "quiet=-1", "quiet=NaN",
			"timeout=Inf", "timeout=-Inf", "timeout=1e309",
			"quiet=Inf", "quiet=%2BInfinity", "quiet=-Inf",
			"seq=-1", "seq=1.5", "seq=18446744073709551616",
		} {
			src := &fake{}
			sh := shareForRequest(Pane{ID: 1, Src: src})
			w := httptest.NewRecorder()
			sh.srv.handle(w, shareRequest("test", "wait", "?"+query))
			const want = "sx: timeout and quiet are seconds, seq the seq of an answer\n"
			if w.Code != http.StatusBadRequest || w.Body.String() != want || src.wake != nil {
				t.Errorf("%s: got %d %q, waited %v", query, w.Code, w.Body.String(), src.wake != nil)
			}
		}
	})
}

func TestWaitDurations(t *testing.T) {
	const unchanged = `{"changed":false,"pane":1,"seq":4,"state":"live"}` + "\n"
	const changed = `{"changed":true,"pane":1,"seq":4,"state":"live"}` + "\n"
	for _, tc := range []struct {
		query   string
		elapsed time.Duration
		body    string
	}{
		{"", 30 * time.Second, unchanged},
		{"?seq=&timeout=0", 0, unchanged},
		{"?seq=4&timeout=121", 120 * time.Second, unchanged},
		{"?timeout=1e30", 120 * time.Second, unchanged},
		{"?timeout=1.7976931348623157e308", 120 * time.Second, unchanged},
		{"?seq=0", 500 * time.Millisecond, changed},
		{"?seq=18446744073709551615&quiet=0", 0, changed},
		{"?seq=5&quiet=11", 10 * time.Second, changed},
		{"?seq=3&quiet=1e30", 10 * time.Second, changed},
		{"?seq=3&timeout=1e30&quiet=1e30", 10 * time.Second, changed},
		{"?seq=3&timeout=0.125&quiet=1", 125 * time.Millisecond, changed},
	} {
		synctest.Test(t, func(t *testing.T) {
			sh := shareForRequest(Pane{ID: 1, State: "live", Src: &fake{seq: 4}})
			w := httptest.NewRecorder()
			start := time.Now()
			sh.srv.handle(w, shareRequest("test", "wait", tc.query))
			if d := time.Since(start); w.Code != http.StatusOK || w.Body.String() != tc.body || d != tc.elapsed {
				t.Errorf("%s: got %d %q after %v, want %q after %v", tc.query, w.Code, w.Body.String(), d, tc.body, tc.elapsed)
			}
		})
	}
}

func TestWaitTotalTimeout(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		src := &fake{}
		sh := shareForRequest(Pane{ID: 1, State: "live", Src: src})
		time.AfterFunc(400*time.Millisecond, func() { src.add("first") })
		time.AfterFunc(800*time.Millisecond, func() { src.add("second") })
		w := httptest.NewRecorder()
		start := time.Now()
		sh.srv.handle(w, shareRequest("test", "wait", "?timeout=1&quiet=0.5"))
		const want = `{"changed":true,"pane":1,"seq":2,"state":"live"}` + "\n"
		if d := time.Since(start); d != time.Second || w.Code != http.StatusOK || w.Body.String() != want {
			t.Errorf("got %d %q after %v", w.Code, w.Body.String(), d)
		}
	})
}

func TestWaitInterrupted(t *testing.T) {
	for _, tc := range []struct {
		name, query string
		stop        bool
		code        int
		body        string
	}{
		{"cancel before output", "?seq=0", false, 0, ""},
		{"cancel during quiet", "?seq=1", false, 0, ""},
		{"stop during quiet", "?seq=1", true, 404, "404 page not found\n"},
	} {
		synctest.Test(t, func(t *testing.T) {
			sh := shareForRequest(Pane{ID: 1, Src: &fake{}})
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			time.AfterFunc(100*time.Millisecond, func() {
				if tc.stop {
					sh.srv.Stop(sh)
				} else {
					cancel()
				}
			})
			w := httptest.NewRecorder()
			w.Code = 0
			start := time.Now()
			r := shareRequest("test", "wait", tc.query).WithContext(ctx)
			sh.srv.handle(w, r)
			if d := time.Since(start); d != 100*time.Millisecond || w.Code != tc.code || w.Body.String() != tc.body {
				t.Errorf("%s: got %d %q after %v", tc.name, w.Code, w.Body.String(), d)
			}
		})
	}
}

func TestWaitPaneChanges(t *testing.T) {
	for _, tc := range []struct {
		name   string
		update func(*Share)
		code   int
		body   string
	}{
		{"exit", func(sh *Share) {
			sh.SetPanes("tab", []Pane{{ID: 1, State: "exited", Src: &fake{seq: 9}}})
		}, 200, `{"changed":true,"pane":1,"seq":5,"state":"exited"}` + "\n"},
		{"closed", func(sh *Share) {
			sh.SetPanes("tab", []Pane{{ID: 2, State: "live", Src: &fake{seq: 9}}})
		}, 200, `{"changed":true,"pane":1,"seq":5,"state":"closed"}` + "\n"},
		{"pause and resume", func(sh *Share) {
			sh.SetPaused(true)
			sh.SetPaused(false)
		}, 423, "sx: the user paused sharing; try again later\n"},
	} {
		synctest.Test(t, func(t *testing.T) {
			src := &fake{seq: 4}
			sh := shareForRequest(Pane{ID: 1, State: "live", Src: src})
			time.AfterFunc(100*time.Millisecond, func() { src.add("last") })
			time.AfterFunc(200*time.Millisecond, func() { tc.update(sh) })
			start := time.Now()
			w := httptest.NewRecorder()
			sh.srv.handle(w, shareRequest("test", "wait", "?seq=3&quiet=0.25"))
			if d := time.Since(start); d != 350*time.Millisecond || w.Code != tc.code || w.Body.String() != tc.body {
				t.Errorf("%s: got %d %q after %v", tc.name, w.Code, w.Body.String(), d)
			}
		})
	}
}

func TestWaitPauseWithoutOutput(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		sh := shareForRequest(Pane{ID: 1, State: "live", Src: &fake{}})
		time.AfterFunc(100*time.Millisecond, func() {
			sh.SetPaused(true)
			sh.SetPaused(false)
		})
		w := httptest.NewRecorder()
		start := time.Now()
		sh.srv.handle(w, shareRequest("test", "wait", "?seq=0&timeout=1"))
		const want = "sx: the user paused sharing; try again later\n"
		if d := time.Since(start); d != time.Second || w.Code != http.StatusLocked || w.Body.String() != want {
			t.Errorf("got %d %q after %v", w.Code, w.Body.String(), d)
		}
	})
}

type finalWaitSource struct {
	fake
	remaining int
	update    func()
}

func (s *finalWaitSource) Wait() (uint64, <-chan struct{}) {
	s.remaining--
	if s.remaining == 0 {
		s.update()
	}
	return s.fake.Wait()
}

func TestWaitFinalRead(t *testing.T) {
	const paused = "sx: the user paused sharing; try again later\n"
	for _, tc := range []struct {
		query string
		reads int
		pause bool
		code  int
		body  string
	}{
		{"?seq=0&timeout=1", 2, true, 423, paused},
		{"?seq=8&quiet=1", 3, true, 423, paused},
		{"?seq=0&timeout=1", 2, false, 200, `{"changed":false,"pane":1,"seq":1,"state":"live"}` + "\n"},
		{"?seq=8&quiet=1", 3, false, 200, `{"changed":true,"pane":1,"seq":1,"state":"live"}` + "\n"},
	} {
		synctest.Test(t, func(t *testing.T) {
			src := &finalWaitSource{remaining: tc.reads}
			sh := shareForRequest(Pane{ID: 1, State: "live", Src: src})
			src.update = func() {
				if tc.pause {
					sh.SetPaused(true)
					sh.SetPaused(false)
				}
				src.add("last")
			}
			w := httptest.NewRecorder()
			start := time.Now()
			sh.srv.handle(w, shareRequest("test", "wait", tc.query))
			if d := time.Since(start); d != time.Second || src.remaining != 0 || w.Code != tc.code || w.Body.String() != tc.body {
				t.Errorf("%s pause=%v: got %d %q after %v, reads %d", tc.query, tc.pause, w.Code, w.Body.String(), d, tc.reads-src.remaining)
			}
		})
	}
}
