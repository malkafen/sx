package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"syscall"

	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/runner"
	"github.com/malkafen/sx/internal/sshconfig"
)

// SCPProg is the scp binary; replaced in tests.
var SCPProg = "scp"

// CopySession holds a saved host and the inventory used to resolve it.
type CopySession struct {
	*Session
	hosts *config.HostsFile
}

// PrepareCopy resolves one saved host without starting scp or opening the vault.
func PrepareCopy(ctx context.Context, t, preset, host string) (*CopySession, error) {
	f, err := sshconfig.SyncTenant(ctx, t)
	if err != nil {
		return nil, err
	}
	return prepareCopy(t, preset, host, f)
}

// PreviewCopy resolves a saved host without refreshing aliases or invoking SSH.
func PreviewCopy(t, preset, host string) (*CopySession, error) {
	f, err := config.LoadHosts(t)
	if err != nil {
		return nil, err
	}
	return prepareCopy(t, preset, host, f)
}

func prepareCopy(t, preset, host string, f *config.HostsFile) (*CopySession, error) {
	r := Request{Tenant: t, Preset: preset, Target: host, SavedOnly: true}
	s, err := prepare(r, f, nil)
	if err != nil {
		return nil, err
	}
	return &CopySession{Session: s, hosts: f}, nil
}

// CheckCopyCount enforces host limits across the entire upload selection.
func (s *Session) CheckCopyCount(count int) error {
	for _, r := range s.rules {
		if r.MaxHosts > 0 && count > r.MaxHosts {
			return &PolicyError{s.Label(), r.Label(), fmt.Sprintf("max_hosts %d", r.MaxHosts)}
		}
	}
	return nil
}

// RemotePath is path on the session's host as an scp operand.
func (s *CopySession) RemotePath(path string) string { return s.dest() + ":" + path }

// CopyOptions selects the transfer, streams and terminal prompt policy.
// Upload and VerifySource require CheckRun in script mode in addition to CheckCopy.
type CopyOptions struct {
	Stdout, Stderr io.Writer
	Interactive    bool
	Upload         *Upload
	VerifySource   string
	PreserveTimes  bool
}

// Copy runs scp or a staged upload with one configuration for password prompts, probes and all operands.
func (s *CopySession) Copy(ctx context.Context, args []string, pw map[string]string, o CopyOptions) (int, error) {
	if ctx.Err() == context.Canceled {
		return 1, runner.ErrNotRun
	}
	if s.hosts != nil {
		path, remove, err := sshconfig.Snapshot(s.req.Tenant, s.hosts, s.aliases...)
		if err != nil {
			return 1, err
		}
		defer remove()
		s.base = []string{"-F", path}
	} else if len(s.base) == 0 {
		return 1, runner.ErrNotRun
	}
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
	return s.transfer(ctx, opts, args, pw, o)
}

func (s *CopySession) transfer(ctx context.Context, opts, args []string, pw map[string]string, o CopyOptions) (int, error) {
	if o.Upload != nil {
		defer s.clearCredentials()
		return s.upload(ctx, opts, o)
	}
	code, err := s.exec(ctx, execSpec{
		prog: SCPProg, op: "scp", args: append(opts, args...),
		stdout: o.Stdout, stderr: o.Stderr, interactive: o.Interactive,
	})
	if code == 0 && err == nil && o.VerifySource != "" {
		if err := s.UsePasswordsContext(ctx, pw); err != nil {
			return copyCheckError(ctx, err)
		}
		return s.verifyDownload(ctx, opts, args[len(args)-1], o)
	}
	if errors.Is(err, runner.ErrInterrupted) {
		return code, nil
	}
	return code, err
}

// Upload specifies a single atomic upload over a non-PTY SSH session.
type Upload struct {
	Source, Target                      string
	Preserve, Verify, NoClobber, Backup bool
	Progress                            io.Writer // optional byte counter, must discard the file contents
}

// ErrBackup means the previous file could not be saved.
var ErrBackup = errors.New("cannot save backup")

// ErrNoClobber means an exclusive create failed.
var ErrNoClobber = errors.New("cannot create destination exclusively")

// ErrCommitUnknown means the replacement may have happened before SSH failed.
var ErrCommitUnknown = errors.New("upload outcome unknown, check the destination before retrying")

func (s *CopySession) upload(ctx context.Context, opts []string, o CopyOptions) (int, error) {
	u := o.Upload
	f, err := os.OpenFile(u.Source, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return 1, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() {
		return 1, errors.New("expected a regular upload source")
	}
	var digest string
	if u.Verify {
		digest, err = fileDigest(ctx, f, info.Size())
		if err != nil {
			return copyCheckError(ctx, err)
		}
	}
	// A closed pipe also looks like EOF to the remote shell. Require a separate
	// line after exactly the advertised number of bytes before committing.
	commit := strings.NewReader("commit\n")
	source := &uploadSource{data: io.LimitedReader{R: f, N: info.Size()}}
	var data io.Reader = source
	if u.Progress != nil {
		data = io.TeeReader(data, u.Progress)
	}
	input := io.MultiReader(data, commit)
	var ack copyReply
	code, err := s.exec(ctx, execSpec{
		prog: SSHProg, op: "scp", args: append(opts, "-T", "--", s.dest(), u.command(info, digest)),
		stdin: input, stdout: &ack, stderr: io.Discard, interactive: o.Interactive,
	})
	if source.err != nil && ctx.Err() == nil {
		return 1, source.err
	}
	return ack.result(commit.Len() == 0, code, err, o.Stderr)
}

type copyReply struct {
	buf [128]byte
	n   int
}

func (a *copyReply) Write(p []byte) (int, error) {
	a.n += copy(a.buf[a.n:], p)
	return len(p), nil
}

func (a copyReply) confirmed(code int, err error) bool {
	return string(a.buf[:a.n]) == "committed\n" && err == nil && code == 0
}

func (a copyReply) result(sent bool, code int, err error, stderr io.Writer) (int, error) {
	if sent && a.confirmed(code, err) {
		return 0, nil
	}
	if sent && (code == 0 || code == 255 || err != nil) {
		if err != nil {
			fmt.Fprintln(stderr, "sx:", ErrCommitUnknown)
		}
		return code, errors.Join(ErrCommitUnknown, err)
	}
	if err != nil {
		return code, err
	}
	return uploadFailure(code, stderr)
}

func uploadFailure(code int, stderr io.Writer) (int, error) {
	if code == 44 {
		return 1, ErrBackup
	}
	if code == 43 {
		return 1, ErrNoClobber
	}
	if code == 42 {
		return 1, ErrVerification
	}
	fmt.Fprintln(stderr, "sx: atomic upload failed")
	return 1, nil
}

func quoteArg(v string) string {
	return "'" + strings.ReplaceAll(v, "'", "'\\''") + "'"
}

func (u Upload) command(info os.FileInfo, digest string) string {
	mode, timestamp := "600", ""
	if u.Preserve {
		mode = fmt.Sprintf("%o", info.Mode().Perm())
		timestamp = fmt.Sprintf("@%d", info.ModTime().Unix())
	}
	return fmt.Sprintf("sh -c %s sx %s %s %d %s %s %s %t %t", quoteArg(uploadScript), quoteArg(u.Target),
		quoteArg(filepath.Base(u.Source)), info.Size(), mode, quoteArg(timestamp), quoteArg(digest), u.NoClobber, u.Backup)
}

const uploadScript = `set -eu
dst=${1:-.}
if [ -d "$dst" ]; then dst="$dst/$2"; fi
[ ! -L "$dst" ] && { [ ! -e "$dst" ] || [ -f "$dst" ]; } || exit 1
case "$dst" in */*) parent=${dst%/*} ;; *) parent=. ;; esac
dir=$(mktemp -d -- "$parent/.sx-XXXXXXXXXX")
tmp=$dir/data
trap 'rm -f -- "$tmp" "$dir/old" && rmdir -- "$dir" || exit 1' EXIT
trap 'exit 1' HUP INT TERM
head -c "$3" > "$tmp"
IFS= read -r commit
[ "$commit" = commit ] || exit 1
[ "$(wc -c < "$tmp")" -eq "$3" ] || exit 1
if [ -n "$6" ]; then
    sum=$(sha256sum < "$tmp") || exit 42
    [ "$sum" = "$6  -" ] || exit 42
fi
if [ -n "$5" ]; then touch -d "$5" -- "$tmp"; fi
sync -- "$tmp"
chmod "$4" -- "$tmp"
exclusive=$7
if [ "$8" = true ]; then
    if [ -e "$dst" ]; then
        cp -P -- "$dst" "$dir/old" && [ ! -L "$dir/old" ] && [ -f "$dir/old" ] &&
            chmod 600 -- "$dir/old" && sync -- "$dir/old" &&
            ln -T -- "$dir/old" "$dst.bak" || exit 44
    else
        exclusive=true
    fi
fi
if [ "$exclusive" = true ]; then
    ln -T -- "$tmp" "$dst" || exit 43
else
    mv --no-copy -fT -- "$tmp" "$dst"
fi
echo committed
`
