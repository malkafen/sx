package runner

import (
	"context"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/malkafen/sx/internal/paths"
)

func execRuntime(t *testing.T) {
	t.Helper()
	// A long socket path makes askpass fall back outside the runtime directory.
	t.Setenv("TMPDIR", "/tmp")
	t.Setenv("XDG_RUNTIME_DIR", t.TempDir())
}

func TestExecBeforeStart(t *testing.T) {
	execRuntime(t)
	expired, stop := context.WithDeadline(t.Context(), time.Time{})
	defer stop()
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, tc := range []struct {
		ctx  context.Context
		code int
		err  error
	}{
		{expired, ExitTimeout, ErrTimeout},
		{canceled, 1, ErrNotRun},
	} {
		code, err := Exec(tc.ctx, Spec{Prog: "sh", Args: []string{"-c", "exit 0"}}, nil, nil, nil)
		if code != tc.code || err != tc.err {
			t.Errorf("%v: exit %d, %v", tc.ctx.Err(), code, err)
		}
	}
	if _, err := os.Stat(paths.RuntimeDir()); !os.IsNotExist(err) {
		t.Fatalf("unexpected askpass setup: %v", err)
	}
}

func TestExecStartFailure(t *testing.T) {
	execRuntime(t)
	s := Spec{Prog: filepath.Join(paths.RuntimeDir(), "missing")}
	code, err := Exec(t.Context(), s, nil, io.Discard, nil)
	if code != 1 || !os.IsNotExist(err) {
		t.Fatalf("start failure: exit %d, %v", code, err)
	}
	if entries, err := os.ReadDir(paths.RuntimeDir()); err != nil || len(entries) != 0 {
		t.Fatalf("after start failure: %v, %v", entries, err)
	}
}

type failedOutput struct{ err error }

func (w failedOutput) Write([]byte) (int, error) { return 0, w.err }

func TestExecOutputErrors(t *testing.T) {
	execRuntime(t)
	for _, tc := range []struct {
		script string
		code   int
		err    error
	}{
		{"echo err >&2", 1, io.ErrShortWrite},
		{"echo err >&2; echo out", 1, io.ErrClosedPipe},
		{"echo out; exit 3", 3, nil},
		{"echo out; exit 255", 255, nil},
	} {
		s := Spec{Prog: "sh", Args: []string{"-c", tc.script}}
		code, err := Exec(t.Context(), s, nil, failedOutput{io.ErrClosedPipe}, failedOutput{io.ErrShortWrite})
		if code != tc.code || err != tc.err {
			t.Errorf("%q: exit %d, %v, want %d, %v", tc.script, code, err, tc.code, tc.err)
		}
	}
}

type cancelOnWrite struct {
	cancel context.CancelFunc
	err    error
}

func (w cancelOnWrite) Write(p []byte) (int, error) {
	w.cancel()
	if w.err != nil {
		return 0, w.err
	}
	return len(p), nil
}

func TestExecSuccessAfterSignal(t *testing.T) {
	execRuntime(t)
	const script = "trap 'exit 0' TERM; echo ready; while :; do sleep 0.05; done"
	s := Spec{Prog: "sh", Args: []string{"-c", script}}
	for _, tc := range []struct {
		code int
		err  error
	}{
		{0, nil},
		{1, io.ErrClosedPipe},
	} {
		ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
		code, err := Exec(ctx, s, nil, cancelOnWrite{cancel, tc.err}, nil)
		cause := ctx.Err()
		cancel()
		if code != tc.code || err != tc.err || cause != context.Canceled {
			t.Errorf("write error %v: exit %d, %v, context %v", tc.err, code, err, cause)
		}
	}
}
