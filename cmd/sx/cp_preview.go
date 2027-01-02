package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/malkafen/sx/internal/app"
)

func (c copyCommand) stagedCopy() bool {
	return c.verify || c.noClobber || c.backup || c.progress
}

func (c copyCommand) safetyFlags(args []string) string {
	if c.backup && c.noClobber {
		return "choose --backup or --no-clobber"
	}
	flags := map[string]bool{
		"backup": c.backup, "dry-run": c.dryRun, "atomic": c.atomic, "json": c.asJSON,
		"verify": c.verify, "no-clobber": c.noClobber, "progress": c.progress,
	}
	return c.checkFlagPositions(args, flags)
}

func (c copyCommand) checkFlagPositions(args []string, flags map[string]bool) string {
	prefix := args[:len(args)-len(c.rest)]
	for _, arg := range prefix {
		name, enabled := copyFlagValue(arg)
		if active, ok := flags[name]; ok && enabled && !active {
			return "use option=value for a literal flag name"
		}
	}
	if len(prefix) > 0 && prefix[len(prefix)-1] == "--" {
		return ""
	}
	return c.checkPathNames(flags)
}

func (c copyCommand) checkPathNames(flags map[string]bool) string {
	for _, arg := range c.rest {
		name, _ := copyFlagValue(arg)
		if _, ok := flags[name]; ok || c.sel.Active() && strings.HasPrefix(arg, "-") {
			return "copy options go before the paths"
		}
	}
	return ""
}

func copyFlagValue(arg string) (string, bool) {
	if !strings.HasPrefix(arg, "-") {
		return "", false
	}
	name, value, inline := strings.Cut(strings.TrimLeft(arg, "-"), "=")
	enabled, _ := strconv.ParseBool(value)
	return name, !inline || enabled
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
		if c.result != nil {
			c.result.classifyStage(err)
		}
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
		_, err := c.downloadPath(remoteRe.FindStringSubmatch(c.rest[0])[2], c.rest[1])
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

func previewBackup(target string) error {
	_, err := os.Lstat(target + ".bak")
	if os.IsNotExist(err) {
		return nil
	}
	if err == nil {
		err = os.ErrExist
	}
	return fmt.Errorf("%w: %w", app.ErrBackup, err)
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
