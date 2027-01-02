// Package transfer copies one regular file over an existing SFTP connection.
package transfer

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"time"

	"github.com/pkg/sftp"
)

// File specifies literal paths on either side of the connection.
// Progress receives the number of bytes written and the original source size.
type File struct {
	Source, Target                              string
	Upload, Preserve, Verify, NoClobber, Backup bool
	Progress                                    func(int64, int64) error
}

// Result records completed steps, including a possible backup before a failed rename.
type Result struct {
	Target    string `json:"target"`
	Bytes     int64  `json:"bytes"`
	Verified  bool   `json:"verified"`
	SHA256    string `json:"sha256,omitempty"`
	Backup    string `json:"backup,omitempty"`
	Temporary string `json:"temporary,omitempty"`
	Committed bool   `json:"committed"`
	Stage     string `json:"stage,omitempty"`
}

type copyJob struct {
	File
	result      *Result
	src, dst    filesystem
	source, old os.FileInfo
	atime       time.Time
}

// Copy stages data next to the target. No operation truncates the live file.
func (f File) Copy(ctx context.Context, remote *sftp.Client, r *Result) error {
	*r = Result{Target: f.Target}
	j := copyJob{File: f, result: r}
	if f.Upload {
		j.dst.remote = remote
	} else {
		j.src.remote = remote
	}
	r.Stage = "source"
	src, err := j.src.regular(f.Source)
	if err != nil {
		return err
	}
	j.source = src
	r.Stage = "destination"
	r.Target, j.old, err = j.dst.destination(f.Target, f.Source)
	if err != nil {
		return err
	}
	if err := j.checkDestination(); err != nil {
		return err
	}
	r.Stage = "transfer"
	return j.stage(ctx)
}

func (j *copyJob) checkDestination() error {
	if j.NoClobber && j.old != nil {
		return os.ErrExist
	}
	if (j.NoClobber || j.Backup) && !j.dst.supports("hardlink") {
		return errors.New("SFTP server lacks hardlink support")
	}
	if !j.exclusive() && !j.dst.supports("posix-rename") {
		return errors.New("SFTP server lacks posix-rename support")
	}
	return nil
}

func (j *copyJob) exclusive() bool {
	return j.NoClobber || j.Backup && j.old == nil
}

func (j *copyJob) stage(ctx context.Context) (err error) {
	r := j.result
	dir, _ := path.Split(r.Target)
	name := dir + ".sx-" + rand.Text()
	out, err := j.dst.open(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL)
	if err != nil {
		return err
	}
	r.Temporary = name
	defer func() {
		if r.Temporary != "" {
			if cleanup := j.dst.remove(name); cleanup == nil {
				r.Temporary = ""
			} else if err == nil {
				r.Stage, err = "cleanup", cleanup
			}
		}
	}()
	err = j.write(ctx, out)
	closeErr := out.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if j.Verify {
		r.Stage = "verify"
		if err := j.verify(); err != nil {
			return err
		}
	}
	r.Stage = "metadata"
	if err := j.metadata(); err != nil {
		return err
	}
	return j.commit(ctx)
}

func (j *copyJob) write(ctx context.Context, out file) error {
	// SFTP OPEN can create a world-readable file under the server's umask.
	if err := out.Chmod(0o600); err != nil {
		return err
	}
	in, err := j.src.open(j.Source, os.O_RDONLY)
	if err != nil {
		return err
	}
	defer in.Close()
	if j.Preserve {
		j.atime, err = accessTime(in)
		if err != nil {
			return err
		}
	}
	sum := sha256.New()
	var dst io.Writer = out
	if j.Verify {
		dst = io.MultiWriter(out, sum)
	}
	w := &writer{job: j, ctx: ctx, dst: dst}
	if _, err := io.Copy(w, in); err != nil {
		return err
	}
	if err := j.checkSource(in); err != nil {
		return err
	}
	if j.Verify {
		j.result.SHA256 = fmt.Sprintf("%x", sum.Sum(nil))
	}
	return j.dst.sync(out)
}

func (j *copyJob) checkSource(in file) error {
	info, err := in.Stat()
	if err != nil {
		return err
	}
	if j.result.Bytes != j.source.Size() || info.Size() != j.source.Size() || !info.ModTime().Equal(j.source.ModTime()) {
		return errors.New("source changed during transfer")
	}
	if j.Progress != nil && j.result.Bytes == 0 {
		return j.Progress(0, 0)
	}
	return nil
}

type writer struct {
	job  *copyJob
	ctx  context.Context
	dst  io.Writer
	last time.Time
}

func (w *writer) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	n, err := w.dst.Write(p)
	j := w.job
	j.result.Bytes += int64(n)
	if err == nil && j.Progress != nil && (time.Since(w.last) >= time.Second || j.result.Bytes == j.source.Size()) {
		w.last = time.Now()
		err = j.Progress(j.result.Bytes, j.source.Size())
	}
	return n, err
}

func (j *copyJob) verify() error {
	in, err := j.dst.open(j.result.Temporary, os.O_RDONLY)
	if err != nil {
		return err
	}
	sum := sha256.New()
	n, err := io.Copy(sum, in)
	closeErr := in.Close()
	if err != nil {
		return err
	}
	if closeErr != nil {
		return closeErr
	}
	if n != j.result.Bytes || fmt.Sprintf("%x", sum.Sum(nil)) != j.result.SHA256 {
		return errors.New("SHA-256 mismatch")
	}
	j.result.Verified = true
	return nil
}

func (j *copyJob) metadata() error {
	name := j.result.Temporary
	mode := os.FileMode(0o600)
	if j.old != nil {
		if err := j.dst.owner(name, j.old); err != nil {
			return err
		}
		mode = j.old.Mode().Perm()
	}
	if j.Preserve {
		if err := j.dst.times(name, j.atime, j.source.ModTime()); err != nil {
			return err
		}
		mode = j.source.Mode().Perm()
	}
	return j.dst.chmod(name, mode)
}

func (j *copyJob) commit(ctx context.Context) error {
	r := j.result
	if err := ctx.Err(); err != nil {
		return err
	}
	if j.Backup && j.old != nil {
		if err := j.backup(ctx); err != nil {
			return err
		}
	}
	r.Stage = "commit"
	if j.exclusive() {
		// A check followed by rename would overwrite a concurrent creator.
		if err := j.dst.link(r.Temporary, r.Target); err != nil {
			return err
		}
	} else {
		if err := j.dst.replace(r.Temporary, r.Target); err != nil {
			return err
		}
		r.Temporary = ""
	}
	r.Committed, r.Stage = true, ""
	return nil
}

func (j *copyJob) backup(ctx context.Context) error {
	r := j.result
	r.Stage = "backup"
	backup := r.Target + ".bak." + rand.Text()
	if err := j.dst.link(r.Target, backup); err != nil {
		return err
	}
	r.Backup = backup
	return ctx.Err()
}
