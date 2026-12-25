package app

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/malkafen/sx/internal/fsutil"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/sysstat"
)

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
