package runner

import (
	"bytes"
	"strings"
	"testing"
	"time"
)

func startShell(t *testing.T, script string) *Proc {
	t.Helper()
	p, err := Start(Spec{Prog: "sh", Args: []string{"-c", script}})
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// TestSessionTerm checks that a session gets sx's TERM whatever the outer
// terminal is.
func TestSessionTerm(t *testing.T) {
	t.Setenv("TERM", "xterm-ghostty")
	var out bytes.Buffer
	p, err := Start(Spec{Prog: "sh", Args: []string{"-c", "echo term=$TERM"}, Out: NewSink(&out)})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	<-p.done
	if !strings.Contains(out.String(), "term=xterm-256color") {
		t.Fatalf("session output %q", out.String())
	}
}

// TestKillGracefulHUP checks that a process which exits on SIGHUP is not
// SIGKILLed: it should finish well within the grace period.
func TestKillGracefulHUP(t *testing.T) {
	p := startShell(t, "sleep 30")
	defer p.Close()
	start := time.Now()
	p.Kill()
	select {
	case <-p.done:
	case <-time.After(killGrace):
		t.Fatal("process ignoring SIGHUP was not reaped before the grace period")
	}
	if d := time.Since(start); d >= killGrace {
		t.Fatalf("took %v, expected a quick HUP exit", d)
	}
}

// TestKillSIGKILLAfterGrace checks that a process ignoring SIGHUP is
// SIGKILLed once the grace period elapses.
func TestKillSIGKILLAfterGrace(t *testing.T) {
	p := startShell(t, "trap '' HUP; sleep 30")
	defer p.Close()
	time.Sleep(100 * time.Millisecond) // let the trap install before HUP
	start := time.Now()
	p.Kill()
	select {
	case <-p.done:
	case <-time.After(killGrace + 2*time.Second):
		t.Fatal("process ignoring SIGHUP was never killed")
	}
	if d := time.Since(start); d < killGrace {
		t.Fatalf("killed too early after %v, expected to wait out the grace period", d)
	}
}

// TestKillTwice checks that calling Kill more than once does not panic and
// does not block.
func TestKillTwice(t *testing.T) {
	p := startShell(t, "trap '' HUP; sleep 30")
	defer p.Close()
	time.Sleep(100 * time.Millisecond)
	p.Kill()
	p.Kill()
	<-p.done
}
