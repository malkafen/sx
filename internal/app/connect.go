package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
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
	"github.com/malkafen/sx/internal/vault"
)

// SSHProg is the ssh binary; replaced in tests.
var SSHProg = "ssh"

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
		return &Session{req: localRequest(r.Tenant)}, nil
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
		r, named = localRequest(r.Tenant), false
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
	args, info, ok := connectionArgs(context.Background(), base, dest)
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
	s.clearCredentials()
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
	args, _, _ := connectionArgs(ctx, base, dest)
	args = append(args, dest...)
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
	if ctx.Err() == context.Canceled {
		return 1, runner.ErrNotRun
	}
	path, remove, err := sshconfig.Snapshot(s.req.Tenant, s.hosts)
	if err != nil {
		return 1, err
	}
	defer remove()
	s.base = []string{"-F", path}
	if err := s.UsePasswordsContext(ctx, pw); err != nil {
		switch ctx.Err() {
		case context.DeadlineExceeded:
			return runner.ExitTimeout, runner.ErrTimeout
		case context.Canceled:
			return 1, runner.ErrNotRun
		}
		return 1, err
	}
	dest := append(slices.Clone(s.opts), s.dest())
	opts, _, _ := connectionArgs(ctx, s.base, dest)
	opts = append(opts, s.opts...)
	code, err := s.exec(ctx, SCPProg, "scp", append(opts, args...), nil, stdout, stderr, interactive)
	if errors.Is(err, runner.ErrInterrupted) {
		return code, nil
	}
	return code, err
}

func connectionArgs(ctx context.Context, base, dest []string) ([]string, runner.GInfo, bool) {
	args := slices.Clone(base)
	info, ok := runner.ProbeG(ctx, SSHProg, append(args, dest...))
	if ok && !info.ConnectTimeout {
		args = append(args, "-o", fmt.Sprintf("ConnectTimeout=%d", runner.DefaultConnectTimeout))
	}
	if ok && !info.ServerAlive {
		args = append(args, "-o", fmt.Sprintf("ServerAliveInterval=%d", runner.DefaultServerAliveInterval))
	}
	return args, info, ok
}

// exec runs prog with the session's stored passwords through askpass and
// records the use of a saved host as op.
func (s *Session) exec(ctx context.Context, prog, op string, args []string, stdin io.Reader, stdout, stderr io.Writer, interactive bool) (int, error) {
	var ask askpass.AskFunc
	if !interactive {
		ask = func(askpass.Prompt) (string, bool, bool) { return "", false, true }
	}
	started := time.Now()
	spec := runner.Spec{Prog: prog, Args: args, Creds: s.creds, Ask: ask}
	code, err := runner.Exec(ctx, spec, stdin, stdout, stderr)
	s.clearCredentials()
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
		base = defaultHostName(a.host, a.port)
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
	base := defaultHostName(host, port)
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

func defaultHostName(host string, port int) string {
	if port == 0 || port == 22 {
		return host
	}
	return host + "-" + strconv.Itoa(port)
}

func (s *Session) clearCredentials() {
	for i := range s.creds {
		s.creds[i].Password = ""
	}
	s.creds = nil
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
