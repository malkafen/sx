package app

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"time"

	"github.com/pkg/sftp"

	"github.com/malkafen/sx/internal/history"
	"github.com/malkafen/sx/internal/runner"
	"github.com/malkafen/sx/internal/transfer"
)

// TransferOptions supplies the credentials and diagnostics for a single SFTP session.
type TransferOptions struct {
	Passwords   map[string]string
	Interactive bool
	Stderr      io.Writer
}

// Transfer uses the system SSH client with the snapshot prepared by CopyBatch.
func (s *CopySession) Transfer(ctx context.Context, f transfer.File, r *transfer.Result, opts TransferOptions) (int, error) {
	r.Stage = "ssh"
	if ctx.Err() == context.Canceled {
		return 2, runner.ErrNotRun
	}
	if err := s.UsePasswordsContext(ctx, opts.Passwords); err != nil {
		return 2, err
	}
	defer s.clearCredentials()
	dest := append(slices.Clone(s.opts), "-o", "ClearAllForwardings=yes", "-T", "-s", "--", s.dest(), "sftp")
	args, _, _ := connectionArgs(ctx, s.base, dest)
	spec := s.commandSpec(execSpec{prog: SSHProg, args: append(args, dest...), interactive: opts.Interactive})
	start := time.Now()
	cmd := sftpCommand{file: f, result: r, stderr: opts.Stderr}
	code, err := cmd.run(ctx, spec)
	if !errors.Is(err, runner.ErrNotRun) {
		s.record(history.Record{Host: s.Host, Op: "scp", DurationMs: time.Since(start).Milliseconds(), Exit: code})
	}
	return code, err
}

type sftpCommand struct {
	file   transfer.File
	result *transfer.Result
	stderr io.Writer
}

func (c sftpCommand) run(ctx context.Context, spec runner.Spec) (int, error) {
	stdin, input, err := os.Pipe()
	if err != nil {
		return 2, err
	}
	defer input.Close()
	output, stdout, err := os.Pipe()
	if err != nil {
		stdin.Close()
		return 2, err
	}

	// Closing the child ends after Exec returns wakes the client on a lost
	// connection, including failures before ssh started reading its stdin.
	done := make(chan error, 1)
	go func() {
		defer output.Close()
		done <- c.exchange(ctx, output, input)
	}()
	code, runErr := runner.Exec(ctx, spec, stdin, stdout, c.stderr)
	stdin.Close()
	stdout.Close()
	copyErr := <-done
	if runErr != nil {
		return code, runErr
	}
	if code != 0 {
		return code, fmt.Errorf("ssh exited with status %d", code)
	}
	if copyErr != nil {
		return 1, copyErr
	}
	return 0, nil
}

func (c sftpCommand) exchange(ctx context.Context, rd io.Reader, wr io.WriteCloser) error {
	client, err := sftp.NewClientPipe(rd, wr)
	if err != nil {
		return err
	}
	err = c.file.Copy(ctx, client, c.result)
	closeErr := client.Close()
	if err != nil {
		return err
	}
	return closeErr
}
