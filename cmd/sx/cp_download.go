package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/runner"
)

type copyJob struct {
	copyCommand
	session   *app.CopySession
	remotes   []copyRemote
	passwords map[string]string
	options   app.CopyOptions
}

func (c copyCommand) validateFile(remotes []copyRemote) string {
	if !c.atomic {
		return ""
	}
	if c.recursive || len(c.rest) != 2 || len(remotes) != 1 {
		return "--atomic needs one file and one remote path"
	}
	if (c.verify || remotes[0].i == 1) && strings.HasPrefix(remotes[0].path, "~") {
		return "use a relative or absolute path"
	}
	if remotes[0].i == 1 {
		return ""
	}
	return validateDownload(remotes[0].path)
}

func validateDownload(source string) string {
	if source == "" || strings.HasSuffix(source, "/") || strings.ContainsAny(source, "*?[\\") {
		return "--atomic needs a literal file name"
	}
	return ""
}

func (j copyJob) copy(ctx context.Context) (int, error) {
	if !j.atomic {
		return j.scp(ctx, j.rest)
	}
	if j.remotes[0].i == 1 {
		j.options.Upload = &app.Upload{
			Source: j.rest[0], Target: j.remotes[0].path,
			Preserve: j.preserve, Verify: j.verify, NoClobber: j.noClobber,
		}
		return j.session.Copy(ctx, nil, j.passwords, j.options)
	}
	if j.verify {
		j.options.VerifySource = j.remotes[0].path
	}
	return j.download(ctx)
}

func (j copyJob) scp(ctx context.Context, paths []string) (int, error) {
	args := j.scpArgs(j.session, paths, j.remotes)
	return j.session.Copy(ctx, args, j.passwords, j.options)
}

func (c copyCommand) downloadPath(source, target string) (string, error) {
	if err := checkDownloadTarget(target, false); err != nil {
		return "", err
	}
	if info, err := os.Stat(target); err == nil && info.IsDir() {
		target += "/" + filepath.Base(source)
	}
	info, err := os.Lstat(target)
	if os.IsNotExist(err) {
		return target, nil
	}
	if err != nil {
		return "", err
	}
	if c.noClobber {
		return "", app.ErrNoClobber
	}
	if !info.Mode().IsRegular() {
		return "", errors.New("expected a regular destination file")
	}
	return target, nil
}

func (j copyJob) download(ctx context.Context) (code int, err error) {
	target, err := j.downloadPath(j.remotes[0].path, j.rest[1])
	if err != nil {
		return 1, err
	}
	parent, _ := filepath.Split(target)
	if parent == "" {
		parent = "."
	}
	dir, err := os.MkdirTemp(parent, ".sx-")
	if err != nil {
		return 1, err
	}
	file := dir + "/data"
	defer func() {
		if e := os.Remove(file); e != nil && !os.IsNotExist(e) {
			err = errors.Join(err, fmt.Errorf("remove temporary file: %w", e))
		}
		if e := os.Remove(dir); e != nil {
			err = errors.Join(err, e)
		}
	}()
	code, err = j.scp(ctx, []string{j.rest[0], file})
	if code != 0 || err != nil {
		return code, err
	}
	if err = syncDownload(file, j.preserve); err != nil {
		return 1, err
	}
	switch ctx.Err() {
	case context.DeadlineExceeded:
		return runner.ExitTimeout, runner.ErrTimeout
	case context.Canceled:
		return 1, runner.ErrInterrupted
	}
	return 0, j.publish(file, target)
}

func (j copyJob) publish(file, target string) error {
	if !j.noClobber {
		return os.Rename(file, target)
	}
	if err := os.Link(file, target); err != nil {
		return fmt.Errorf("%w: %w", app.ErrNoClobber, err)
	}
	return nil
}

func syncDownload(path string, preserve bool) error {
	if !preserve {
		if err := os.Chmod(path, 0600); err != nil {
			return err
		}
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}
