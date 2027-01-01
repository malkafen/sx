package app

import (
	"fmt"
	"strings"
	"time"

	"github.com/malkafen/sx/internal/history"
)

// Result describes a finished connection.
type Result struct {
	Code      int
	local     bool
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
func (r Result) Lost() bool { return !r.local && r.Authed && !r.Cancelled && r.Code == 255 }

// LostWhy is a short reason of a lost connection from ssh's last message,
// "" when ssh said nothing more than that the connection was closed.
func (r Result) LostWhy() string {
	l := strings.TrimSuffix(r.Reason, ".")
	low := strings.ToLower(l)
	switch {
	case l == "" || strings.HasPrefix(l, "Connection to ") && strings.HasSuffix(l, " closed"):
		return ""
	case strings.HasPrefix(l, "ssh: Could not resolve hostname "):
		return "could not resolve host name"
	}
	if reason := disconnectReason(low); reason != "" {
		return reason
	}
	if i := strings.LastIndex(l, ": "); i >= 0 {
		l = l[i+2:]
	}
	if len(l) > 32 {
		return ""
	}
	return strings.ToLower(l)
}

func disconnectReason(low string) string {
	switch {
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
	return ""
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
		code, answers, err := s.proc.Result()
		s.proc.Close()
		res.Code = code
		res.local = s.req.Local
		res.LastLine = s.output.get()
		res.Cancelled = s.cancelled.Load()
		if err != nil {
			res.Err = err
			return
		}
		if res.local {
			res.Authed = !res.Cancelled
			return
		}
		s.judgeLogin(answers.Stored, answers.Typed)
		s.saveLogin()
		if res.Host != "" && !res.Cancelled {
			s.record(history.Record{
				Host: res.Host, Op: "ssh", DurationMs: time.Since(s.started).Milliseconds(), Exit: code,
			})
		}
	})
	return s.Result
}

func (s *Session) judgeLogin(answered int, typed string) {
	res := &s.Result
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
		res.Authed = res.Code != 255
	}
}

// saveLogin saves a new address and the requested groups after a login and
// sets the host fields of the result.
func (s *Session) saveLogin() {
	res := &s.Result
	host := s.Host
	if host == "" && res.Authed {
		name, err := s.save()
		if s.Host == "" && !ok(err) {
			res.Err = fmt.Errorf("connected, but not saved: %w", err)
		} else {
			host, res.Err = name, err
		}
	}
	if res.Authed {
		if err := s.applyGroups(); err != nil && res.Err == nil {
			res.Err = err
		}
	}
	res.Host = host
	res.Saved = s.saved
}

// byPassword reports whether ssh's "Authenticated to" line names a
// password method.
func byPassword(line string) bool {
	return strings.Contains(line, `"password"`) || strings.Contains(line, `"keyboard-interactive"`)
}
