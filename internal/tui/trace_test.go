package tui

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/creack/pty"
)

type exitOnStart struct{}

func (exitOnStart) Init() tea.Cmd                         { return tea.Quit }
func (m exitOnStart) Update(tea.Msg) (tea.Model, tea.Cmd) { return m, nil }
func (exitOnStart) View() tea.View                        { return tea.NewView("ready") }

func TestNoInputTrace(t *testing.T) {
	if os.Getenv("SX_TEST_TRACE") == "1" {
		t.Setenv("TMUX", "fixture")
		p := newProgram(exitOnStart{}, &pasteReader{File: os.Stdin}, &terminalOutput{File: os.Stdout})
		if _, err := p.Run(); err != nil {
			t.Fatal(err)
		}
		return
	}
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	file := filepath.Join(t.TempDir(), "trace")
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestNoInputTrace$")
	bin := t.TempDir()
	if err := os.WriteFile(filepath.Join(bin, "tmux"), []byte("#!/bin/sh\n: > \"$PATH/invoked\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cmd.Env = append(os.Environ(), "SX_TEST_TRACE=1", "TEA_TRACE="+file, "PATH="+bin, "TTY_FORCE=1", "TERM=tmux-256color", "COLORTERM=")
	cmd.Stdin, cmd.Stdout = tty, tty
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(bin, "invoked")); !os.IsNotExist(err) {
		t.Fatal("renderer ran tmux")
	}
	if _, err := os.Stat(file); !os.IsNotExist(err) {
		t.Fatal("terminal input tracing enabled")
	}
}
