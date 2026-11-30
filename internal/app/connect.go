package app

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/malkafen/sx/internal/askpass"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/history"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/runner"
	"github.com/malkafen/sx/internal/vault"
)

// SSHProg is the ssh binary; replaced in tests.
var SSHProg = "ssh"

// Request is what the user asked to connect to.
type Request struct {
	Tenant string
	Target string   // saved host name or [user@]host[:port]
	Args   []string // ssh options, then the remote command (optionally after --)
	Name   string   // name for a new address (default: the address)
}

// adhoc is a parsed address with the options sx saves.
type adhoc struct {
	user, host string
	port       int
	identity   string
	jump       string // tenant host name
	foreignJmp bool   // -J that is not a tenant host
}

// Result describes a finished connection.
type Result struct {
	Code      int
	Authed    bool   // login succeeded
	Cancelled bool   // the user stopped the login
	Host      string // saved host used or created ("" if the address was not saved)
	Saved     bool   // Host was created by this connection
	// ManualPassword: the user typed a password that sx did not supply;
	// Typed is that password when it was typed into sx.
	ManualPassword bool
	Typed          string
	LastLine       string // last ssh message line (for the status line)
	Err            error  // launch or save error
}

// Prompt is a question ssh asks during login, shown by the TUI.
type Prompt struct {
	Text  string
	Kind  string // PromptSecret, PromptYesNo, PromptConfirm or PromptNotice
	reply chan promptReply
}

const (
	PromptSecret  = "secret"  // password, passphrase, code: hidden input
	PromptYesNo   = "yesno"   // unknown host key: answer "yes" or "no"
	PromptConfirm = "confirm" // y/n question
	PromptNotice  = "notice"  // information only (e.g. touch the security key)
)

type promptReply struct {
	text string
	ok   bool
}

// Answer replies to the prompt.
func (p *Prompt) Answer(text string) { p.send(promptReply{text, true}) }

// Refuse declines the prompt; ssh treats it as cancelled.
func (p *Prompt) Refuse() { p.send(promptReply{}) }

func (p *Prompt) send(r promptReply) {
	select {
	case p.reply <- r:
	default:
	}
}

// Event is something that happened while ssh is logging in.
type Event struct {
	Prompt *Prompt // a question for the human
	Authed bool    // login succeeded: hand the terminal over (Run)
	Exited bool    // ssh exited; call Finish
}

// Session is one prepared ssh connection. Start launches ssh on its own pty
// in the background; after the Authed event the session is run with the
// terminal (it implements tea.ExecCommand), otherwise Finish ends it.
type Session struct {
	req     Request
	Host    string // saved host name, "" for a new address
	addr    *adhoc
	chain   []*config.Host
	base    []string
	opts    []string
	command []string
	creds   []askpass.Cred
	watch   bool

	proc      *runner.Proc
	events    chan Event
	stop      chan struct{} // closed when ssh has exited
	exited    chan struct{} // closed when the log is drained
	output    *lastLine
	sink      *runner.Sink
	attached  atomic.Bool
	cancelled atomic.Bool
	immediate bool // authentication cannot be observed: attach at once
	started   time.Time
	mu        sync.Mutex
	authLine  string
	finish    sync.Once

	stdin          io.Reader
	stdout, stderr io.Writer

	Result Result
}

// Prepare resolves a request into a session without running anything.
func Prepare(r Request) (*Session, error) {
	if r.Target == "" {
		return nil, fmt.Errorf("nothing to connect to")
	}
	if strings.HasPrefix(r.Target, "-") {
		return nil, fmt.Errorf("invalid target %q", r.Target)
	}
	f, err := config.LoadHosts(r.Tenant)
	if err != nil {
		return nil, err
	}
	opts, command := runner.SplitSSHArgs(r.Args)
	s := &Session{req: r, command: command, watch: runner.CanWatchAuth(opts)}

	if h := f.Find(r.Target); h != nil {
		s.Host = h.Name
	} else {
		a, rest, err := parseAdhoc(f, r.Tenant, r.Target, opts)
		if err != nil {
			return nil, err
		}
		opts = rest
		if c := findCompatible(f, a); c != nil {
			s.Host = c.Name
		} else {
			s.addr = a
		}
	}
	if err := checkOptions(opts); err != nil {
		return nil, err
	}
	s.opts = opts
	if s.Host != "" || (s.addr != nil && s.addr.jump != "") {
		if s.base, err = runner.BaseArgs(); err != nil {
			return nil, err
		}
	}
	chainOf := s.Host
	if s.addr != nil {
		chainOf = s.addr.jump
	}
	if chainOf != "" {
		if s.chain, err = f.Chain(chainOf); err != nil {
			return nil, err
		}
	}
	return s, nil
}

// Tenant returns the tenant of the session.
func (s *Session) Tenant() string { return s.req.Tenant }

// Label names the destination for messages.
func (s *Session) Label() string {
	if s.Host != "" {
		return s.Host
	}
	return s.req.Target
}

// PasswordHosts lists hosts in the chain that authenticate by password.
func (s *Session) PasswordHosts() []string {
	var out []string
	for _, h := range s.chain {
		if h.IsPassword() {
			out = append(out, h.Name)
		}
	}
	return out
}

// NeedsVault reports whether stored passwords may be needed.
func (s *Session) NeedsVault() bool {
	return len(s.PasswordHosts()) > 0 && vault.Exists()
}

// UsePasswords prepares askpass answers from decrypted vault passwords.
func (s *Session) UsePasswords(pw map[string]string) error {
	creds, err := runner.Creds(s.base, s.req.Tenant, s.chain, pw)
	if err != nil {
		return err
	}
	s.creds = creds
	return nil
}

// HasCommand reports whether a remote command was given.
func (s *Session) HasCommand() bool { return len(s.command) > 0 }

func (s *Session) SetStdin(r io.Reader)  { s.stdin = r }
func (s *Session) SetStdout(w io.Writer) { s.stdout = w }
func (s *Session) SetStderr(w io.Writer) { s.stderr = w }

// Start launches ssh in the background on a pty of the given size.
func (s *Session) Start(rows, cols int) error {
	s.events = make(chan Event, 64)
	s.stop = make(chan struct{})
	s.exited = make(chan struct{})
	s.output = &lastLine{w: io.Discard}
	s.sink = runner.NewSink(s.output)

	dest := append(append([]string{}, s.opts...), "--", s.dest())
	args := append([]string{}, s.base...)
	var logPath string
	if s.watch {
		p, err := newLogFile()
		if err != nil {
			return err
		}
		logPath = p
		args = append(args, runner.AuthLogArgs(logPath)...)
		s.immediate = runner.MuxActive(SSHProg, append(append([]string{}, s.base...), dest...))
	} else {
		s.immediate = true
	}
	args = append(args, dest...)
	args = append(args, s.command...)

	var lw *runner.LogWatcher
	if s.watch {
		lw = runner.WatchLog(logPath, s.sink, func(l string) {
			s.mu.Lock()
			s.authLine = l
			s.mu.Unlock()
			if !s.immediate {
				s.events <- Event{Authed: true}
			}
		})
	}
	proc, err := runner.Start(runner.Spec{
		Prog: SSHProg, Args: args, Creds: s.creds, Ask: s.ask, Rows: rows, Cols: cols, Out: s.sink,
	})
	for i := range s.creds {
		s.creds[i].Password = ""
	}
	s.creds = nil
	if err != nil {
		if lw != nil {
			lw.Stop()
		}
		os.Remove(logPath)
		return err
	}
	s.proc = proc
	s.started = time.Now()
	if s.immediate {
		s.events <- Event{Authed: true}
	}
	go func() {
		<-proc.Done()
		close(s.stop)
		if lw != nil {
			lw.Stop()
			os.Remove(logPath)
		}
		close(s.exited)
		s.events <- Event{Exited: true}
	}()
	return nil
}

// Events delivers prompts, authentication and exit of a started session.
func (s *Session) Events() <-chan Event { return s.events }

// Output returns the last line ssh printed so far.
func (s *Session) Output() string { return s.output.get() }

// Cancel stops a login in progress.
func (s *Session) Cancel() {
	s.cancelled.Store(true)
	s.proc.Kill()
}

// Resize sets the pty size.
func (s *Session) Resize(rows, cols int) { s.proc.Resize(rows, cols) }

// ask forwards an askpass prompt to the TUI while the terminal is not
// attached; afterwards prompts go to the terminal.
func (s *Session) ask(p askpass.Prompt) (string, bool, bool) {
	if s.attached.Load() {
		return "", false, false
	}
	pr := &Prompt{Text: strings.TrimRight(p.Text, " \r\n"), reply: make(chan promptReply, 1)}
	switch {
	case p.Kind == "none":
		pr.Kind = PromptNotice
	case p.Kind == "confirm":
		pr.Kind = PromptConfirm
	case strings.Contains(p.Text, "(yes/no"):
		pr.Kind = PromptYesNo
	default:
		pr.Kind = PromptSecret
	}
	select {
	case s.events <- Event{Prompt: pr}:
	case <-s.stop:
		return "", false, true
	}
	if pr.Kind == PromptNotice {
		return "", true, true
	}
	select {
	case r := <-pr.reply:
		return r.text, r.ok, true
	case <-s.stop:
		return "", false, true
	}
}

// Run hands the terminal to the logged-in ssh until it exits (tea.ExecCommand).
func (s *Session) Run() error {
	if s.stdin == nil {
		s.stdin = os.Stdin
	}
	if s.stdout == nil {
		s.stdout = os.Stdout
	}
	s.attached.Store(true)
	in := s.proc.Attach(s.stdout)
	restore := rawTerminal(s.stdin)
	stopResize := followSize(s.stdout, s.proc)
	stopInput := copyInput(in, s.stdin)
	<-s.exited
	stopInput()
	stopResize()
	res := s.Finish()
	if s.HasCommand() || !res.Authed {
		pause(s.stdin, s.stdout)
	}
	restore()
	return nil
}

// Finish waits for ssh to exit, saves a new address after a successful
// login and returns the result.
func (s *Session) Finish() Result {
	s.finish.Do(func() {
		<-s.exited
		res := &s.Result
		code, answered, typed, err := s.proc.Result()
		s.proc.Close()
		res.Code = code
		res.LastLine = s.output.get()
		res.Cancelled = s.cancelled.Load()
		if err != nil {
			res.Err = err
			return
		}
		s.mu.Lock()
		authLine := s.authLine
		s.mu.Unlock()
		switch {
		case authLine != "":
			res.Authed = true
			res.ManualPassword = answered == 0 && byPassword(authLine)
			if res.ManualPassword {
				res.Typed = typed
			}
		case s.immediate && !res.Cancelled:
			res.Authed = code != 255
		}
		host := s.Host
		if host == "" && res.Authed {
			name, err := s.save()
			if !ok(err) {
				res.Err = fmt.Errorf("connected, but not saved: %w", err)
			} else {
				res.Err = err
				host, res.Saved = name, true
			}
		}
		res.Host = host
		if host != "" && !res.Cancelled {
			_ = history.Append(s.req.Tenant, history.Record{
				Host: host, Op: "ssh", DurationMs: time.Since(s.started).Milliseconds(), Exit: code,
			})
		}
	})
	return s.Result
}

// dest is the ssh destination argument.
func (s *Session) dest() string {
	if s.Host != "" {
		return config.Alias(s.req.Tenant, s.Host)
	}
	return s.req.Target
}

// save adds the address to the tenant and returns the host name.
func (s *Session) save() (string, error) {
	f, err := config.LoadHosts(s.req.Tenant)
	if err != nil {
		return "", err
	}
	a := s.addr
	if c := findCompatible(f, a); c != nil {
		return c.Name, nil
	}
	base := s.req.Name
	if base == "" {
		base = a.host
		if a.port != 0 && a.port != 22 {
			base += "-" + strconv.Itoa(a.port)
		}
	}
	h := config.Host{
		Name: f.FreeName(base), Host: a.host, Port: a.port, User: a.user,
		Identity: a.identity, Jump: a.jump,
	}
	f.Hosts = append(f.Hosts, h)
	return h.Name, saveHosts(s.req.Tenant, f)
}

// byPassword reports whether ssh's "Authenticated to" line names a
// password method.
func byPassword(line string) bool {
	return strings.Contains(line, `"password"`) || strings.Contains(line, `"keyboard-interactive"`)
}

// parseAdhoc parses an address and the -l/-p/-i/-J options. A -J naming a
// tenant host is rewritten to its alias in the returned options.
func parseAdhoc(f *config.HostsFile, t, target string, opts []string) (*adhoc, []string, error) {
	user, host, port, err := config.ParseAddress(target)
	if err != nil {
		return nil, nil, err
	}
	a := &adhoc{user: user, host: host, port: port}
	out := make([]string, 0, len(opts))
	for i := 0; i < len(opts); i++ {
		o := opts[i]
		if len(o) < 2 || o[0] != '-' || !strings.ContainsAny(o[1:2], "lpiJ") {
			out = append(out, o)
			continue
		}
		flag, val := o[:2], o[2:]
		if val == "" && i+1 < len(opts) {
			i++
			val = opts[i]
		}
		switch flag {
		case "-l":
			a.user = val // ssh: -l wins over user@
		case "-p":
			p, err := strconv.Atoi(val)
			if err != nil || p < 1 || p > 65535 {
				return nil, nil, fmt.Errorf("invalid port %q", val)
			}
			a.port = p
		case "-i":
			a.identity = val
		case "-J":
			if f.Find(val) != nil {
				a.jump = val
				val = config.Alias(t, val)
			} else {
				a.foreignJmp = true
			}
		}
		out = append(out, flag, val)
	}
	if a.port == 22 {
		a.port = 0
	}
	probe := config.Host{Name: "probe", Host: a.host, User: a.user, Port: a.port, Identity: a.identity}
	if err := probe.Validate(); err != nil {
		return nil, nil, fmt.Errorf("%s: %w", target, err)
	}
	return a, out, nil
}

// findCompatible returns a saved host with the same user, host and port whose
// key and jump do not contradict the request.
func findCompatible(f *config.HostsFile, a *adhoc) *config.Host {
	if a.foreignJmp {
		return nil
	}
	for i := range f.Hosts {
		h := &f.Hosts[i]
		if !h.HasAddress(a.user, a.host, a.port) {
			continue
		}
		if a.identity != "" && paths.Expand(a.identity) != paths.Expand(h.Identity) {
			continue
		}
		if a.jump != "" && a.jump != h.Jump {
			continue
		}
		return h
	}
	return nil
}

// checkOptions applies the ssh_config whitelist to -o options.
func checkOptions(opts []string) error {
	for i := 0; i < len(opts); i++ {
		o := opts[i]
		if !strings.HasPrefix(o, "-o") {
			continue
		}
		val := o[2:]
		if val == "" && i+1 < len(opts) {
			i++
			val = opts[i]
		}
		k, _, _ := strings.Cut(val, "=")
		k, _, _ = strings.Cut(strings.TrimSpace(k), " ")
		if _, ok := config.CanonicalOption(k); !ok {
			return fmt.Errorf("ssh option %q is not allowed", k)
		}
	}
	return nil
}

func newLogFile() (string, error) {
	dir := paths.RuntimeDir()
	if err := fsutil.EnsureDir(dir); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "ssh-*.log")
	if err != nil {
		return "", err
	}
	name := f.Name()
	if err := f.Chmod(0o600); err != nil {
		f.Close()
		os.Remove(name)
		return "", err
	}
	return name, f.Close()
}

// pause keeps ssh output visible until the user presses Enter.
func pause(in io.Reader, out io.Writer) {
	fmt.Fprint(out, "\r\n[sx] press Enter to return ")
	b := make([]byte, 1)
	for {
		n, err := in.Read(b)
		if err != nil || (n == 1 && (b[0] == '\n' || b[0] == '\r')) {
			return
		}
	}
}

// lastLine forwards writes and remembers the last non-empty line.
type lastLine struct {
	w    io.Writer
	mu   sync.Mutex
	buf  []byte
	last string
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
	if s := strings.TrimSpace(string(l.buf)); s != "" {
		return s
	}
	return l.last
}
