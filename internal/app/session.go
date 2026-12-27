package app

import (
	"context"
	"maps"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/malkafen/sx/internal/askpass"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/runner"
	"github.com/malkafen/sx/internal/sshconfig"
	"github.com/malkafen/sx/internal/vault"
)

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
	recorded     []*config.Host
	req          Request
	Host         string // saved host name, "" for a new address
	NoTTY        bool   // Run: ssh -T, which wins over RequestTTY in ssh_config
	addr         *adhoc
	matched      *config.HostsFile
	foreign      map[string]*config.HostsFile
	chain        []*config.Host
	groupTarget  []*config.Host
	keyHops      []string
	aliases      []string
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
	saved     bool // this session created the saved host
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
	base := s.base
	if s.matched != nil {
		args, remove, err := s.connectionConfig(ctx)
		if err != nil {
			return err
		}
		defer remove()
		base = args
	}
	creds, err := runner.Creds(ctx, base, s.req.Tenant, s.chain, pw)
	if err != nil {
		return err
	}
	s.creds = creds
	return nil
}

// HasCommand reports whether a remote command was given.
func (s *Session) HasCommand() bool { return len(s.command) > 0 }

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

func (s *Session) dest() string {
	if s.Host != "" {
		return config.Alias(s.req.Tenant, s.Host)
	}
	return s.addr.dest
}

func (s *Session) connectionConfig(ctx context.Context) ([]string, func(), error) {
	if s.matched == nil {
		return runner.ExplicitArgs(ctx, s.base, s.literal, s.keyHops...)
	}
	all := map[string]*config.HostsFile{s.req.Tenant: s.matched}
	maps.Copy(all, s.foreign)
	path, remove, err := sshconfig.SessionConfig(ctx, all, s.literal, s.keyHops, s.aliases)
	if err != nil {
		return nil, nil, err
	}
	return []string{"-F", path}, remove, nil
}
