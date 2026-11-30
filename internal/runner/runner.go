// Package runner launches ssh for sx hosts.
package runner

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"io"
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

// Spec describes one ssh invocation.
type Spec struct {
	Prog  string // ssh
	Args  []string
	Creds []askpass.Cred
	// Terminal streams; nil means os.Stdin/os.Stdout/os.Stderr.
	Stdin          io.Reader
	Stdout, Stderr io.Writer
}

// Interactive runs with the terminal attached and returns the exit code and
// how many password prompts were answered from stored passwords.
func Interactive(s Spec) (code, answered int, err error) {
	cmd := exec.Command(s.Prog, s.Args...)
	cmd.Env = os.Environ()
	if len(s.Creds) > 0 {
		self, err := os.Executable()
		if err != nil {
			return 1, 0, err
		}
		srv, err := askpass.Start(s.Creds)
		if err != nil {
			return 1, 0, err
		}
		defer func() { answered = srv.Answered(); srv.Close() }()
		cmd.Env = append(cmd.Env, srv.Env(self)...)
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = s.Stdin, s.Stdout, s.Stderr
	if cmd.Stdin == nil {
		cmd.Stdin = os.Stdin
	}
	if cmd.Stdout == nil {
		cmd.Stdout = os.Stdout
	}
	if cmd.Stderr == nil {
		cmd.Stderr = os.Stderr
	}
	// Signals: the TUI ignores them while the terminal is handed to ssh.
	code, err = exitCode(cmd.Run())
	return code, answered, err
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

// SSHVersion returns `ssh -V` output.
func SSHVersion() (string, error) {
	out, err := exec.Command("ssh", "-V").CombinedOutput()
	return strings.TrimSpace(string(out)), err
}
