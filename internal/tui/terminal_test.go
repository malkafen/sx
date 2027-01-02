package tui

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"
	"golang.org/x/sys/unix"

	"github.com/malkafen/sx/internal/app"
	"github.com/malkafen/sx/internal/resurrect"
	"github.com/malkafen/sx/internal/server"
)

func TestTerminalModeFragments(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := &terminalOutput{File: f}
	start := ansi.SetModeAltScreenSaveCursor
	content := "a" + ansi.SetCursorStyle(3) + "界" + ansi.ShowCursor +
		ansi.ResetModeAutoWrap + "!" + ansi.SetModeAutoWrap
	wire := start + ansi.SetModifyOtherKeys2 + ansi.PushKittyKeyboard(1) +
		ansi.RequestKittyKeyboard + ansi.RequestModeUnicodeCore + ansi.SetModeUnicodeCore + content + ansi.ResetModeUnicodeCore +
		ansi.PopKittyKeyboard(1) + ansi.ResetModifyOtherKeys
	for _, b := range []byte(wire) {
		if n, err := out.Write([]byte{b}); err != nil || n != 1 {
			t.Fatalf("write: %d, %v", n, err)
		}
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != start+ansi.SetModeAutoWrap+content {
		t.Fatalf("output %q, %v", data, err)
	}
}

func TestAttachReplaysModes(t *testing.T) {
	m := &model{frame: withCursor("a" + cellMark(5))}
	m.pasting = &inputPaste{}
	m.prefix = true
	m.blurred = true
	var out terminalOutput
	out.observe(ansi.ResetModeMouseButtonEvent + ansi.SetCursorStyle(5) + ansi.ShowCursor)
	got := out.clientModes(m, attachedMsg{}).(tea.RawMsg)
	want := ansi.SetModeAutoWrap + ansi.ResetModeMouseButtonEvent + ansi.ResetModeMouseExtSgr +
		ansi.SetCursorStyle(5) + ansi.ShowCursor
	if got.Msg.(string)+out.modes() != want || !out.replay || m.pasting != nil || m.prefix || m.blurred {
		t.Fatalf("modes %q, paste %t, prefix %t, blur %t", got.Msg, m.pasting != nil, m.prefix, m.blurred)
	}
}

func TestAttachSkipsUnflushedCursor(t *testing.T) {
	path := filepath.Join(t.TempDir(), "out")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	out := &terminalOutput{File: f}
	m := &model{frame: withCursor("a" + cellMark(5))}
	out.observe(ansi.ShowCursor + ansi.HideCursor)
	raw := out.clientModes(m, attachedMsg{}).(tea.RawMsg)
	if _, err := out.Write([]byte(raw.Msg.(string))); err != nil {
		t.Fatal(err)
	}
	if data, err := os.ReadFile(path); err != nil || string(data) != ansi.SetModeAutoWrap {
		t.Fatalf("stale cursor: %q, %v", data, err)
	}
}

func TestPasteKeepsDestination(t *testing.T) {
	setup(t, "lab")
	m := New(Options{Tenant: "lab"}).(*model)
	m.search(true)
	m.Update(tea.PasteStartMsg{})
	p := newPrompt("key", "value", true)
	m.ov = p
	m.Update(tea.PasteMsg{Content: "stale"})
	m.Update(tea.PasteEndMsg{})
	if p.in.Value() != "" {
		t.Fatal("paste crossed into a new prompt")
	}
	m.Update(tea.PasteStartMsg{})
	m.Update(tea.PasteMsg{Content: "current"})
	m.Update(tea.PasteEndMsg{})
	if p.in.Value() != "current" {
		t.Fatal("lost paste in the same prompt")
	}
}

func TestAttachCancelsResizeRepeat(t *testing.T) {
	m := &model{repeatTill: time.Now().Add(time.Hour)}
	var out terminalOutput
	out.clientModes(m, attachedMsg{})
	if !m.repeatTill.IsZero() {
		t.Fatal("resize repeat survived takeover")
	}
}

func TestAttachClearsLoginPrefix(t *testing.T) {
	for _, msg := range []tea.Msg{tea.KeyPressMsg{Code: 'x', Text: "x"}, tea.PasteMsg{Content: "abc"}} {
		c := &connecting{s: &app.Session{}}
		m := &model{conn: c, ov: c}
		c.update(m, tea.KeyPressMsg{Code: 'b', Mod: tea.ModCtrl})
		if !c.prefix {
			t.Fatal("login prefix was not armed")
		}
		var out terminalOutput
		out.clientModes(m, attachedMsg{})
		c.update(m, msg)
		if len(c.typed) != 1 || c.typed[0] != msg {
			t.Errorf("login lost the new client's first %T", msg)
		}
	}
}

func TestEarlyQuit(t *testing.T) {
	if mode := os.Getenv("SX_TEST_EARLY_QUIT"); mode != "" {
		// The coverage reporter writes to stdout after the test returns.
		t.Cleanup(func() {
			if _, err := fmt.Fprintln(os.Stdout, "test report"); err != nil {
				t.Fatal(err)
			}
		})
		if mode == "interrupt" || mode == "immediate" || strings.HasPrefix(mode, "panic") {
			runInterruptedTUI(t, mode)
			if strings.HasPrefix(mode, "panic") {
				fmt.Fprintln(os.Stdout, "trace complete")
			}
			discardTestOutput(t)
			return
		}
		o := Options{Tenant: "global"}
		if mode != "direct" {
			o.Control = os.NewFile(server.ControlFd, "sx-control")
		}
		if mode == "save error" {
			o.Restore = &resurrect.Store{Dir: os.Getenv("HOME"), KeyFile: os.Getenv("HOME")}
		}
		if err := Run(o); err != nil {
			fmt.Fprintln(os.Stderr, "sx:", err)
			os.Exit(1)
		}
		discardTestOutput(t)
		return
	}
	for _, mode := range []string{"direct", "interrupt", "immediate", "panic", "panic view", "attached", "save error"} {
		t.Run(mode, func(t *testing.T) { checkEarlyQuit(t, mode) })
	}
}

func discardTestOutput(t *testing.T) {
	t.Helper()
	sink, err := os.OpenFile(os.DevNull, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer sink.Close()
	if err := unix.Dup2(int(sink.Fd()), int(os.Stdout.Fd())); err != nil {
		t.Fatal(err)
	}
}

func checkEarlyQuit(t *testing.T, mode string) {
	setup(t, "global")
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	if err := pty.Setsize(tty, &pty.Winsize{Rows: 30, Cols: 100}); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), waitLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestEarlyQuit$")
	cmd.Env = append(os.Environ(), "TERM=xterm-kitty", "SX_TEST_EARLY_QUIT="+mode)
	wait := runExitChild(t, cmd, tty, mode)
	if mode == "immediate" {
		checkInterruptedBeforeFrame(t, master, tty, wait)
		return
	}
	terminalUntil(t, master, "no hosts yet")
	quit := time.Now()
	writeInput(t, master, "\x11")
	const off = ansi.ResetModeAltScreenSaveCursor
	query := terminalUntil(t, master, ansi.RequestPrimaryDeviceAttributes)
	if strings.Contains(query, off) {
		t.Fatal("returned to the main screen before draining replies")
	}
	writeInput(t, master, "\x1b[?2026;2$y\x1b[?1;2c")
	output := terminalUntil(t, master, off)
	_, tail, _ := strings.Cut(output, off)
	writeInput(t, master, "next\n")
	// A panic trace can fill the PTY before the child exits.
	if strings.HasPrefix(mode, "panic") {
		tail = readThrough(t, master, "trace complete", tail)
	}
	wait()
	if elapsed := time.Since(quit); elapsed > 5*time.Second {
		t.Errorf("terminal shutdown took %v", elapsed)
	}
	checkExitDiagnostic(t, master, mode, tail)
	writeInput(t, master, "last\n")
	if got := terminalUntil(t, tty, "\n"); got != "next\n" {
		t.Errorf("shell input: %q", got)
	}
}

func runExitChild(t *testing.T, cmd *exec.Cmd, tty *os.File, mode string) func() {
	t.Helper()
	if mode == "direct" || mode == "interrupt" || mode == "immediate" || strings.HasPrefix(mode, "panic") {
		cmd.Stdin, cmd.Stdout, cmd.Stderr = tty, tty, tty
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() {
			if cmd.ProcessState == nil {
				_ = cmd.Process.Kill()
				_ = cmd.Wait()
			}
		})
		return func() {
			if err := cmd.Wait(); err != nil {
				t.Fatal(err)
			}
		}
	}
	return runAttachedExit(t, cmd, tty, mode)
}

// The server sends both the quit key and terminal replies via CtlInput on
// fd 3. Bubble Tea's final read on the child PTY can only time out.
func runAttachedExit(t *testing.T, cmd *exec.Cmd, tty *os.File, mode string) func() {
	cmd.Env = append(cmd.Env, server.RoleEnv+"=tui")
	dir, err := os.MkdirTemp("", "sx-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Remove(dir) })
	sock := filepath.Join(dir, "s")
	done := make(chan error, 2)
	want := 0
	if mode == "save error" {
		want = 1
	}
	go func() {
		code, err := server.Serve(sock, cmd)
		if err == nil && code != want {
			err = fmt.Errorf("server exit: %d, want %d", code, want)
		}
		done <- err
	}()
	conn, err := server.DialWait(sock, waitLimit)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { conn.Close() })
	go func() {
		res, err := server.Attach(conn, tty, tty, nil)
		if err == nil && res != (server.Result{Code: want}) {
			err = fmt.Errorf("client result: %+v, want exit %d", res, want)
		}
		done <- err
	}()
	return func() {
		for range 2 {
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(waitLimit):
				t.Fatal("attached shutdown timed out")
			}
		}
	}
}

func checkExitDiagnostic(t *testing.T, master *os.File, mode, tail string) {
	t.Helper()
	if strings.HasPrefix(mode, "panic") {
		if !strings.Contains(tail, "test renderer failure") || !strings.Contains(tail, "terminal_exit_test.go:") {
			t.Fatal("panic diagnostic lost on alternate screen")
		}
		return
	}
	tail += terminalUntil(t, master, "next")
	if mode == "save error" {
		if !strings.HasPrefix(tail, "sx: layout not saved:") {
			t.Fatalf("missing diagnostic after screen restoration: %q", tail)
		}
	} else if !strings.HasPrefix(tail, "next") {
		t.Fatalf("late terminal output: %q", tail)
	}
}
