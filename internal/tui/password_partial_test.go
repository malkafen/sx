package tui

import (
	"bytes"
	"os"
	"os/exec"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/config"
	"github.com/malkafen/sx/internal/paths"
	"github.com/malkafen/sx/internal/vault"
)

func TestPasswordInventoryFailure(t *testing.T) {
	for _, mode := range []string{"new vault", "existing vault", "replace password", "vault write fails"} {
		t.Run(mode, func(t *testing.T) {
			if os.Getenv("SX_TEST_PASSWORD_LIMIT") == "" {
				runPasswordLimit(t)
				return
			}
			setup(t, "lab")
			const master = "synthetic master"
			must := func(err error) {
				t.Helper()
				if err != nil {
					t.Fatal(err)
				}
			}
			h := config.Host{Name: "alpha", Host: "192.0.2.1", Note: strings.Repeat("n", 800)}
			must(app.AddHost("lab", h))
			if mode != "new vault" {
				must(app.CreateVault(master))
			}
			if mode == "replace password" {
				must(app.SetPassword("lab", master, h.Name, "first"))
				must(app.UpdateHost("lab", *hostsOf(t, "lab").Find(h.Name), h))
			}
			original, err := os.ReadFile(paths.HostsFile("lab"))
			must(err)
			m := New(Options{Tenant: "lab"}).(*model)
			t.Cleanup(m.shutdown)
			m.Update(tea.KeyPressMsg{Code: 'p', Mod: tea.ModCtrl})
			if mode != "new vault" {
				m.Update(m.ov.(*prompt).submit(m, master)())
				m.ov.update(m, tea.KeyPressMsg{Code: tea.KeyEnter})
			}
			cmd := m.ov.(*prompt).submit(m, "second")
			if mode == "new vault" {
				m.ov.(*prompt).submit(m, master)
				cmd = m.ov.(*prompt).submit(m, master)
			}
			var old unix.Rlimit
			must(unix.Getrlimit(unix.RLIMIT_FSIZE, &old))
			limit := old
			limit.Cur = 512
			if mode == "vault write fails" {
				limit.Cur = 1
			}
			must(unix.Setrlimit(unix.RLIMIT_FSIZE, &limit))
			func() {
				defer func() { must(unix.Setrlimit(unix.RLIMIT_FSIZE, &old)) }()
				m.Update(cmd())
			}()
			got, err := os.ReadFile(paths.HostsFile("lab"))
			must(err)
			if !bytes.Equal(got, original) {
				t.Error("inventory changed")
			}
			vault.Forget()
			pw, err := app.Passwords("lab", master, []string{"alpha"})
			must(err)
			if mode == "vault write fails" {
				if len(pw) != 0 || !strings.Contains(m.status, "password not stored") {
					t.Error("missing vault failure")
				}
				return
			}
			if m.master != master || !m.isErr {
				t.Error("expected remembered master and a persistent error")
			}
			if pw["alpha"] != "second" {
				t.Fatal("expected a committed password")
			}
			if !strings.Contains(m.status, "password stored") || !strings.Contains(m.status, "hosts.yaml") || strings.Contains(m.status, "not stored") {
				t.Errorf("missing partial success: %q", m.status)
			}
		})
	}
}

// An in-process file limit also applies to the Go test cache log.
func runPasswordLimit(t *testing.T) {
	t.Helper()
	cmd := exec.Command(os.Args[0], "-test.run=^"+strings.ReplaceAll(t.Name(), "/", "$/^")+"$", "-test.v")
	cmd.Env = append(os.Environ(), "SX_TEST_PASSWORD_LIMIT=1")
	out, err := cmd.CombinedOutput()
	if err != nil || !strings.Contains(string(out), "--- PASS: "+t.Name()+" (") {
		t.Fatalf("file limit test failed: %v\n%s", err, out)
	}
}
