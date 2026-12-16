// Package share lets an AI agent read the panes a person shares with it.
//
// A Server listens on one address (127.0.0.1 by default) while any share
// exists. Every share has its own random token, the first element of its
// URL path; requests without a known token get 404. Only GET is served:
// there is no way to type into a pane. Off loopback the server speaks TLS
// with a key made when it starts; the command handed to the agent pins it.
package share

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"crypto/tls"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"fmt"
	"io"
	"log"
	"math/big"
	"net"
	"net/http"
	"os"
	"strconv"
	"sync"
	"time"
)

// Text is the text of a pane: lines of its history from First, then the
// rows of its screen from Screen on, without colours.
type Text struct {
	First      int // the number of Lines[0]
	Screen     int // the number of the first screen row; earlier lines no longer change
	Lines      []string
	CurX, CurY int // the cursor on the screen; -1, -1 when hidden
	Alt        bool
	Cols, Rows int
	Seq        uint64 // changes with every change of the screen
	Clear      uint64 // changes when the whole screen is replaced
}

// Source is the terminal of a shared pane; it is used from other
// goroutines than the TUI's.
type Source interface {
	// Text returns the lines from line from on, from clamped to the
	// oldest line kept and to the first row of the screen. Trailing empty
	// rows of the screen are left out.
	Text(from int) Text
	// Wait returns the current Seq and a channel closed at the next change.
	Wait() (uint64, <-chan struct{})
}

// Pause hides the lines a pause of the share wrote or scrolled, and the
// screen lines it changed or added, until they scroll away or the screen is
// replaced; lines that stayed as they were before the pause stay visible.
type Pause struct {
	From, To int // lines [From, To) appeared or scrolled during the pause
	Rows     int // the screen's rows when the pause began
	// Before is the text of the lines From … From+Rows-1 then; a line not
	// in it was not on the screen and is hidden.
	Before map[int]string
	// Clear is the screen's Clear at the resume: a screen replaced since
	// takes the whole pause away.
	Clear uint64
}

// Pane is a shared pane as the TUI describes it.
type Pane struct {
	ID    int // stable while the share lives
	Host  string
	Tab   string
	State string // live, exited, not connected
	Src   Source
	// Pauses hide what each pause of the share let onto the screen.
	Pauses []Pause
}

// Server serves the shares of one sx.
type Server struct {
	mu     sync.Mutex
	srv    *http.Server
	host   string // in URLs
	port   int
	tls    bool
	pin    string // curl's --pinnedpubkey value, with tls
	shares []*Share
	reads  chan struct{}
}

// Share is the access to some panes one token gives.
type Share struct {
	srv      *Server
	token    string
	mu       sync.Mutex
	what     string
	panes    []Pane
	paused   bool
	pauseGen uint64
	read     time.Time
}

// NewServer returns a server that listens once the first share starts.
func NewServer() *Server { return &Server{reads: make(chan struct{}, 1)} }

// Reads receives a value after requests of an agent, at most one pending.
func (s *Server) Reads() <-chan struct{} { return s.reads }

// Start creates a share described by what (e.g. "pane web1"); the first
// one starts listening on listen (host:port, port 0 any).
func (s *Server) Start(listen, what string) (*Share, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.srv == nil {
		if err := s.listen(listen); err != nil {
			return nil, err
		}
	}
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return nil, err
	}
	sh := &Share{srv: s, token: base64.RawURLEncoding.EncodeToString(b), what: what}
	s.shares = append(s.shares, sh)
	return sh, nil
}

func (s *Server) listen(addr string) error {
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		return fmt.Errorf("share_listen %s: %w", addr, err)
	}
	ta := ln.Addr().(*net.TCPAddr)
	s.port, s.tls, s.pin = ta.Port, !ta.IP.IsLoopback(), ""
	s.host = ta.IP.String()
	switch {
	case ta.IP.IsLoopback():
	case ta.IP.IsUnspecified():
		s.host = ownAddress()
	}
	if ip := net.ParseIP(s.host); ip != nil && ip.To4() == nil {
		s.host = "[" + s.host + "]"
	}
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{token}/{op...}", s.handle)
	s.srv = &http.Server{
		Handler:           mux,
		ReadHeaderTimeout: 5 * time.Second,
		WriteTimeout:      maxWait + 30*time.Second,
		IdleTimeout:       time.Minute,
		MaxHeaderBytes:    8 << 10,
		// the TUI owns the terminal: a logged TLS handshake error would
		// be drawn over it
		ErrorLog: log.New(io.Discard, "", 0),
	}
	if s.tls {
		cert, pin, err := selfSigned()
		if err != nil {
			ln.Close()
			return err
		}
		s.pin = pin
		ln = tls.NewListener(ln, &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS13})
	}
	go func(srv *http.Server) { _ = srv.Serve(ln) }(s.srv)
	return nil
}

// ownAddress is an address of this machine for a server on all of them.
func ownAddress() string {
	if as, err := net.InterfaceAddrs(); err == nil {
		for _, a := range as {
			if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && n.IP.IsGlobalUnicast() {
				return n.IP.String()
			}
		}
	}
	if h, err := os.Hostname(); err == nil {
		return h
	}
	return "localhost"
}

func selfSigned() (tls.Certificate, string, error) {
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		Subject:      pkix.Name{CommonName: "sx share"},
		NotBefore:    time.Now().Add(-time.Hour),
		NotAfter:     time.Now().Add(10 * 365 * 24 * time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	spki, err := x509.MarshalPKIXPublicKey(&key.PublicKey)
	if err != nil {
		return tls.Certificate{}, "", err
	}
	sum := sha256.Sum256(spki)
	return tls.Certificate{Certificate: [][]byte{der}, PrivateKey: key},
		"sha256//" + base64.StdEncoding.EncodeToString(sum[:]), nil
}

// Stop ends a share: its token is refused from now on. The last one
// stops the listener.
func (s *Server) Stop(sh *Share) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, x := range s.shares {
		if x == sh {
			s.shares = append(s.shares[:i], s.shares[i+1:]...)
			break
		}
	}
	if len(s.shares) == 0 && s.srv != nil {
		_ = s.srv.Close()
		s.srv = nil
	}
}

// Close ends all shares.
func (s *Server) Close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.shares = nil
	if s.srv != nil {
		_ = s.srv.Close()
		s.srv = nil
	}
}

func (s *Server) find(token string) *Share {
	s.mu.Lock()
	defer s.mu.Unlock()
	var found *Share
	for _, sh := range s.shares {
		if subtle.ConstantTimeCompare([]byte(sh.token), []byte(token)) == 1 {
			found = sh
		}
	}
	return found
}

// URL is the address the agent starts from.
func (sh *Share) URL() string {
	s := sh.srv
	s.mu.Lock()
	defer s.mu.Unlock()
	scheme := "http"
	if s.tls {
		scheme = "https"
	}
	return scheme + "://" + s.host + ":" + strconv.Itoa(s.port) + "/" + sh.token + "/"
}

// Curl is the curl command that reads URL: with TLS it pins the key.
func (sh *Share) Curl() string {
	s := sh.srv
	s.mu.Lock()
	pin := s.pin
	s.mu.Unlock()
	if pin != "" {
		return "curl -sk --pinnedpubkey " + pin + " " + sh.URL()
	}
	return "curl -s " + sh.URL()
}

// Port is the port the server listens on.
func (sh *Share) Port() int {
	sh.srv.mu.Lock()
	defer sh.srv.mu.Unlock()
	return sh.srv.port
}

// Loopback reports whether only this machine reaches the server.
func (sh *Share) Loopback() bool {
	sh.srv.mu.Lock()
	defer sh.srv.mu.Unlock()
	return !sh.srv.tls
}

// SetPanes replaces the panes the share shows and its description.
func (sh *Share) SetPanes(what string, ps []Pane) {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	sh.what, sh.panes = what, ps
}

// SetPaused pauses the share (requests get 423) or resumes it.
func (sh *Share) SetPaused(on bool) {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	if sh.paused != on {
		sh.pauseGen++
	}
	sh.paused = on
}

// LastRead is the time of the agent's last request, zero if none.
func (sh *Share) LastRead() time.Time {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	return sh.read
}

func (sh *Share) state() (string, []Pane, bool, uint64) {
	sh.mu.Lock()
	defer sh.mu.Unlock()
	return sh.what, sh.panes, sh.paused, sh.pauseGen
}

func (sh *Share) pane(id int) (Pane, bool) {
	_, ps, _, _ := sh.state()
	for _, p := range ps {
		if p.ID == id {
			return p, true
		}
	}
	return Pane{}, false
}
