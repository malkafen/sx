package share

import (
	"crypto/sha256"
	"crypto/tls"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fake is a terminal of history lines h0, h1, ... and a screen.
type fake struct {
	mu     sync.Mutex
	hist   []string // all lines ever added; the first drop are gone
	drop   int
	screen []string
	seq    uint64
	wake   chan struct{}
}

func (f *fake) Text(from int) Text {
	f.mu.Lock()
	defer f.mu.Unlock()
	scr := len(f.hist)
	from = max(f.drop, min(from, scr))
	lines := append(append([]string(nil), f.hist[from:]...), f.screen...)
	return Text{First: from, Screen: scr, Lines: lines, CurX: -1, CurY: -1, Cols: 80, Rows: 24, Seq: f.seq}
}

func (f *fake) Wait() (uint64, <-chan struct{}) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.wake == nil {
		f.wake = make(chan struct{})
	}
	return f.seq, f.wake
}

func (f *fake) add(lines ...string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.hist = append(f.hist, lines...)
	f.seq++
	if f.wake != nil {
		close(f.wake)
		f.wake = nil
	}
}

func get(t *testing.T, c *http.Client, url string, hdr ...string) (int, string) {
	t.Helper()
	req, _ := http.NewRequest("GET", url, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Set(hdr[i], hdr[i+1])
	}
	resp, err := c.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	b, _ := io.ReadAll(resp.Body)
	return resp.StatusCode, string(b)
}

func TestShare(t *testing.T) {
	s := NewServer()
	defer s.Close()
	sh, err := s.Start("127.0.0.1:0", "pane web1")
	if err != nil {
		t.Fatal(err)
	}
	if !sh.Loopback() || !strings.HasPrefix(sh.Curl(), "curl -s http://127.0.0.1:") {
		t.Fatalf("loopback: %s", sh.Curl())
	}
	f := &fake{hist: []string{"h0", "h1", "h2"}, screen: []string{"$ ls", "a b"}}
	sh.SetPanes("pane web1", []Pane{{ID: 1, Host: "web1", Tab: "2 web1", State: "live", Src: f}})
	c := http.DefaultClient
	u := sh.URL()

	if code, body := get(t, c, u); code != 200 || !strings.Contains(body, "pane=1  web1") || !strings.Contains(body, "/lines?n=200") {
		t.Fatalf("help: %d %s", code, body)
	}
	select {
	case <-s.Reads():
	default:
		t.Fatal("no read noticed")
	}
	if sh.LastRead().IsZero() {
		t.Fatal("last read")
	}
	other := "x"
	if sh.token[0] == 'x' {
		other = "y"
	}
	if code, _ := get(t, c, strings.Replace(u, sh.token, other+sh.token[1:], 1)+"panes"); code != 404 {
		t.Fatalf("wrong token: %d", code)
	}
	if code, _ := get(t, c, u+"panes", "Origin", "http://example.com"); code != 403 {
		t.Fatalf("browser: %d", code)
	}

	var ans struct {
		First, Next   int
		Reset         bool
		Skipped, Pane int
		Seq           uint64
		Lines         []string
	}
	decode := func(path string) {
		t.Helper()
		code, body := get(t, c, u+path)
		if code != 200 {
			t.Fatalf("%s: %d %s", path, code, body)
		}
		ans.Lines = nil
		if err := json.Unmarshal([]byte(body), &ans); err != nil {
			t.Fatal(err)
		}
	}
	decode("screen")
	if strings.Join(ans.Lines, "|") != "$ ls|a b" || ans.Pane != 1 {
		t.Fatalf("screen: %+v", ans)
	}
	decode("lines?n=3")
	if strings.Join(ans.Lines, "|") != "h2|$ ls|a b" || ans.First != 2 || ans.Next != 3 {
		t.Fatalf("lines n: %+v", ans)
	}
	f.add("h3", "h4")
	decode("lines?from=3")
	if strings.Join(ans.Lines, "|") != "h3|h4|$ ls|a b" || ans.Next != 5 || ans.Reset {
		t.Fatalf("lines from: %+v", ans)
	}
	f.mu.Lock()
	f.drop = 4
	f.mu.Unlock()
	decode("lines?from=2")
	if ans.First != 4 || ans.Skipped != 2 {
		t.Fatalf("skipped: %+v", ans)
	}
	decode("lines?from=9")
	if !ans.Reset || ans.First != 4 {
		t.Fatalf("reset: %+v", ans)
	}
	if code, body := get(t, c, u+"screen?format=text"); body != "$ ls\na b\n" {
		t.Fatalf("text: %d %q", code, body)
	}

	// two panes: pane= is needed
	sh.SetPanes("tab 2", []Pane{{ID: 1, Src: f}, {ID: 3, Src: &fake{screen: []string{"x"}}}})
	if code, body := get(t, c, u+"screen"); code != 400 || !strings.Contains(body, "pane=N") {
		t.Fatalf("two panes: %d %s", code, body)
	}
	decode("screen?pane=3")
	if ans.Pane != 3 || ans.Lines[0] != "x" {
		t.Fatalf("pane 3: %+v", ans)
	}
	if code, _ := get(t, c, u+"screen?pane=2"); code != 400 {
		t.Fatalf("pane 2: %d", code)
	}

	sh.SetPaused(true)
	if code, _ := get(t, c, u+"panes"); code != 423 {
		t.Fatalf("paused: %d", code)
	}
	sh.SetPaused(false)

	// a second share has its own token; stopping the first keeps it
	sh2, err := s.Start("ignored", "pane db1")
	if err != nil {
		t.Fatal(err)
	}
	s.Stop(sh)
	if code, _ := get(t, c, u+"panes"); code != 404 {
		t.Fatalf("stopped: %d", code)
	}
	if code, _ := get(t, c, sh2.URL()+"panes"); code != 200 {
		t.Fatalf("other share: %d", code)
	}
	s.Stop(sh2)
	if _, err := c.Get(sh2.URL()); err == nil {
		t.Fatal("still listening without shares")
	}
}

type blockingSource struct {
	started chan struct{}
	release chan struct{}
}

func (s *blockingSource) Text(int) Text {
	close(s.started)
	<-s.release
	return Text{Lines: []string{"secret"}, Rows: 1}
}

func (s *blockingSource) Wait() (uint64, <-chan struct{}) { return 0, nil }

func TestPauseDuringRead(t *testing.T) {
	for _, path := range []string{"screen", "lines"} {
		for _, resume := range []bool{false, true} {
			t.Run(path+"/resume="+strconv.FormatBool(resume), func(t *testing.T) {
				s := NewServer()
				sh := &Share{srv: s, token: "test"}
				s.shares = []*Share{sh}
				src := &blockingSource{started: make(chan struct{}), release: make(chan struct{})}
				sh.SetPanes("pane", []Pane{{ID: 1, Src: src}})
				r := httptest.NewRequest("GET", "/test/"+path, nil)
				r.SetPathValue("token", "test")
				r.SetPathValue("op", path)
				w := httptest.NewRecorder()
				done := make(chan struct{})
				go func() { s.handle(w, r); close(done) }()
				<-src.started
				sh.SetPaused(true)
				if resume {
					sh.SetPanes("pane", []Pane{{ID: 1, Src: src}})
					sh.SetPaused(false)
				}
				close(src.release)
				<-done
				if w.Code != http.StatusLocked || strings.Contains(w.Body.String(), "secret") {
					t.Fatalf("read crossed a pause: status %d, body %q", w.Code, w.Body.String())
				}
			})
		}
	}
}

func TestWait(t *testing.T) {
	s := NewServer()
	defer s.Close()
	sh, err := s.Start("127.0.0.1:0", "pane")
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{screen: []string{"$"}}
	sh.SetPanes("pane", []Pane{{ID: 1, State: "live", Src: f}})
	type res struct {
		Seq     uint64
		Changed bool
	}
	wait := func(q string) res {
		_, body := get(t, http.DefaultClient, sh.URL()+"wait?"+q)
		var r res
		if err := json.Unmarshal([]byte(body), &r); err != nil {
			t.Fatalf("%s: %v", body, err)
		}
		return r
	}
	if r := wait("timeout=0.05"); r.Changed {
		t.Fatal("changed without output")
	}
	go func() {
		for range 3 {
			time.Sleep(20 * time.Millisecond)
			f.add("x")
		}
	}()
	start := time.Now()
	if r := wait("seq=0&quiet=0.2"); !r.Changed || r.Seq != 3 || time.Since(start) < 260*time.Millisecond {
		t.Fatalf("wait for quiet: %+v after %v", r, time.Since(start))
	}
	if r := wait("seq=1&quiet=0"); !r.Changed || r.Seq != 3 {
		t.Fatalf("old seq: %+v", r)
	}
}

func TestTLS(t *testing.T) {
	s := NewServer()
	defer s.Close()
	sh, err := s.Start("0.0.0.0:0", "pane")
	if err != nil {
		t.Fatal(err)
	}
	if sh.Loopback() || !strings.HasPrefix(sh.URL(), "https://") || !strings.Contains(sh.Curl(), "--pinnedpubkey sha256//") {
		t.Fatalf("tls: %s", sh.Curl())
	}
	sh.SetPanes("pane", []Pane{{ID: 1, Src: &fake{}}})
	pin := strings.Fields(sh.Curl())[3]
	u := strings.Replace(sh.URL(), "://"+strings.Split(strings.TrimPrefix(sh.URL(), "https://"), "/")[0], "://127.0.0.1:"+itoa(sh.Port()), 1)
	pinned := func(want string) *http.Client {
		return &http.Client{Transport: &http.Transport{TLSClientConfig: &tls.Config{
			InsecureSkipVerify: true,
			VerifyPeerCertificate: func(raw [][]byte, _ [][]*x509.Certificate) error {
				c, err := x509.ParseCertificate(raw[0])
				if err != nil {
					return err
				}
				sum := sha256.Sum256(c.RawSubjectPublicKeyInfo)
				if "sha256//"+base64.StdEncoding.EncodeToString(sum[:]) != want {
					return errors.New("pin")
				}
				return nil
			},
		}}}
	}
	if code, body := get(t, pinned(pin), u); code != 200 || !strings.Contains(body, pin) {
		t.Fatalf("pinned: %d %s", code, body)
	}
	if _, err := pinned("sha256//other").Get(u); err == nil {
		t.Fatal("another key accepted")
	}
	if resp, err := http.Get(strings.Replace(u, "https:", "http:", 1)); err == nil {
		resp.Body.Close()
		if resp.StatusCode == 200 {
			t.Fatal("plain http off loopback")
		}
	}
}

func TestListenAll(t *testing.T) {
	s := NewServer()
	defer s.Close()
	sh, err := s.Start(":0", "pane") // both families; the URL needs a plain IPv4 host
	if err != nil {
		t.Fatal(err)
	}
	u := sh.URL()
	if strings.Contains(u, "[]") || strings.Count(u, ":") > 2 && !strings.HasPrefix(u, "https://[") {
		t.Fatalf("url: %s", u)
	}
	if _, err := url.Parse(u); err != nil {
		t.Fatalf("%s: %v", u, err)
	}
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func TestWaitFlood(t *testing.T) {
	s := NewServer()
	defer s.Close()
	sh, err := s.Start("127.0.0.1:0", "pane")
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{screen: []string{"$"}}
	sh.SetPanes("pane", []Pane{{ID: 1, Src: f}})
	stop := make(chan struct{})
	defer close(stop)
	go func() {
		for {
			select {
			case <-stop:
				return
			default:
				f.add("x")
				time.Sleep(time.Millisecond)
			}
		}
	}()
	start := time.Now()
	_, body := get(t, http.DefaultClient, sh.URL()+"wait?timeout=0.3")
	if time.Since(start) > 10*time.Second {
		t.Fatalf("flood: %s after %v", body, time.Since(start))
	}
}

func TestBadListen(t *testing.T) {
	s := NewServer()
	defer s.Close()
	if _, err := s.Start("192.0.2.1:0", "pane"); err == nil {
		t.Fatal("no error for an address of this machine")
	}
	sh, err := s.Start("127.0.0.1:0", "pane")
	if err != nil {
		t.Fatalf("after a failed listen: %v", err)
	}
	sh.SetPanes("pane", []Pane{{ID: 1, Src: &fake{}}})
	if code, _ := get(t, http.DefaultClient, sh.URL()+"panes"); code != 200 {
		t.Fatalf("%d", code)
	}
}

func TestWaitCloses(t *testing.T) {
	s := NewServer()
	defer s.Close()
	sh, err := s.Start("127.0.0.1:0", "pane")
	if err != nil {
		t.Fatal(err)
	}
	f := &fake{screen: []string{"$"}}
	sh.SetPanes("pane", []Pane{{ID: 1, Src: f}})
	go func() {
		time.Sleep(50 * time.Millisecond)
		f.mu.Lock()
		defer f.mu.Unlock()
		if f.wake != nil {
			close(f.wake)
			f.wake = nil
		}
	}()
	start := time.Now()
	code, body := get(t, http.DefaultClient, sh.URL()+"wait?timeout=60")
	if d := time.Since(start); d < 400*time.Millisecond || d > 20*time.Second || code != 200 || !strings.Contains(body, `"changed":true`) {
		t.Fatalf("%d %s after %v", code, body, d)
	}
}

type watchedWaitSource struct {
	fake
	started chan struct{}
}

func (s *watchedWaitSource) Wait() (uint64, <-chan struct{}) {
	select {
	case s.started <- struct{}{}:
	default:
	}
	return 0, nil
}

func TestStopDuringWait(t *testing.T) {
	s := NewServer()
	defer s.Close()
	sh, err := s.Start("127.0.0.1:0", "first")
	if err != nil {
		t.Fatal(err)
	}
	other, err := s.Start("ignored", "second")
	if err != nil {
		t.Fatal(err)
	}
	src := &watchedWaitSource{started: make(chan struct{}, 1)}
	sh.SetPanes("first", []Pane{{ID: 1, Src: src}})
	r := httptest.NewRequest("GET", "/"+sh.token+"/wait", nil)
	r.SetPathValue("token", sh.token)
	r.SetPathValue("op", "wait")
	w := httptest.NewRecorder()
	done := make(chan struct{})
	go func() {
		s.handle(w, r)
		close(done)
	}()
	select {
	case <-src.started:
	case <-time.After(time.Second):
		t.Fatal("wait did not start")
	}
	s.Stop(sh)
	select {
	case <-done:
	case <-time.After(time.Second):
		t.Fatal("wait did not stop")
	}
	if w.Code != http.StatusNotFound {
		t.Fatalf("revoked wait: %d", w.Code)
	}
	if status, _ := get(t, http.DefaultClient, other.URL()); status != http.StatusOK {
		t.Fatalf("second share: %d", status)
	}
}
