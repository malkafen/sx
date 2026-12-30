// Package askpass answers OpenSSH SSH_ASKPASS prompts with stored passwords.
//
// The sx process that holds decrypted passwords runs a Server on a unix socket
// in a private 0700 directory. ssh invokes the sx binary as SSH_ASKPASS; in
// that mode sx forwards the prompt text to the server. Passwords are returned
// only for an exact "user@host" password prompt, once per ssh process.
// Identical prompts use the least-used credential, breaking ties in login order.
// Retries and other prompts go to the Ask handler or to /dev/tty.
package askpass

import (
	"bufio"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"golang.org/x/term"

	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
)

const (
	EnvSock  = "SX_ASKPASS_SOCK"
	EnvToken = "SX_ASKPASS_TOKEN"
)

// Cred is a password for user@hostname as ssh prints it in prompts.
type Cred struct {
	User, HostName, Password string
	usedBy                   map[int]bool
}

// Prompt is a question ssh asks through askpass.
type Prompt struct {
	Text string
	Kind string // SSH_ASKPASS_PROMPT: "" (answer), "confirm" or "none" (notice)
}

// AskFunc answers a prompt for the human. handled=false sends the prompt to
// the terminal; ok=false refuses it.
type AskFunc func(p Prompt) (answer string, ok, handled bool)

// Server serves askpass requests for one ssh or scp invocation.
type Server struct {
	dir, sock, token string
	ln               net.Listener
	ask              AskFunc
	mu               sync.Mutex
	creds            []*Cred
	answered         int
	typed            string
}

// Typed returns the last answer the human gave to a password prompt.
func (s *Server) Typed() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.typed
}

// IsPasswordPrompt reports whether prompt asks for a login password.
func IsPasswordPrompt(prompt string) bool {
	p := strings.TrimSpace(prompt)
	return strings.HasSuffix(p, "'s password:") || (strings.HasPrefix(p, "(") && strings.HasSuffix(p, ") Password:"))
}

// Answered returns how many prompts were answered from stored passwords.
func (s *Server) Answered() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answered
}

type request struct {
	Token     string `json:"token"`
	ParentPID int    `json:"ppid"`
	Prompt    string `json:"prompt"`
	Kind      string `json:"kind,omitempty"`
}

type response struct {
	Answer string `json:"answer,omitempty"`
	Found  bool   `json:"found"`
	Deny   bool   `json:"deny,omitempty"`
}

// MatchPrompt reports whether prompt is a password prompt for user@host.
func MatchPrompt(prompt, user, host string) bool {
	p := strings.TrimSpace(prompt)
	a := user + "@" + host
	return p == a+"'s password:" || p == "("+a+") Password:"
}

func socketDir() (string, error) {
	base := paths.RuntimeDir()
	if err := fsutil.EnsureDir(base); err != nil && !errors.Is(err, syscall.ENAMETOOLONG) {
		return "", err
	}
	// Keep the runtime path portable to macOS. The temporary socket
	// can use the local sun_path capacity minus the terminating NUL.
	locations := []struct {
		parent string
		limit  int
	}{
		{base, 103},
		{os.TempDir(), len(syscall.RawSockaddrUnix{}.Path) - 1},
	}
	for _, loc := range locations {
		dir, err := os.MkdirTemp(loc.parent, "askpass-")
		if errors.Is(err, syscall.ENAMETOOLONG) {
			continue
		}
		if err != nil {
			return "", err
		}
		if len(filepath.Join(dir, "s")) <= loc.limit {
			return dir, nil
		}
		if err := os.RemoveAll(dir); err != nil {
			return "", err
		}
	}
	return os.MkdirTemp("/tmp", "askpass-")
}

// Start creates the socket. ask may be nil.
func Start(creds []Cred, ask AskFunc) (*Server, error) {
	dir, err := socketDir()
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(dir, 0o700); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	tok := make([]byte, 32)
	if _, err := rand.Read(tok); err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	s := &Server{dir: dir, sock: filepath.Join(dir, "s"), token: hex.EncodeToString(tok), ask: ask}
	for i := range creds {
		c := creds[i]
		c.usedBy = make(map[int]bool)
		s.creds = append(s.creds, &c)
	}
	ln, err := net.Listen("unix", s.sock)
	if err != nil {
		os.RemoveAll(dir)
		return nil, err
	}
	s.ln = ln
	go s.serve()
	return s, nil
}

// Env returns environment variables for the ssh child.
func (s *Server) Env(self string) []string {
	return []string{
		"SSH_ASKPASS=" + self,
		"SSH_ASKPASS_REQUIRE=force",
		EnvSock + "=" + s.sock,
		EnvToken + "=" + s.token,
	}
}

// Close stops the server and removes the socket directory.
func (s *Server) Close() {
	s.ln.Close()
	os.RemoveAll(s.dir)
	s.mu.Lock()
	for _, c := range s.creds {
		c.Password = ""
	}
	s.typed = ""
	s.mu.Unlock()
}

func (s *Server) serve() {
	for {
		c, err := s.ln.Accept()
		if err != nil {
			return
		}
		go s.handle(c)
	}
}

func (s *Server) storedAnswer(req request) response {
	if req.Kind != "" {
		return response{}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	var best *Cred
	for _, cr := range s.creds {
		if !MatchPrompt(req.Prompt, cr.User, cr.HostName) {
			continue
		}
		if cr.usedBy[req.ParentPID] {
			return response{}
		}
		if best == nil || len(cr.usedBy) < len(best.usedBy) {
			best = cr
		}
	}
	if best == nil {
		return response{}
	}
	best.usedBy[req.ParentPID] = true
	s.answered++
	return response{Answer: best.Password, Found: true}
}

func (s *Server) handle(c net.Conn) {
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	var req request
	if err := json.NewDecoder(bufio.NewReader(c)).Decode(&req); err != nil {
		return
	}
	if subtle.ConstantTimeCompare([]byte(req.Token), []byte(s.token)) != 1 {
		return
	}
	resp := s.storedAnswer(req)
	if !resp.Found && s.ask != nil {
		_ = c.SetDeadline(time.Time{}) // the human may take a while
		ans, ok, handled := s.ask(Prompt{Text: req.Prompt, Kind: req.Kind})
		switch {
		case handled && ok:
			resp = response{Answer: ans, Found: true}
			if req.Kind == "" && IsPasswordPrompt(req.Prompt) {
				s.mu.Lock()
				s.typed = ans
				s.mu.Unlock()
			}
		case handled:
			resp = response{Deny: true}
		}
		_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	}
	_ = json.NewEncoder(c).Encode(resp)
}

// IsClient reports whether this process was started by ssh as askpass.
func IsClient() bool { return os.Getenv(EnvSock) != "" && os.Getenv(EnvToken) != "" }

// ClientMain implements the askpass program. It returns the exit code.
func ClientMain(args []string) int {
	prompt := ""
	if len(args) > 0 {
		prompt = args[0]
	}
	kind := os.Getenv("SSH_ASKPASS_PROMPT")
	resp, ok := ask(prompt, kind)
	switch {
	case ok && resp.Deny:
		return 1
	case ok && resp.Found && kind == "none":
		return waitKilled() // the TUI shows the notice
	case ok && resp.Found:
		fmt.Println(resp.Answer)
		return 0
	}
	return askTerminal(prompt, kind)
}

func askTerminal(prompt, kind string) int {
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sx: askpass needs a terminal")
		return 1
	}
	defer tty.Close()
	switch kind {
	case "none": // notification, e.g. "touch your security key"
		fmt.Fprintln(tty, prompt)
		return waitKilled()
	case "confirm":
		fmt.Fprint(tty, prompt+" [y/N] ")
		line, _ := bufio.NewReader(tty).ReadString('\n')
		if a := strings.ToLower(strings.TrimSpace(line)); a == "y" || a == "yes" {
			return 0
		}
		return 1
	}
	fmt.Fprint(tty, prompt)
	if strings.Contains(prompt, "(yes/no") {
		line, err := bufio.NewReader(tty).ReadString('\n')
		if err != nil && line == "" {
			return 1
		}
		fmt.Println(strings.TrimRight(line, "\r\n"))
		return 0
	}
	b, err := term.ReadPassword(int(tty.Fd()))
	fmt.Fprintln(tty)
	if err != nil {
		return 1
	}
	fmt.Println(string(b))
	return 0
}

// waitKilled keeps a notice up until ssh, done with it, kills the askpass.
// A bare select {} does not do: with no other goroutine the runtime takes it
// for a deadlock and prints a crash to ssh's stderr.
func waitKilled() int {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGTERM, syscall.SIGHUP, syscall.SIGINT)
	<-sig
	return 0
}

func ask(prompt, kind string) (response, bool) {
	var resp response
	c, err := net.DialTimeout("unix", os.Getenv(EnvSock), 5*time.Second)
	if err != nil {
		return resp, false
	}
	defer c.Close()
	_ = c.SetWriteDeadline(time.Now().Add(10 * time.Second))
	// OpenSSH forks askpass directly for each prompt, including on jump hosts.
	req := request{Token: os.Getenv(EnvToken), ParentPID: os.Getppid(), Prompt: prompt, Kind: kind}
	if err := json.NewEncoder(c).Encode(req); err != nil {
		return resp, false
	}
	if err := json.NewDecoder(c).Decode(&resp); err != nil {
		return resp, false
	}
	return resp, true
}
