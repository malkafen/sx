// Package runner launches ssh for sx hosts.
package runner

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"syscall"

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
		for j := 1; j < len(a); j++ {
			if strings.IndexByte(sshArgOpts, a[j]) >= 0 {
				if j == len(a)-1 && i < len(args) {
					opts = append(opts, args[i])
					i++
				}
				break
			}
		}
	}
	return opts, args[i:]
}

// BaseArgs selects the config: ~/.ssh/config if it includes sx's file,
// otherwise the generated file directly via -F.
func BaseArgs() ([]string, error) {
	if _, err := os.Stat(paths.GeneratedSSHConfig()); err != nil {
		if err := sshconfig.Regenerate(); err != nil {
			return nil, err
		}
	}
	if sshconfig.HasInclude() {
		return nil, nil
	}
	return []string{"-F", paths.GeneratedSSHConfig()}, nil
}

// Effective returns user and hostname ssh will use for alias (ssh -G).
func Effective(base []string, alias string) (user, host string, err error) {
	args := append(append([]string{}, base...), "-G", alias)
	out, err := exec.Command("ssh", args...).Output()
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

// Creds builds askpass credentials for password hosts in chain.
func Creds(base []string, tenant string, chain []*config.Host, passwords map[string]string) ([]askpass.Cred, error) {
	var out []askpass.Cred
	for _, h := range chain {
		pw, ok := passwords[h.Name]
		if !ok || !h.IsPassword() {
			continue
		}
		u, hn, err := Effective(base, config.Alias(tenant, h.Name))
		if err != nil {
			return nil, err
		}
		out = append(out, askpass.Cred{User: u, HostName: hn, Password: pw})
	}
	return out, nil
}

func exitCode(err error) (int, error) {
	if err == nil {
		return 0, nil
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		if st, ok := ee.Sys().(syscall.WaitStatus); ok && st.Signaled() {
			return 128 + int(st.Signal()), nil
		}
		return ee.ExitCode(), nil
	}
	return 1, err
}

// MuxActive reports whether ssh with args (options, "--", destination) would
// reuse a running ControlMaster connection, which logs no authentication.
func MuxActive(prog string, args []string) bool {
	out, err := exec.Command(prog, append([]string{"-G"}, args...)...).Output()
	if err != nil {
		return false
	}
	sc := bufio.NewScanner(bytes.NewReader(out))
	for sc.Scan() {
		k, v, _ := strings.Cut(sc.Text(), " ")
		if k == "controlpath" && v != "" && v != "none" {
			st, err := os.Stat(paths.Expand(v))
			return err == nil && st.Mode()&os.ModeSocket != 0
		}
	}
	return false
}

// SSHVersion returns `ssh -V` output.
func SSHVersion() (string, error) {
	out, err := exec.Command("ssh", "-V").CombinedOutput()
	return strings.TrimSpace(string(out)), err
}
