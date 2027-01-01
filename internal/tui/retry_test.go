package tui

import (
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestPasswordRetryShowsRefusal(t *testing.T) {
	setup(t, "lab")
	tm := start(t, Options{Tenant: "lab"})
	var pid int
	t.Cleanup(func() {
		_ = tm.Quit()
		tm.FinalModel(t, finalOpt()).(*model).shutdown()
		if pid > 1 {
			eventually(t, fmt.Sprintf("ssh and askpass group %d to exit", pid), func() bool {
				return syscall.Kill(-pid, 0) == syscall.ESRCH
			})
		}
	})

	waitFor(t, tm, "no hosts yet")
	tm.Type("/u@retry.example")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "u@retry.example's password")
	tm.Type("wrong")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitFor(t, tm, "the previous answer was refused, try again")

	data, err := os.ReadFile(filepath.Join(os.Getenv("HOME"), "retry.pid"))
	if err != nil {
		t.Fatal(err)
	}
	pid, err = strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 1 {
		t.Fatalf("invalid retry ssh pid %q", data)
	}
	if group, err := syscall.Getpgid(pid); err != nil || group != pid {
		t.Fatalf("retry ssh pid %d, process group %d: %v", pid, group, err)
	}
}
