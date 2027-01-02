package app

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/malkafen/sx/internal/runner"
)

// ErrVerification means the source and staged file could not be confirmed equal.
var ErrVerification = errors.New("SHA-256 verification failed")

func copyCheckError(ctx context.Context, err error) (int, error) {
	switch ctx.Err() {
	case context.DeadlineExceeded:
		return runner.ExitTimeout, runner.ErrTimeout
	case context.Canceled:
		return 1, runner.ErrInterrupted
	}
	return 1, err
}

func fileDigest(ctx context.Context, file *os.File, size int64) (string, error) {
	h := sha256.New()
	input := io.NewSectionReader(file, 0, size)
	for size > 0 {
		if err := ctx.Err(); err != nil {
			return "", err
		}
		n, err := io.CopyN(h, input, min(size, 1<<20))
		if err != nil {
			return "", err
		}
		size -= n
	}
	return fmt.Sprintf("%x", h.Sum(nil)), nil
}

func (s *CopySession) verifyDownload(ctx context.Context, opts []string, path string, o CopyOptions) (int, error) {
	defer s.clearCredentials()
	f, err := os.Open(path)
	if err != nil {
		return 1, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return 1, err
	}
	digest, err := fileDigest(ctx, f, info.Size())
	if err != nil {
		return copyCheckError(ctx, err)
	}
	var reply copyReply
	code, err := s.exec(ctx, execSpec{
		prog: SSHProg, op: "scp", args: append(opts, "-T", "--", s.dest(), "sha256sum < "+quoteArg(o.VerifySource)),
		stdout: &reply, stderr: io.Discard, interactive: o.Interactive,
	})
	if err != nil {
		return code, err
	}
	if code != 0 || string(reply.buf[:reply.n]) != digest+"  -\n" {
		return 1, ErrVerification
	}
	return 0, nil
}
