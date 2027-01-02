package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/malkafen/sx/internal/app"
)

func misplacedPreview(args, ops []string) bool {
	if len(args) > len(ops) && args[len(args)-len(ops)-1] == "--" {
		return false
	}
	for _, op := range ops {
		name, _, _ := strings.Cut(op, "=")
		if name == "--dry-run" || name == "-dry-run" {
			return true
		}
	}
	return false
}

func (c copyCommand) prepare(ctx context.Context, tenant, host string) (*app.CopySession, error) {
	if c.dryRun {
		return app.PreviewCopy(tenant, c.preset, host)
	}
	return app.PrepareCopy(ctx, tenant, c.preset, host)
}

func (c copyCommand) preview(s *app.CopySession, remotes []copyRemote, stdout, stderr io.Writer) int {
	last := len(c.rest) - 1
	direction := copyDirection(remotes, last)
	if direction == "mixed" {
		return copyUsageError(stderr, "preview needs one copy direction")
	}
	if err := c.checkLocal(direction); err != nil {
		fmt.Fprintln(stderr, "sx:", err)
		return exitNotRun
	}
	_, err := fmt.Fprintf(stdout, "%s %s: %q -> %q\n", s.Label(), direction, c.rest[:last], c.rest[last])
	if err != nil {
		return 1
	}
	return 0
}

func (c copyCommand) checkLocal(direction string) error {
	last := len(c.rest) - 1
	if c.atomic && direction == "download" {
		_, err := downloadPath(remoteRe.FindStringSubmatch(c.rest[0])[2], c.rest[1])
		return err
	}
	if direction == "download" {
		return checkDownloadTarget(c.rest[last], last > 1)
	}
	for _, source := range c.rest[:last] {
		info, err := os.Stat(source)
		if err != nil {
			return err
		}
		if !info.Mode().IsRegular() && !(info.IsDir() && c.recursive) {
			return errors.New("expected a regular file or -r for a directory")
		}
	}
	return nil
}

func checkDownloadTarget(target string, multiple bool) error {
	info, err := os.Stat(target)
	if os.IsNotExist(err) && !multiple && !strings.HasSuffix(target, "/") && target != "" {
		info, err = os.Stat(filepath.Dir(target))
		multiple = true
	}
	if err != nil {
		return err
	}
	if !info.IsDir() && (multiple || !info.Mode().IsRegular()) {
		return errors.New("invalid local destination")
	}
	return nil
}

func copyDirection(remotes []copyRemote, last int) string {
	if remotes[0].i == last {
		return "upload"
	}
	if remotes[len(remotes)-1].i == last || len(remotes) != last {
		return "mixed"
	}
	return "download"
}
