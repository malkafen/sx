package app

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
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
	"github.com/malkafen/sx/internal/sshconfig"
	"github.com/malkafen/sx/internal/sysstat"
	"github.com/malkafen/sx/internal/vault"
)

// SSHProg is the ssh binary; replaced in tests.
var SSHProg = "ssh"

// ShareConnection makes each ssh session a ControlMaster on a socket of its
// own (unless the ssh configuration sets a ControlPath), so Sample reads the
// host over the open connection without another login.
var ShareConnection bool

// ErrNoSample: the load of the session's host cannot be read.
var ErrNoSample = errors.New("no load figures for this session")

// Sample reads the load of the session's host: this machine for a local
// shell, else the remote host through the session's ControlMaster. Without
// a live socket it gives ErrNoSample and connects nowhere.
func (s *Session) Sample(ctx context.Context) (sysstat.Sample, error) {
	if s.restored {
		return sysstat.Sample{}, ErrNoSample
	}
	if s.req.Local {
		return sysstat.Local()
	}
	if s.mux == "" {
		return sysstat.Sample{}, ErrNoSample
	}
	if st, err := os.Stat(s.mux); err != nil || st.Mode()&os.ModeSocket == 0 {
		return sysstat.Sample{}, ErrNoSample
	}
	out, err := exec.CommandContext(ctx, SSHProg, "-F", "/dev/null", "-o", "ControlMaster=no",
		"-o", "ControlPath="+strings.ReplaceAll(s.mux, "%", "%%"), "-o", "BatchMode=yes",
		"-T", "sx-sample", "--", sysstat.RemoteCommand).Output()
	smp := sysstat.Parse(out)
	if smp == (sysstat.Sample{}) {
		if err == nil {
			err = ErrNoSample
		}
		return smp, err
	}
	return smp, nil
}

// Request is what the user asked to connect to.
type Request struct {
	Preset    string
	Tenant    string
	Target    string   // saved host name or [user@]host[:port]
	SavedOnly bool     // reject an unknown name instead of treating it as an address
	Args      []string // ssh options, then the remote command (optionally after --)
	Name      string   // name for a new address (default: the address)
	// Groups go to the new host, or are added to the saved one, after a
	// successful login.
	Groups []string
	// Local runs a shell on this machine ($SHELL, else /bin/sh) in place of
	// ssh; Target and the rest are ignored.
	Local bool
}

// LocalLabel names a local shell session.
const LocalLabel = "local"

// SplitLine sets the requested @preset and separates -n and +groups from
// the SSH arguments without changing the remote command.
func (r *Request) SplitLine(args []string) (name string, groups, rest []string, err error) {
	i := 0
	for i < len(args) {
		a := args[i]
		if v, ok := strings.CutPrefix(a, "@"); ok {
			if v == "" || r.Preset != "" {
				return "", nil, nil, fmt.Errorf("use one @preset")
			}
			r.Preset = v
			i++
			continue
		}
		if v, ok := strings.CutPrefix(a, "-n"); ok {
			if v == "" {
				if i++; i == len(args) {
					return "", nil, nil, fmt.Errorf("-n needs a name")
				}
				v = args[i]
			}
			h := config.Host{Name: v, Host: "x"}
			if err := h.Validate(); err != nil {
				return "", nil, nil, err
			}
			name = v
			i++
			continue
		}
		if len(a) > 1 && a[0] == '+' {
			gs, err := config.ParseGroups(a[1:])
			if err != nil {
				return "", nil, nil, err
			}
			groups, _ = addGroups(groups, gs)
			i++
			continue
		}
		if a == "--" || len(a) < 2 || a[0] != '-' {
			break
		}
		rest = append(rest, a)
		i++
		if runner.TakesArg(a) && i < len(args) {
			rest = append(rest, args[i])
			i++
		}
	}
	return name, groups, append(rest, args[i:]...), nil
}

// addGroups appends the groups of add missing in have; added lists them.
func addGroups(have, add []string) (out, added []string) {
	for _, g := range add {
		if !slices.Contains(have, g) {
			have = append(have, g)
			added = append(added, g)
		}
	}
	return have, added
}

type adhoc struct {
	preset     string
	direct     bool
	user, host string
	port       int
	dest       string // ssh destination: [user@]host, no port or brackets
	identities []string
	jump       string         // tenant host name
	foreignJmp string         // raw -J value that is not a tenant host
	jumps      []*config.Host // resolved foreignJmp, nearest to the target first
	literal    []string       // hosts of foreignJmp that ssh gets as addresses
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
	LastLine       string   // last ssh message line (for the status line)
	Reason         string   // ssh's last message about the end of the connection
	JumpSaved      string   // name of a foreign jump saved as its own host, if any
	GroupsAdded    []string // requested groups added to an already saved Host
	Err            error    // launch or save error
}

// Lost reports a session that logged in and then ended with ssh's own error
// (exit 255): the connection dropped or was closed by the remote side.
func (r Result) Lost() bool { return r.Authed && !r.Cancelled && r.Code == 255 }

// LostWhy is a short reason of a lost connection from ssh's last message,
// "" when ssh said nothing more than that the connection was closed.
func (r Result) LostWhy() string {
	l := strings.TrimSuffix(r.Reason, ".")
	low := strings.ToLower(l)
	switch {
	case l == "" || strings.HasPrefix(l, "Connection to ") && strings.HasSuffix(l, " closed"):
		return ""
	case strings.Contains(low, "closed by"):
		return "closed by remote host"
	case strings.Contains(low, "reset"):
		return "reset by peer"
	case strings.Contains(low, "timeout") || strings.Contains(low, "timed out") || strings.Contains(low, "not responding"):
		return "timeout"
	case strings.Contains(low, "broken pipe"):
		return "broken pipe"
	case strings.Contains(low, "disconnect"):
		return "disconnected"
	}
	if i := strings.LastIndex(l, ": "); i >= 0 {
		l = l[i+2:]
	}
	if len(l) > 32 {
		return ""
	}
	return strings.ToLower(l)
}

// Retry is the request that opens the session again.
func (s *Session) Retry() Request {
	r := s.req
	r.SavedOnly = r.SavedOnly || s.named
	r.Groups = nil
	return r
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
// in the background; after the Authed event Attach connects its output to a
// screen (a TUI tab). Prompts are always delivered as events; after the
// Exited event Finish ends the session.
type Session struct {
	changedLogin bool
	req          Request
	Host         string // saved host name, "" for a new address
	NoTTY        bool   // Run: ssh -T, which wins over RequestTTY in ssh_config
	addr         *adhoc
	chain        []*config.Host
	literal      []string // hosts ssh gets as addresses, not aliases
	base         []string
	opts         []string
	command      []string
	creds        []askpass.Cred
	watch        bool

	proc      *runner.Proc
	events    chan Event
	stop      chan struct{} // closed when ssh has exited
	exited    chan struct{} // closed when the log is drained
	output    *lastLine
	tail      *tail // output after Attach
	sink      *runner.Sink
	cancelled atomic.Bool
	immediate bool // authentication cannot be observed: attach at once
	muxed     bool // over a live ControlMaster: attach at the first output, see awaitOutput
	stalled   atomic.Bool
	saved     bool // SaveAddress created Host
	grouped   bool // the requested groups were applied
	started   time.Time
	mu        sync.Mutex
	authLine  string
	finish    sync.Once

	mux    string // ControlPath of the connection, for Sample
	ownMux bool   // sx made mux and removes it

	restored bool // a placeholder that never ran, see Restored
	named    bool // the request named a saved host, see NamedHost
	rules    []config.ScopedRule

	// Existing is the saved host that already has the requested address when
	// a different name was asked for in Request.Name.
	Existing string

	Result Result
}

// Prepare resolves a request into a session without running anything.
func Prepare(r Request) (*Session, error) {
	if r.Local {
		return &Session{req: Request{Tenant: r.Tenant, Target: LocalLabel, Local: true}}, nil
	}
	return prepare(r, nil, runner.BaseArgs)
}

// Prepared is a host and its session, or the error that prevented preparation.
type Prepared struct {
	Host    string
	Session *Session
	Err     error
}

// PrepareGroup resolves each selected host once, in name order.
// Call snapshot once before using the sessions and its cleanup after all exit.
func PrepareGroup(t, preset string, sel Selection, command []string) (jobs []Prepared, snapshot func() (func(), error), err error) {
	f, err := config.LoadHosts(t)
	if err != nil {
		return nil, nil, err
	}
	names, err := sel.names(f, t)
	if err != nil {
		return nil, nil, err
	}
	baseArgs := func() ([]string, error) { return nil, nil }
	args := append([]string{"--"}, command...)
	jobs = make([]Prepared, 0, len(names))
	for _, name := range names {
		s, err := prepare(Request{Tenant: t, Target: name, Preset: preset, Args: args}, f, baseArgs)
		jobs = append(jobs, Prepared{Host: name, Session: s, Err: err})
	}
	snapshot = func() (func(), error) {
		path, remove, err := sshconfig.Snapshot(t, f)
		if err != nil {
			return nil, err
		}
		for _, j := range jobs {
			if j.Session != nil {
				j.Session.base = []string{"-F", path}
			}
		}
		return remove, nil
	}
	return jobs, snapshot, nil
}

func prepare(r Request, f *config.HostsFile, baseArgs func() ([]string, error)) (*Session, error) {
	if r.Target == "" {
		return nil, fmt.Errorf("nothing to connect to")
	}
	var err error
	if f == nil {
		f, err = config.LoadHosts(r.Tenant)
		if err != nil {
			return nil, err
		}
	}
	opts, command := runner.SplitSSHArgs(r.Args)
	s := &Session{req: r, command: command, watch: runner.CanWatchAuth(opts)}

	preset, ok := f.Presets[r.Preset]
	if r.Preset != "" && !ok {
		return nil, fmt.Errorf("unknown preset %q", r.Preset)
	}
	var extra config.Preset
	var jump string
	saved := f.Find(r.Target)
	if saved == nil && strings.HasPrefix(r.Target, "-") {
		return nil, fmt.Errorf("invalid target %q", r.Target)
	}
	if saved == nil && r.SavedOnly {
		return nil, &MissingHostError{r.Target, r.Tenant}
	}
	if saved != nil {
		s.Host, s.named = saved.Name, true
		var flags adhoc
		opts, err = flags.parseOptions(f, r.Tenant, opts)
		if err != nil {
			return nil, err
		}
		s.literal = flags.literal
		extra = flags.missing(preset)
		base := f.ResolveHost(*saved)
		h := flags.rawHost().Settings().Apply(extra.Apply(base))
		if !base.HasAddress(h.User, h.Host, h.Port) {
			if _, ok := base.Options["PreferredAuthentications"]; base.IsPassword() && !ok {
				opts = append(opts, "-o", "PreferredAuthentications=publickey,keyboard-interactive,password")
			}
			h.Auth = "key"
			s.changedLogin = true
		}
		s.chain = append([]*config.Host{&h}, flags.jumps...)
		jump = h.Jump
	} else {
		a, rest, err := parseAdhoc(f, r.Tenant, r.Target, opts)
		if err != nil {
			return nil, err
		}
		a.preset = r.Preset
		if gw := f.Find(f.Defaults.Jump); gw != nil && strings.EqualFold(gw.Host, a.host) && a.jump == "" && a.foreignJmp == "" && preset.Jump == "" {
			a.direct = true
		}
		opts = rest
		if c := findCompatible(f, a); c != nil {
			s.Host = c.Name
			if r.Name != "" && r.Name != c.Name {
				s.Existing = c.Name
			}
			s.chain = []*config.Host{c}
			jump = c.Jump
		} else {
			s.addr = a
			s.chain, s.literal = a.jumps, append(a.literal, a.host)
			h := f.ResolveHost(a.rawHost())
			jump = h.Jump
			extra = a.missing(h.Settings())
		}
	}
	if jump != "" {
		chain, err := f.Chain(jump)
		if err != nil {
			return nil, err
		}
		for _, hop := range chain {
			if hop.Name == s.Host {
				return nil, fmt.Errorf("host %s: jump loop via %s", s.Host, jump)
			}
		}
		s.chain = append(s.chain, chain...)
	}
	if slices.ContainsFunc(s.chain, func(h *config.Host) bool { return h.Name != "" }) {
		if s.base, err = baseArgs(); err != nil {
			return nil, err
		}
	}
	s.opts = append(opts, connectionOptions(r.Tenant, extra)...)
	s.rules = policyRules(f, s)
	return s, nil
}

// Restored is the placeholder session of a pane brought back from a saved
// layout: it never ran and resolves nothing. Label, Retry, Tenant and
// HasCommand work from r; Close, Cancel, Resize, Finish, Sample and Output
// do nothing. named is NamedHost of the saved session.
func Restored(r Request, named bool) *Session {
	if r.Local {
		r, named = Request{Tenant: r.Tenant, Target: LocalLabel, Local: true}, false
	}
	_, command := runner.SplitSSHArgs(r.Args)
	return &Session{req: r, command: command, restored: true, named: named}
}

// Restored reports a placeholder made by Restored.
func (s *Session) Restored() bool { return s.restored }

// NamedHost reports whether the request named a saved host of its tenant,
// not an address.
func (s *Session) NamedHost() bool { return s.named }

// Tenant returns the tenant of the session.
func (s *Session) Tenant() string { return s.req.Tenant }

// Target is the host or address the session was asked for; for a new
// address it is the one that is saved (-p and -l win over the target).
func (s *Session) Target() string {
	a := s.addr
	if a == nil {
		return s.req.Target
	}
	t := a.host
	if a.port != 0 && a.port != 22 && strings.Contains(t, ":") {
		t = "[" + t + "]"
	}
	if a.user != "" {
		t = a.user + "@" + t
	}
	if a.port != 0 && a.port != 22 {
		t += ":" + strconv.Itoa(a.port)
	}
	return t
}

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
	return s.UsePasswordsContext(context.Background(), pw)
}

// UsePasswordsContext binds passwords with cancellable SSH configuration probes.
func (s *Session) UsePasswordsContext(ctx context.Context, pw map[string]string) error {
	creds, err := runner.Creds(ctx, s.base, s.req.Tenant, s.chain, pw)
	if err != nil {
		return err
	}
	s.creds = creds
	return nil
}

// HasCommand reports whether a remote command was given.
func (s *Session) HasCommand() bool { return len(s.command) > 0 }

// Start launches ssh in the background on a pty of the given size.
func (s *Session) Start(rows, cols int) error {
	s.events = make(chan Event, 64)
	s.stop = make(chan struct{})
	s.exited = make(chan struct{})
	s.output = &lastLine{w: io.Discard}
	first := make(chan struct{})
	s.sink = runner.NewSink(&notifyWriter{w: s.output, ch: first})
	if s.req.Local {
		return s.startLocal(rows, cols)
	}

	base, removeConfig, err := runner.ExplicitArgs(s.base, s.literal)
	if err != nil {
		return err
	}
	defer func() {
		if s.proc == nil {
			removeConfig()
		}
	}()
	dest := append(append([]string{}, s.opts...), "--", s.dest())
	args := append([]string{}, base...)
	// One ssh -G covers all: whether a ControlMaster would be reused (so
	// login cannot be observed) and whether some ConnectTimeout or
	// ServerAliveInterval already applies, so sx adds its defaults only when
	// nothing else set them.
	info, ok := runner.ProbeG(context.Background(), SSHProg, append(append([]string{}, base...), dest...))
	var logPath string
	if s.watch {
		p, err := newLogFile()
		if err != nil {
			return err
		}
		logPath = p
		args = append(args, runner.AuthLogArgs(logPath)...)
		s.immediate = ok && info.MuxActive
		s.muxed = s.immediate && !s.HasCommand()
	} else {
		s.immediate = true
	}
	if ok && !info.ConnectTimeout {
		args = append(args, "-o", fmt.Sprintf("ConnectTimeout=%d", runner.DefaultConnectTimeout))
	}
	if ok && !info.ServerAlive {
		args = append(args, "-o", fmt.Sprintf("ServerAliveInterval=%d", runner.DefaultServerAliveInterval))
	}
	if ok && ShareConnection {
		if info.ControlPath != "" {
			s.mux = info.ControlPath
		} else if p, err := newMuxPath(); err == nil {
			s.mux, s.ownMux = p, true
			args = append(args, "-o", "ControlMaster=auto", "-o", "ControlPath="+strings.ReplaceAll(p, "%", "%%"),
				"-o", "ControlPersist=no")
		}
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
	decided := make(chan struct{})
	switch {
	case s.muxed:
		go s.awaitOutput(first, decided)
	case s.immediate:
		s.events <- Event{Authed: true}
		close(decided)
	default:
		close(decided)
	}
	go func() {
		<-proc.Done()
		close(s.stop)
		<-decided // Authed, if any, goes before Exited
		if lw != nil {
			lw.Stop()
			os.Remove(logPath)
		}
		if s.ownMux {
			os.Remove(s.mux)
		}
		removeConfig()
		close(s.exited)
		s.events <- Event{Exited: true}
	}()
	return nil
}

// muxWait is how long a session over a live ControlMaster may stay silent
// before it is stopped as stalled: the master may hold a connection to a
// host that is gone, and then ssh waits for it without a timeout.
var muxWait = time.Duration(runner.DefaultConnectTimeout) * time.Second

// awaitOutput reports the login of a session over a live ControlMaster at
// its first output and stops a session that stays silent for muxWait.
func (s *Session) awaitOutput(first, decided chan struct{}) {
	defer close(decided)
	t := time.NewTimer(muxWait)
	defer t.Stop()
	select {
	case <-first:
	case <-s.stop:
		select {
		case <-first:
		default:
			return
		}
	case <-t.C:
		s.stalled.Store(true)
		s.proc.Kill()
		return
	}
	s.events <- Event{Authed: true}
}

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

// startLocal launches the user's shell; it is "logged in" at once.
func (s *Session) startLocal(rows, cols int) error {
	sh := os.Getenv("SHELL")
	if sh == "" {
		sh = "/bin/sh"
	}
	proc, err := runner.Start(runner.Spec{Prog: sh, Rows: rows, Cols: cols, Out: s.sink, Local: true})
	if err != nil {
		return err
	}
	s.proc, s.immediate, s.started = proc, true, time.Now()
	s.events <- Event{Authed: true}
	go func() {
		<-proc.Done()
		close(s.stop)
		close(s.exited)
		s.events <- Event{Exited: true}
	}()
	return nil
}

// Run runs the remote command without the TUI on the caller's stdin, stdout
// and stderr and returns ssh's exit code. ssh questions go to the terminal;
// without one (interactive false) they are refused, so nothing waits for an
// answer. A new address is not saved. ctx is a runner.SignalContext.
func (s *Session) Run(ctx context.Context, stdin io.Reader, stdout, stderr io.Writer, interactive bool) (int, error) {
	if ctx.Err() == context.Canceled {
		return 1, runner.ErrNotRun
	}
	dest := append([]string{}, s.opts...)
	if s.NoTTY {
		dest = append(dest, "-T")
	}
	dest = append(dest, "--", s.dest())
	base, removeConfig, err := runner.ExplicitArgs(s.base, s.literal)
	if err != nil {
		return 1, err
	}
	defer removeConfig()
	args := append(s.timeout(ctx, base, dest), dest...)
	return s.exec(ctx, SSHProg, "ssh", append(args, s.command...), stdin, stdout, stderr, interactive)
}

// SCPProg is the scp binary; replaced in tests.
var SCPProg = "scp"

// CopySession holds a saved host and the inventory used to resolve it.
type CopySession struct {
	*Session
	hosts *config.HostsFile
}

// PrepareCopy resolves one saved host without starting scp or opening the vault.
func PrepareCopy(t, preset, host string) (*CopySession, error) {
	f, err := sshconfig.SyncTenant(t)
	if err != nil {
		return nil, err
	}
	r := Request{Tenant: t, Preset: preset, Target: host, SavedOnly: true}
	s, err := prepare(r, f, func() ([]string, error) { return nil, nil })
	if err != nil {
		return nil, err
	}
	return &CopySession{Session: s, hosts: f}, nil
}

// RemotePath is path on the session's host as an scp operand.
func (s *CopySession) RemotePath(path string) string { return s.dest() + ":" + path }

// Copy runs scp with one configuration for password prompts, probes and all operands.
func (s *CopySession) Copy(ctx context.Context, args []string, pw map[string]string, stdout, stderr io.Writer, interactive bool) (int, error) {
	if ctx.Err() != nil {
		return 1, runner.ErrNotRun
	}
	path, remove, err := sshconfig.Snapshot(s.req.Tenant, s.hosts)
	if err != nil {
		return 1, err
	}
	defer remove()
	s.base = []string{"-F", path}
	if err := s.UsePasswordsContext(ctx, pw); err != nil {
		if ctx.Err() != nil {
			return 1, runner.ErrNotRun
		}
		return 1, err
	}
	dest := append(slices.Clone(s.opts), s.dest())
	opts := append(s.timeout(ctx, s.base, dest), s.opts...)
	code, err := s.exec(ctx, SCPProg, "scp", append(opts, args...), nil, stdout, stderr, interactive)
	if errors.Is(err, runner.ErrInterrupted) {
		return code, nil
	}
	return code, err
}

// timeout is base plus a ConnectTimeout unless the ssh configuration for
// dest sets one.
func (s *Session) timeout(ctx context.Context, base, dest []string) []string {
	args := append([]string{}, base...)
	if info, ok := runner.ProbeG(ctx, SSHProg, append(append([]string{}, base...), dest...)); ok && !info.ConnectTimeout {
		args = append(args, "-o", fmt.Sprintf("ConnectTimeout=%d", runner.DefaultConnectTimeout))
	}
	return args
}

// exec runs prog with the session's stored passwords through askpass and
// records the use of a saved host as op.
func (s *Session) exec(ctx context.Context, prog, op string, args []string, stdin io.Reader, stdout, stderr io.Writer, interactive bool) (int, error) {
	var ask askpass.AskFunc
	if !interactive {
		ask = func(askpass.Prompt) (string, bool, bool) { return "", false, true }
	}
	started := time.Now()
	code, err := runner.Exec(ctx, runner.Spec{Prog: prog, Args: args, Creds: s.creds, Ask: ask}, stdin, stdout, stderr)
	for i := range s.creds {
		s.creds[i].Password = ""
	}
	s.creds = nil
	if s.Host != "" && (err == nil || errors.Is(err, runner.ErrTimeout) ||
		errors.Is(err, runner.ErrInterrupted) || errors.Is(err, runner.ErrOutputInterrupted)) {
		_ = history.Append(s.req.Tenant, history.Record{
			Host: s.Host, Op: op, DurationMs: time.Since(started).Milliseconds(), Exit: code,
		})
	}
	return code, err
}

// Events delivers prompts, authentication and exit of a started session.
func (s *Session) Events() <-chan Event { return s.events }

// Output returns the last line ssh printed so far.
func (s *Session) Output() string {
	if s.output == nil {
		return ""
	}
	return s.output.get()
}

// Cancel stops a login in progress.
func (s *Session) Cancel() {
	s.cancelled.Store(true)
	if s.proc != nil {
		s.proc.Kill()
	}
}

// Close ends a logged-in session (closing its tab); it still counts as used.
func (s *Session) Close() {
	if s.proc != nil {
		s.proc.Kill()
	}
}

// Resize sets the pty size.
func (s *Session) Resize(rows, cols int) {
	if s.proc != nil {
		s.proc.Resize(rows, cols)
	}
}

func (s *Session) ask(p askpass.Prompt) (string, bool, bool) {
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

// Attach sends the buffered and all further output of ssh to w and returns
// a writer for the user's input.
func (s *Session) Attach(w io.Writer) io.Writer {
	s.mu.Lock()
	s.tail = &tail{w: w}
	s.mu.Unlock()
	return s.proc.Attach(s.tail)
}

// SaveAddress saves a new address right after the Authed event, so that a
// long session does not wait for its end. It returns the new host name, or
// "" when nothing was saved (a saved host, or a login that could only be
// judged by the exit code; Finish handles those).
func (s *Session) SaveAddress() (string, error) {
	if s.immediate {
		return "", nil
	}
	if s.Host != "" || s.addr == nil {
		return "", s.applyGroups()
	}
	name, err := s.save()
	if !ok(err) {
		return "", fmt.Errorf("connected, but not saved: %w", err)
	}
	s.Host, s.saved = name, true
	return name, err
}

// Finish waits for ssh to exit, saves a new address after a successful
// login and returns the result.
func (s *Session) Finish() Result {
	if s.restored {
		return s.Result
	}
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
		if s.req.Local {
			res.Authed = !res.Cancelled
			return
		}
		s.mu.Lock()
		authLine, tl := s.authLine, s.tail
		s.mu.Unlock()
		if tl != nil {
			res.Reason = tl.reason()
		}
		switch {
		case s.stalled.Load():
			res.LastLine = fmt.Sprintf("no answer over the ControlMaster connection in %ds", int(muxWait/time.Second))
		case authLine != "":
			res.Authed = true
			res.ManualPassword = !s.changedLogin && answered == 0 && byPassword(authLine)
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
		if res.Authed {
			if err := s.applyGroups(); err != nil && res.Err == nil {
				res.Err = err
			}
		}
		res.Host = host
		res.Saved = res.Saved || s.saved
		if host != "" && !res.Cancelled {
			_ = history.Append(s.req.Tenant, history.Record{
				Host: host, Op: "ssh", DurationMs: time.Since(s.started).Milliseconds(), Exit: code,
			})
		}
	})
	return s.Result
}

func (s *Session) dest() string {
	if s.Host != "" {
		return config.Alias(s.req.Tenant, s.Host)
	}
	return s.addr.dest
}

func (s *Session) save() (string, error) {
	for _, path := range s.addr.identities {
		if err := config.ValidateStoredIdentity(path); err != nil {
			return "", err
		}
	}
	var name string
	err := locked(func() error {
		var err error
		name, err = s.saveLocked()
		return err
	})
	return name, err
}

func (s *Session) saveLocked() (string, error) {
	f, err := config.LoadHosts(s.req.Tenant)
	if err != nil {
		return "", err
	}
	a := s.addr
	if c := findCompatible(f, a); c != nil {
		s.Host = c.Name
		return c.Name, s.applyGroupsLocked()
	}
	base := s.req.Name
	if base == "" {
		base = a.host
		if a.port != 0 && a.port != 22 {
			base += "-" + strconv.Itoa(a.port)
		}
	}
	jump := a.jump
	var warn error
	if jump == "" && a.foreignJmp != "" {
		if name, jerr := saveForeignJump(f, a.foreignJmp); jerr == nil {
			jump, s.Result.JumpSaved = name, name
		} else {
			warn = &Warning{fmt.Errorf("jump %s not saved: add it as a host and set it with ctrl+e", a.foreignJmp)}
		}
	}
	h := a.rawHost()
	h.Name, h.Jump, h.Groups = f.FreeName(base), jump, slices.Clone(s.req.Groups)
	h.Direct = a.direct
	s.grouped = true
	f.Hosts = append(f.Hosts, h)
	if err := saveHosts(s.req.Tenant, f); !ok(err) {
		return "", err
	} else if err != nil {
		return h.Name, err
	}
	return h.Name, warn
}

// applyGroups adds the requested groups to the saved host s.Host, once.
func (s *Session) applyGroups() error {
	return locked(s.applyGroupsLocked)
}

func (s *Session) applyGroupsLocked() error {
	if len(s.req.Groups) == 0 || s.grouped || s.Host == "" {
		return nil
	}
	s.grouped = true
	f, err := config.LoadHosts(s.req.Tenant)
	if err != nil {
		return fmt.Errorf("groups not added: %w", err)
	}
	h := f.Find(s.Host)
	if h == nil {
		return nil
	}
	var added []string
	if h.Groups, added = addGroups(h.Groups, s.req.Groups); len(added) == 0 {
		return nil
	}
	err = saveHosts(s.req.Tenant, f)
	if !ok(err) {
		return fmt.Errorf("groups not added: %w", err)
	}
	s.Result.GroupsAdded = added
	return err
}

// saveForeignJump saves raw (a -J value that parseAdhoc could not resolve
// to a saved host) as a new host and returns its name. It fails for
// anything config.ParseAddress cannot parse as a single [user@]host[:port],
// in particular a multi-hop "a,b" jump list.
func saveForeignJump(f *config.HostsFile, raw string) (string, error) {
	user, host, port, ok := parseJumpAddr(raw)
	if !ok {
		return "", fmt.Errorf("invalid jump address %q", raw)
	}
	base := host
	if port != 0 && port != 22 {
		base += "-" + strconv.Itoa(port)
	}
	// A raw -J hop did not inherit the target tenant's connection settings.
	h := config.Host{Name: f.FreeName(base), Host: host, Port: port, User: user, NoDefaults: true}
	if err := h.Validate(); err != nil {
		return "", err
	}
	f.Hosts = append(f.Hosts, h)
	return h.Name, nil
}

// byPassword reports whether ssh's "Authenticated to" line names a
// password method.
func byPassword(line string) bool {
	return strings.Contains(line, `"password"`) || strings.Contains(line, `"keyboard-interactive"`)
}

// DraftHost parses a new address and its search-line arguments for editing
// without connecting. Only a saved host can be used as a jump in the form.
func DraftHost(tenant, target string, args []string) (config.Host, error) {
	var r Request
	name, groups, rest, err := r.SplitLine(args)
	if err != nil {
		return config.Host{}, err
	}
	f, err := config.LoadHosts(tenant)
	if err != nil {
		return config.Host{}, err
	}
	opts, _ := runner.SplitSSHArgs(rest)
	// SSH can take extra options and multiple keys. The form has one field per option.
	seen := make(map[string]bool)
	for i := 0; i < len(opts); i++ {
		flag := opts[i][:2]
		if !strings.ContainsAny(flag[1:], "lpiJ") {
			return config.Host{}, fmt.Errorf("the form accepts only SSH options -l, -p, -i and -J")
		}
		if seen[flag] {
			return config.Host{}, fmt.Errorf("use %s once in the form", flag)
		}
		seen[flag] = true
		if runner.TakesArg(opts[i]) {
			i++
		}
	}
	a, _, err := parseAdhoc(f, tenant, target, opts)
	if err != nil {
		return config.Host{}, err
	}
	if a.foreignJmp != "" {
		return config.Host{}, fmt.Errorf("save the jump host first")
	}
	h := a.rawHost()
	if err := config.ValidateStoredIdentity(h.Identity); err != nil {
		return config.Host{}, err
	}
	h.Name, h.Groups, h.Preset = name, groups, r.Preset
	return h, nil
}

// parseAdhoc parses an address and the -l/-p/-i/-J options. A -J naming a
// tenant host, or a saved host at the same address as a foreign one, is
// rewritten to its alias in the returned options.
func parseAdhoc(f *config.HostsFile, t, target string, opts []string) (*adhoc, []string, error) {
	user, host, port, err := config.ParseAddress(target)
	if err != nil {
		return nil, nil, err
	}
	a := &adhoc{user: user, host: host, dest: host}
	if user != "" {
		a.dest = user + "@" + host
	}
	out, err := a.parseOptions(f, t, opts)
	if err != nil {
		return nil, nil, err
	}
	// ssh does not split host:port, so the address port goes to -p; an
	// explicit -p wins, as -l wins over user@.
	if port != 0 && a.port == 0 {
		a.port = port
		out = append([]string{"-p", strconv.Itoa(port)}, out...)
	}
	probe := config.Host{Name: "probe", Host: a.host, User: a.user, Port: a.port}
	if err := probe.Validate(); err != nil {
		return nil, nil, fmt.Errorf("%s: %s", target, strings.TrimPrefix(err.Error(), "host probe: "))
	}
	return a, out, nil
}

// findCompatible returns a saved host with the same user, host and port whose
// key and jump do not contradict the request.
func findCompatible(f *config.HostsFile, a *adhoc) *config.Host {
	if a.foreignJmp != "" {
		return nil
	}
	want := f.ResolveHost(a.rawHost())
	for i := range f.Hosts {
		h := f.ResolveHost(f.Hosts[i])
		if a.preset != "" && a.preset != h.Preset {
			continue
		}
		if !h.HasAddress(want.User, a.host, want.Port) {
			continue
		}
		if want.Identity != "" && paths.Expand(want.Identity) != paths.Expand(h.Identity) {
			continue
		}
		if (want.Direct || want.Jump != "") && (want.Jump != h.Jump || want.Direct != h.Direct) {
			continue
		}
		return &h
	}
	return nil
}

func jumpHost(f *config.HostsFile, t, raw string, addr config.Host) (*config.HostsFile, string, config.Host) {
	if h := f.Find(raw); h != nil {
		return f, t, f.ResolveHost(*h)
	}
	tenant, name, ok := strings.Cut(strings.TrimPrefix(addr.Host, "_"), ".")
	if ok && config.ValidateTenant(tenant) == nil && config.Alias(tenant, name) == addr.Host {
		hosts := f
		if tenant != t {
			// Like ssh_config generation, omit broken tenants.
			hosts, _ = config.LoadHosts(tenant)
		}
		if hosts != nil {
			if h := hosts.Find(name); h != nil {
				return hosts, tenant, hosts.ResolveHost(*h)
			}
		}
	}
	for _, saved := range f.Hosts {
		if h := f.ResolveHost(saved); h.HasAddress(addr.User, addr.Host, addr.Port) {
			return f, t, h
		}
	}
	return f, t, addr
}

func (a *adhoc) parseJump(f *config.HostsFile, t, val string) (string, error) {
	hops := strings.Split(val, ",")
	for i, raw := range slices.Backward(hops) {
		if i == 0 && raw == "none" && f.Find(raw) == nil {
			if len(hops) == 1 {
				a.direct = true
				return val, nil
			}
			continue
		}
		user, host, port, err := config.ParseAddress(raw)
		if err != nil {
			return "", fmt.Errorf("invalid jump %q", raw)
		}
		hosts, tenant, base := jumpHost(f, t, raw, config.Host{Host: host, User: user, Port: port})
		if base.Name == "" {
			a.literal = append(a.literal, host)
			a.jumps = append(a.jumps, &base)
			if port == 0 && strings.Contains(host, ":") {
				hops[i] = Addr(&base)
			}
			continue
		}
		h := config.Preset{User: user, Port: port}.Apply(base)
		if !base.HasAddress(h.User, h.Host, h.Port) {
			h.Auth = "key"
		} else {
			hops[i] = config.Alias(tenant, h.Name)
			if len(hops) == 1 && tenant == t {
				a.jump = h.Name
				return hops[i], nil
			}
		}
		chain := []*config.Host{&h}
		// OpenSSH supplies the preceding hops as -J to every hop except the first.
		if i == 0 && h.Jump != "" {
			inherited, err := hosts.Chain(h.Jump)
			if err != nil {
				return "", err
			}
			chain = append(chain, inherited...)
		}
		if tenant != t {
			// Vault lookups use names in the selected tenant only.
			for _, hop := range chain {
				hop.Name = config.Alias(tenant, hop.Name)
				hop.Auth = "key"
			}
		}
		a.jumps = append(a.jumps, chain...)
	}
	a.foreignJmp = val
	return strings.Join(hops, ","), nil
}

func (a *adhoc) parseOptions(f *config.HostsFile, t string, opts []string) ([]string, error) {
	out := make([]string, 0, len(opts)+2)
	loginSet := false
	for i := 0; i < len(opts); i++ {
		o := opts[i]
		j := runner.ArgOption(o)
		if j == 0 {
			out = append(out, o)
			continue
		}
		start := i
		flag, val := o[j], o[j+1:]
		if val == "" && i+1 < len(opts) {
			i++
			val = opts[i]
		}
		if flag == 'o' {
			k, _, _ := strings.Cut(val, "=")
			k, _, _ = strings.Cut(strings.TrimSpace(k), " ")
			if _, ok := config.CanonicalOption(k); !ok {
				return nil, fmt.Errorf("ssh option %q is not allowed", k)
			}
		}
		if strings.IndexByte("lpiJ", flag) < 0 {
			out = append(out, opts[start:i+1]...)
			continue
		}
		if val == "" {
			return nil, fmt.Errorf("option -%c needs a value", flag)
		}
		if j > 1 {
			out = append(out, o[:j])
		}
		// OpenSSH uses the first -l and -p, overriding user@host:port.
		switch flag {
		case 'l':
			if !loginSet {
				a.user, loginSet = val, true
			}
		case 'p':
			p, err := strconv.Atoi(val)
			if err != nil || p < 1 || p > 65535 {
				return nil, fmt.Errorf("invalid port %q", val)
			}
			if a.port == 0 {
				a.port = p
			}
		case 'i':
			a.identities = append(a.identities, val)
		case 'J':
			if a.jump != "" || a.foreignJmp != "" || a.direct {
				return nil, fmt.Errorf("use -J once")
			}
			var err error
			val, err = a.parseJump(f, t, val)
			if err != nil {
				return nil, err
			}
		}
		if flag == 'J' && i == start {
			out = append(out, "-J"+val)
		} else {
			out = append(out, "-"+string(flag), val)
		}
	}
	return out, nil
}

// parseJumpAddr parses raw as a single [user@]host[:port] jump address,
// rejecting a multi-hop "a,b" list and anything config.ParseAddress rejects.
func parseJumpAddr(raw string) (user, host string, port int, ok bool) {
	if strings.Contains(raw, ",") {
		return "", "", 0, false
	}
	user, host, port, err := config.ParseAddress(raw)
	return user, host, port, err == nil
}

// newMuxPath is a fresh ControlPath in the runtime directory; ssh creates
// the socket. A path too long for a unix socket gives an error.
func newMuxPath() (string, error) {
	dir := paths.RuntimeDir()
	if err := fsutil.EnsureDir(dir); err != nil {
		return "", err
	}
	var b [6]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	p := filepath.Join(dir, "cm-"+hex.EncodeToString(b[:]))
	if len(p) > 100 {
		return "", fmt.Errorf("control path %s is too long", p)
	}
	return p, nil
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
