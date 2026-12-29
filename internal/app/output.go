package app

import (
	"bytes"
	"io"
	"strings"
	"sync"
)

// notifyWriter closes ch at the first write.
type notifyWriter struct {
	w    io.Writer
	ch   chan struct{}
	once sync.Once
}

func (n *notifyWriter) Write(p []byte) (int, error) {
	if len(p) > 0 {
		n.once.Do(func() { close(n.ch) })
	}
	return n.w.Write(p)
}

// lastLine forwards writes and remembers the last non-empty line, and the
// last line that says why the login was refused.
type lastLine struct {
	w      io.Writer
	mu     sync.Mutex
	buf    []byte
	last   string
	denied string
}

func (l *lastLine) Write(p []byte) (int, error) {
	l.mu.Lock()
	l.buf = append(l.buf, p...)
	for {
		i := bytes.IndexByte(l.buf, '\n')
		if i < 0 {
			break
		}
		if s := strings.TrimSpace(string(l.buf[:i])); s != "" {
			l.last = s
			if strings.Contains(s, "Permission denied") || strings.Contains(s, "Too many authentication failures") {
				l.denied = s
			}
		}
		l.buf = l.buf[i+1:]
	}
	if len(l.buf) > 4096 {
		l.buf = l.buf[len(l.buf)-4096:]
	}
	l.mu.Unlock()
	return l.w.Write(p)
}

func (l *lastLine) get() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	s := l.last
	if t := strings.TrimSpace(string(l.buf)); t != "" {
		s = t
	}
	// after the refusal ssh adds only a bare "Disconnected from ..."
	if l.denied != "" && (strings.HasPrefix(s, "Disconnected from ") || strings.HasPrefix(s, "Connection closed by ")) {
		return l.denied
	}
	return s
}

// tail forwards a session's output and keeps its end, where ssh says why
// the connection ended.
type tail struct {
	w  io.Writer
	mu sync.Mutex
	b  []byte
}

const (
	tailMax   = 4096
	tailLines = 4 // ssh's closing messages are the last lines of the output
)

func (t *tail) Write(p []byte) (int, error) {
	t.mu.Lock()
	t.b = append(t.b, p...)
	if len(t.b) > tailMax {
		t.b = t.b[len(t.b)-tailMax:]
	}
	t.mu.Unlock()
	return t.w.Write(p)
}

// sshEnd are the starts of the messages ssh prints when a connection ends
// on its own (clientloop.c, packet.c, ssh.c).
var sshEnd = []string{
	"ssh: connect to host ",
	"ssh: Could not resolve hostname ",
	"Connection timed out during ",
	"Connection timed out while ",
	"Connection to ",
	"Connection closed by ",
	"Connection reset by ",
	"Timeout, server ",
	"client_loop: ",
	"Read from remote host ",
	"Write failed: ",
	"packet_write_wait: ",
	"Received disconnect from ",
	"Disconnected from ",
	"ssh_dispatch_run_fatal: ",
	"Bad packet length ",
	"Corrupted MAC on input",
}

// reason is the last ssh message about the end of the connection in the
// last lines of the output, "" if there is none. The bare "Connection to X
// closed." that follows a more telling message gives way to it.
func (t *tail) reason() string {
	t.mu.Lock()
	var lines []string
	for _, l := range strings.Split(string(t.b), "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	t.mu.Unlock()
	found, bare := "", ""
	for _, l := range lines[max(0, len(lines)-tailLines):] {
		for _, p := range sshEnd {
			i := strings.Index(l, p) // after a prompt without a newline
			if i < 0 {
				continue
			}
			l = l[i:]
			if strings.HasPrefix(l, "Connection to ") && strings.HasSuffix(l, " closed.") {
				bare = l
			} else {
				found = l
			}
			break
		}
	}
	if found == "" {
		return bare
	}
	return found
}
