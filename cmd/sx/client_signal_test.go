package main

import (
	"bufio"
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/creack/pty"
	"golang.org/x/term"
)

func TestClientSignal(t *testing.T) {
	if mode := os.Getenv("SX_TEST_CLIENT_SIGNAL"); mode != "" {
		runSignalChild(mode)
		os.Exit(1)
	}
	// A runner such as nohup can pass ignored signals to the test binary.
	normal := make(chan os.Signal, 1)
	signal.Notify(normal, syscall.SIGHUP, syscall.SIGINT, syscall.SIGTERM)
	defer signal.Stop(normal)
	for _, mode := range []string{"closed", "blocked", "ignored", "detach"} {
		t.Run(mode, func(t *testing.T) { clientSignal(t, syscall.SIGTERM, mode) })
	}
	for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) { clientSignal(t, sig, "normal") })
	}
}

func clientSignal(t *testing.T, sig syscall.Signal, mode string) {
	t.Helper()
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	initial, err := term.GetState(int(tty.Fd()))
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestClientSignal$")
	cmd.Env = append(os.Environ(), "SX_TEST_CLIENT_SIGNAL="+mode)
	cmd.Stdin = tty
	out, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	ready, err := cmd.StderrPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() {
		if cmd.ProcessState == nil {
			cmd.Process.Kill()
			cmd.Wait()
		}
	}()
	r := awaitOutput(t, ready, out, mode)
	data := signalAfterStart(t, cmd, r, mode, sig)
	_ = cmd.Wait()
	if got := cmd.ProcessState.Sys().(syscall.WaitStatus).Signal(); got != sig {
		t.Errorf("expected %v, got %v", sig, cmd.ProcessState)
	}
	checkClientReset(t, tty, initial, data)
}

func checkClientReset(t *testing.T, tty *os.File, initial *term.State, data []byte) {
	t.Helper()
	final, err := term.GetState(int(tty.Fd()))
	if err != nil || *initial != *final {
		t.Errorf("terminal state not restored: %v", err)
	}
	if data == nil {
		return
	}
	for _, mode := range []string{"1049l", "25h", "2004l", "1004l", "1006l", "1002l"} {
		if !strings.Contains(string(data), "\x1b[?"+mode) {
			t.Errorf("missing reset %s in %q", mode, data)
		}
	}
}

func runSignalChild(mode string) {
	if mode == "ignored" {
		signal.Ignore(syscall.SIGINT)
	}
	c, peer := net.Pipe()
	defer peer.Close()
	go func() {
		// The hello frame contains only the initial size.
		if _, err := io.CopyN(io.Discard, peer, 9); err != nil {
			return
		}
		switch mode {
		case "blocked":
			peer.Write(append([]byte{'d', 0, 16, 0, 0}, make([]byte, 1<<20)...))
			os.Stderr.WriteString("blocked\n")
		case "ignored":
			if !signal.Ignored(syscall.SIGINT) {
				os.Exit(2)
			}
			os.Stderr.WriteString("ignored\n")
		case "detach":
			peer.Write([]byte{'D', 0, 0, 0, 1, 'x'})
		}
		io.Copy(io.Discard, peer)
	}()
	r, err := relayClient(c, nil)
	if mode == "detach" && err == nil && r.Detached == "x" {
		syscall.Kill(os.Getpid(), syscall.SIGTERM)
		time.Sleep(time.Second)
	}
}

func awaitOutput(t *testing.T, ready io.Reader, out io.ReadCloser, mode string) *bufio.Reader {
	t.Helper()
	r := bufio.NewReader(out)
	if first, err := r.ReadString('h'); err != nil || !strings.Contains(first, "\x1b[?1049h") {
		t.Fatalf("enter screen: %q, %v", first, err)
	}
	switch mode {
	case "closed":
		out.Close()
	case "blocked", "ignored":
		if line, err := bufio.NewReader(ready).ReadString('\n'); err != nil || line != mode+"\n" {
			t.Fatalf("expected %s, got %q, %v", mode, line, err)
		}
	}

	return r
}

func signalAfterStart(t *testing.T, cmd *exec.Cmd, r *bufio.Reader, mode string, sig syscall.Signal) []byte {
	t.Helper()
	if mode != "detach" {
		if err := cmd.Process.Signal(sig); err != nil {
			t.Fatal(err)
		}
	}
	if mode == "blocked" || mode == "closed" {
		return nil
	}
	data, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), "\x1b[?1049l") {
		t.Error("screen not released")
	}
	return data
}
