package app

import (
	"context"
	"io"
	"os"
	"strings"
	"time"

	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/runner"
)

// Start launches ssh in the background on a pty of the given size.
func (s *Session) Start(rows, cols int) error {
	return s.StartContext(context.Background(), rows, cols)
}

// StartContext is Start with cancellable pre-launch SSH configuration probes.
func (s *Session) StartContext(ctx context.Context, rows, cols int) error {
	s.events = make(chan Event, 64)
	s.stop = make(chan struct{})
	s.exited = make(chan struct{})
	s.output = &lastLine{w: io.Discard}
	first := make(chan struct{})
	s.sink = runner.NewSink(&notifyWriter{w: s.output, ch: first})
	if s.req.Local {
		return s.startLocal(rows, cols)
	}

	base, removeConfig, err := s.connectionConfig(ctx)
	if err != nil {
		return err
	}
	defer func() {
		if s.proc == nil {
			removeConfig()
		}
	}()
	args, logPath, err := s.sshArgs(ctx, base)
	if err != nil {
		return err
	}
	proc, lw, err := s.launchSSH(args, logPath, rows, cols)
	if err != nil {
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
	go s.waitForExit(proc, decided, lw, logPath, removeConfig)
	return nil
}

// sshArgs builds the arguments of ssh, creates its log file and sets how the
// login is observed. It must run before launchSSH, whose log watcher reads
// s.immediate from another goroutine.
func (s *Session) sshArgs(ctx context.Context, base []string) (args []string, logPath string, err error) {
	dest := append(append([]string{}, s.opts...), "--", s.dest())
	args, info, ok := connectionArgs(ctx, base, dest)
	if err := ctx.Err(); err != nil {
		return nil, "", err
	}
	if s.watch {
		if logPath, err = newLogFile(); err != nil {
			return nil, "", err
		}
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
	return args, logPath, nil
}

func (s *Session) launchSSH(args []string, logPath string, rows, cols int) (*runner.Proc, *runner.LogWatcher, error) {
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
		return nil, nil, err
	}
	return proc, lw, nil
}

func (s *Session) waitForExit(proc *runner.Proc, decided <-chan struct{}, lw *runner.LogWatcher, logPath string, removeConfig func()) {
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

// Attach sends the buffered and all further output of ssh to w and returns
// a writer for the user's input.
func (s *Session) Attach(w io.Writer) io.Writer {
	s.mu.Lock()
	s.tail = &tail{w: w}
	s.mu.Unlock()
	return s.proc.Attach(s.tail)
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
