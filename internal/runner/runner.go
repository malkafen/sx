// Package runner launches ssh for sx hosts.
package runner

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"syscall"

	"golang.org/x/term"

	"github.com/malkafen/sx/internal/askpass"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/sshconfig"
)

// sshArgOpts are ssh options that take an argument (from ssh(1) getopt string).
const sshArgOpts = "BbcDEeFIiJLlmOoPpRSWw"

// SplitSSHArgs splits extra args into leading ssh options and the remote command.
func SplitSSHArgs(args []string) (opts, command []string) {
	i := 0
	for i < len(args) {
		a := args[i]
		if a == "--" {
			i++
			break
		}
		if len(a) < 2 || a[0] != '-' {
			break
		}
		opts = append(opts, a)
		i++
		if TakesArg(a) && i < len(args) {
			opts = append(opts, args[i])
			i++
		}
	}
	return opts, args[i:]
}

// TakesArg reports whether the ssh option word a (such as -p or -vJ) needs
// the next word as its value.
func TakesArg(a string) bool {
	j := ArgOption(a)
	return j > 0 && j == len(a)-1
}

// ArgOption returns the index of the option taking a value in a short
// option word, or zero if none does. In -vp2222 the index is 2.
func ArgOption(a string) int {
	for j := 1; j < len(a); j++ {
		if strings.IndexByte(sshArgOpts, a[j]) >= 0 {
			return j
		}
	}
	return 0
}

// BaseArgs selects the config: ~/.ssh/config if it includes sx's file,
// otherwise the generated file directly via -F.
func BaseArgs(ctx context.Context, aliases ...string) ([]string, error) {
	if err := sshconfig.SyncContext(ctx); err != nil {
		if !errors.Is(err, sshconfig.ErrBrokenTenants) {
			return nil, err
		}
	}
	if sshconfig.HasInclude(aliases...) {
		return nil, nil
	}
	return []string{"-F", paths.GeneratedSSHConfig()}, nil
}

// ExplicitArgs replaces base when one of the literal addresses would match a
// short alias or a jump needs key authentication for an overridden login. Call remove after ssh exits:
// its ProxyJump child reads the configuration too.
func ExplicitArgs(ctx context.Context, base, addresses []string, keyHops ...string) (args []string, remove func(), err error) {
	if len(addresses) == 0 && len(keyHops) == 0 {
		return base, func() {}, nil
	}
	makeConfig := sshconfig.ExplicitConfig
	if len(base) == 0 {
		makeConfig = sshconfig.ExplicitUserConfig
	}
	path, remove, err := makeConfig(ctx, addresses, keyHops...)
	if err != nil || path == "" {
		return base, func() {}, err
	}
	return []string{"-F", path}, remove, nil
}

// Match exec can read /dev/tty, so follow the same job-control rules as Exec.
// Keep the group leader waitable until no cancellation can signal its group.
func probeOutput(ctx context.Context, prog string, args []string) ([]byte, error) {
	cmd := exec.CommandContext(ctx, prog, args...)
	if ctx.Done() == nil {
		return cmd.Output()
	}
	killGroup := !term.IsTerminal(int(os.Stdin.Fd()))
	if killGroup {
		cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	}
	cmd.WaitDelay = timeoutGrace
	var mu sync.Mutex
	var reaping bool
	cmd.Cancel = func() error {
		mu.Lock()
		defer mu.Unlock()
		if reaping {
			return cmd.Process.Kill()
		}
		if killGroup {
			return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		}
		if cleanup := terminalCleanup(cmd.Process.Pid); cleanup != nil {
			defer cleanup()
		}
		return cmd.Process.Kill()
	}
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	waitErr := waitForExit(cmd.Process.Pid)
	mu.Lock()
	reaping = true
	if killGroup && waitErr == nil && ctx.Err() != nil {
		_ = syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
	}
	mu.Unlock()
	err := cmd.Wait()
	return out.Bytes(), err
}

// Effective returns user and hostname ssh will use for alias (ssh -G).
func Effective(base []string, alias string) (user, host string, err error) {
	return effective(context.Background(), base, alias)
}

func effective(ctx context.Context, base []string, alias string) (user, host string, err error) {
	args := append(append([]string{}, base...), "-G", alias)
	out, err := probeOutput(ctx, "ssh", args)
	if err != nil {
		return "", "", fmt.Errorf("ssh -G %s: %w", alias, err)
	}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), " ")
		switch k {
		case "user":
			user = v
		case "hostname":
			host = v
		}
	}
	return user, host, nil
}

// Creds returns password credentials in login order, from the first jump to the target.
func Creds(ctx context.Context, base []string, tenant string, chain []*config.Host, passwords map[string]string) ([]askpass.Cred, error) {
	var out []askpass.Cred
	for _, h := range chain {
		pw, ok := passwords[h.Name]
		if !ok || !h.IsPassword() {
			continue
		}
		u, hn, err := effective(ctx, base, config.Alias(tenant, h.Name))
		if err != nil {
			return nil, err
		}
		out = append(out, askpass.Cred{User: u, HostName: hn, Password: pw})
	}
	slices.Reverse(out)
	return out, nil
}

// DefaultConnectTimeout is added to a connection's ssh command line when
// ssh -G reports no ConnectTimeout is otherwise in effect, so an unreachable
// host fails quickly instead of waiting for the OS TCP timeout.
const DefaultConnectTimeout = 15

// DefaultServerAliveInterval is added to the ssh or scp command line
// when ssh -G reports no ServerAliveInterval, so a host that drops off the
// network ends the session after ServerAliveCountMax (3 by default) missed
// replies instead of after the OS TCP timeout.
const DefaultServerAliveInterval = 10

// GInfo is the parts of `ssh -G`'s effective configuration sx needs before
// starting a connection.
type GInfo struct {
	MuxActive      bool   // a live ControlMaster socket would be reused (no auth is logged)
	ConnectTimeout bool   // a ConnectTimeout is already in effect
	ServerAlive    bool   // a ServerAliveInterval is already in effect
	ControlPath    string // the ControlPath set in the ssh configuration, "" for none
}

// ProbeG runs ssh -G once for args (options, "--", destination) and reports
// what sx needs to know before starting it. ok is false if ssh -G failed
// (e.g. a very old ssh); callers must then add nothing and assume no live
// ControlMaster.
func ProbeG(ctx context.Context, prog string, args []string) (info GInfo, ok bool) {
	out, err := probeOutput(ctx, prog, append([]string{"-G"}, args...))
	if err != nil {
		return GInfo{}, false
	}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), " ")
		switch k {
		case "controlpath":
			if v != "" && v != "none" {
				info.ControlPath = paths.Expand(v)
				if st, err := os.Stat(paths.Expand(v)); err == nil {
					info.MuxActive = st.Mode()&os.ModeSocket != 0
				}
			}
		case "connecttimeout":
			info.ConnectTimeout = v != "none"
		case "serveraliveinterval":
			info.ServerAlive = v != "0"
		}
	}
	return info, true
}

func exitCode(err error) (code int, signaled bool, failure error) {
	if err == nil {
		return 0, false, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if st, ok := ee.Sys().(syscall.WaitStatus); ok && st.Signaled() {
			return 128 + int(st.Signal()), true, nil
		}
		return ee.ExitCode(), false, nil
	}
	return 1, false, err
}

// SSHVersion returns `ssh -V` output.
func SSHVersion() (string, error) {
	out, err := exec.Command("ssh", "-V").CombinedOutput()
	return strings.TrimSpace(string(out)), err
}
