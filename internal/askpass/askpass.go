// Package askpass answers OpenSSH SSH_ASKPASS prompts with stored passwords.
//
// The sx process that holds decrypted passwords runs a Server on a unix socket
// in a private 0700 directory. ssh invokes the sx binary as SSH_ASKPASS; in
// that mode sx forwards the prompt text to the server. Passwords are returned
// only for an exact "user@host" password prompt, once per credential. All
// other prompts (host key confirmation, key passphrases, retries) go to the
// human via /dev/tty.
package askpass

import (
	"bufio"
	"crypto/rand"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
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
	used                     bool
}

// Server serves askpass requests for one ssh invocation.
type Server struct {
	dir, sock, token string
	ln               net.Listener
	mu               sync.Mutex
	creds            []*Cred
	answered         int
}

// Answered returns how many prompts were answered from stored passwords.
func (s *Server) Answered() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.answered
}

type request struct {
	Token  string `json:"token"`
	Prompt string `json:"prompt"`
}

type response struct {
	Answer string `json:"answer,omitempty"`
	Found  bool   `json:"found"`
}

// MatchPrompt reports whether prompt is a password prompt for user@host.
func MatchPrompt(prompt, user, host string) bool {
	p := strings.TrimSpace(prompt)
	a := user + "@" + host
	return p == a+"'s password:" || p == "("+a+") Password:"
}

// Start creates the socket.
func Start(creds []Cred) (*Server, error) {
	base := paths.RuntimeDir()
	if err := fsutil.EnsureDir(base); err != nil {
		return nil, err
	}
	dir, err := os.MkdirTemp(base, "askpass-")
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
	s := &Server{dir: dir, sock: filepath.Join(dir, "s"), token: hex.EncodeToString(tok)}
	for i := range creds {
		c := creds[i]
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
	var resp response
	s.mu.Lock()
	for _, cr := range s.creds {
		if !cr.used && MatchPrompt(req.Prompt, cr.User, cr.HostName) {
			cr.used = true
			resp = response{Answer: cr.Password, Found: true}
			s.answered++
			break
		}
	}
	s.mu.Unlock()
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
	if ans, ok := ask(prompt); ok {
		fmt.Println(ans)
		return 0
	}
	tty, err := os.OpenFile("/dev/tty", os.O_RDWR, 0)
	if err != nil {
		fmt.Fprintln(os.Stderr, "sx: askpass needs a terminal")
		return 1
	}
	defer tty.Close()
	switch os.Getenv("SSH_ASKPASS_PROMPT") {
	case "none": // notification, e.g. "touch your security key"
		fmt.Fprintln(tty, prompt)
		select {} // ssh kills us when done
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

func ask(prompt string) (string, bool) {
	c, err := net.DialTimeout("unix", os.Getenv(EnvSock), 5*time.Second)
	if err != nil {
		return "", false
	}
	defer c.Close()
	_ = c.SetDeadline(time.Now().Add(10 * time.Second))
	if err := json.NewEncoder(c).Encode(request{Token: os.Getenv(EnvToken), Prompt: prompt}); err != nil {
		return "", false
	}
	var resp response
	if err := json.NewDecoder(c).Decode(&resp); err != nil || !resp.Found {
		return "", false
	}
	return resp.Answer, true
}
