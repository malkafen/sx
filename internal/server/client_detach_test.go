package server

import (
	"context"
	"io"
	"net"
	"os"
	"os/exec"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/charmbracelet/x/ansi"
	"github.com/creack/pty"
	"golang.org/x/term"

	"github.com/malkafen/sx/internal/ttyio"
)

type modeReplyTest struct {
	name, input, late string
	lost              bool
}

func TestDetachLateModeReply(t *testing.T) {
	const report = "\x1b[?2026;2$y"
	for _, tc := range []modeReplyTest{
		{"detach", "\x02d", report, false},
		{"lost server", "\x1b[?2026;", "2$y", true},
		{"UTF-8", "Л?2026;2$y\x02d", report, false},
		{"pasted report", ansi.BracketedPasteStart + report + ansi.BracketedPasteEnd + "\x02d", report, false},
		{"C1 paste", "\x9b200~\x9b?2026;2$y\x9b201~", "\x9b?2026;2$y", true},
		{"already answered", report + "\x02d", "", false},
		{"silent terminal", "\x02d", "", false},
	} {
		t.Run(tc.name, func(t *testing.T) { tc.checkLateReply(t, ansi.RequestModeSynchronizedOutput, "", nil) })
	}
}

func TestDisconnectLateDA1(t *testing.T) {
	const da = ansi.RequestPrimaryDeviceAttributes
	const mode = ansi.RequestModeSynchronizedOutput
	const answer = "\x1b[?1;2c"
	const report = "\x1b[?2026;2$y"
	for _, tc := range []struct{ name, query, input, first, last string }{
		{"DA1 only", da, "", "", answer},
		{"legacy server", ansi.ResetModeAltScreenSaveCursor + da, "", "", answer},
		{"two DA1 queries", da + "\x1b[0c", "", answer, answer},
		{"already answered mode", mode + da, report, "", answer},
		{"two replies", mode + da, "", report, answer},
		{"DA1 first", mode + da, "", answer, report},
		{"split DA1", da, "\x1b[?1;", "", "2c"},
		{"UTF-8 and paste", da, "Л?1;2c" + ansi.BracketedPasteStart + answer + ansi.BracketedPasteEnd, "", answer},
		{"C1 DA1", da, "", "", "\x9b?62;4;6;22c"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			modeReplyTest{tc.name, tc.input, tc.last, true}.checkLateReply(t, tc.query, tc.first, nil)
		})
	}
}

func (tc modeReplyTest) checkLateReply(t *testing.T, query, first string, exit []byte) {
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	client, peer := terminalPair(t)
	var out syncBuf
	done := make(chan error, 1)
	go func() {
		_, err := Attach(client, tty, &out, nil)
		done <- err
	}()
	conn := newFrameConn(peer)
	want := strings.ReplaceAll(query, ansi.ResetModeAltScreenSaveCursor, "")
	sendTerminalQueries(t, conn, &out, query, want)
	assertRelay(t, conn, master, tc.input)
	if exit != nil {
		if err := conn.send(fExit, exit); err != nil {
			t.Fatal(err)
		}
	} else if tc.lost {
		peer.Close()
	} else if err := conn.send(fDetached, []byte("detached")); err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{first, tc.late} {
		if part != "" {
			time.Sleep(55 * time.Millisecond)
			if _, err := master.WriteString(part); err != nil {
				t.Fatal(err)
			}
		}
	}
	waitForDetach(t, done, tc.lost)
	if got := out.String(); got != modesOn+want+modesOff {
		t.Fatalf("terminal output: %q", got)
	}
	checkNextCommand(t, master, tty)
}

func terminalPair(t *testing.T) (net.Conn, net.Conn) {
	t.Helper()
	fds, err := syscall.Socketpair(syscall.AF_UNIX, syscall.SOCK_STREAM, 0)
	if err != nil {
		t.Fatal(err)
	}
	var conns [2]net.Conn
	for i, fd := range fds {
		f := os.NewFile(uintptr(fd), "terminal")
		c, err := net.FileConn(f)
		f.Close()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { c.Close() })
		if err := c.SetDeadline(time.Now().Add(waitLimit)); err != nil {
			t.Fatal(err)
		}
		conns[i] = c
	}
	return conns[0], conns[1]
}

func waitForDetach(t *testing.T, done <-chan error, lost bool) {
	t.Helper()
	select {
	case err := <-done:
		if (err != nil) != lost {
			t.Fatalf("lost %t: %v", lost, err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("terminal release timed out")
	}
}

func sendTerminalQueries(t *testing.T, conn *frameConn, out *syncBuf, query, want string) {
	t.Helper()
	if kind, _, err := conn.recv(); err != nil || kind != fHello {
		t.Fatalf("hello: %q, %v", kind, err)
	}
	for _, b := range []byte(query) {
		if err := conn.send(fData, []byte{b}); err != nil {
			t.Fatal(err)
		}
	}
	for end := time.Now().Add(waitLimit); time.Now().Before(end); time.Sleep(time.Millisecond) {
		if out.String() == modesOn+want {
			return
		}
	}
	t.Fatalf("terminal did not receive the query: %q", out.String())
}

func assertRelay(t *testing.T, conn *frameConn, master *os.File, s string) {
	t.Helper()
	if _, err := master.WriteString(s); err != nil {
		t.Fatal(err)
	}
	var got string
	for len(got) < len(s) {
		kind, p, err := conn.recv()
		if err != nil || kind != fData {
			t.Fatalf("relay: %q, %v", kind, err)
		}
		got += string(p)
	}
	if got != s {
		t.Fatalf("relayed %q, want %q", got, s)
	}
}

func checkNextCommand(t *testing.T, master, tty *os.File) {
	t.Helper()
	const command = "next\n"
	if _, err := master.WriteString(command); err != nil {
		t.Fatal(err)
	}
	var buf [64]byte
	n, err := tty.Read(buf[:])
	if err != nil {
		t.Fatal(err)
	}
	if string(buf[:n]) != command {
		t.Fatalf("shell input %q, want %q", buf[:n], command)
	}
}

func TestSyncQueryHandoff(t *testing.T) {
	if os.Getenv("SX_TEST_QUERY_HANDOFF") == "1" {
		handoffSyncQuery(t)
		return
	}
	master, tty, err := pty.Open()
	if err != nil {
		t.Fatal(err)
	}
	defer master.Close()
	defer tty.Close()
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, os.Args[0], "-test.run=^TestSyncQueryHandoff$")
	cmd.Stdin = tty
	cmd.ExtraFiles = []*os.File{master}
	cmd.Env = append(os.Environ(), "SX_TEST_QUERY_HANDOFF=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("handoff: %v, %s", err, out)
	}
}

func handoffSyncQuery(t *testing.T) {
	master := os.NewFile(3, "master")
	defer master.Close()
	state, err := term.MakeRaw(0)
	if err != nil {
		t.Fatal(err)
	}
	var q terminalQueries
	q.write([]byte(ansi.RequestModeSynchronizedOutput+ansi.RequestPrimaryDeviceAttributes), io.Discard)
	owner := exec.Command("cat")
	owner.SysProcAttr = &syscall.SysProcAttr{Foreground: true}
	hold, err := owner.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := owner.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { hold.Close(); owner.Wait() }()
	if !ttyio.Background(0) {
		t.Fatal("new foreground job did not take the terminal")
	}
	if _, err := master.WriteString("\x1b[?2026;2$y\x1b[?1;2c"); err != nil {
		t.Fatal(err)
	}
	q.restore(os.Stdin, state)
	if q.mode.pending.Load() == 0 || q.devices.pending.Load() == 0 {
		t.Fatal("read the foreground job's input")
	}
}

func TestLateDA1AfterAbnormalExit(t *testing.T) {
	for _, tc := range []struct {
		name string
		code []byte
	}{
		{"signal", []byte{255, 255, 255, 255}},
		{"failure", []byte{0, 0, 0, 1}},
		{"truncated", []byte{0}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			test := modeReplyTest{name: tc.name, late: "\x1b[?1;2c"}
			test.checkLateReply(t, ansi.RequestPrimaryDeviceAttributes, "", tc.code)
		})
	}
}

func TestSuccessfulExitWithLateDA1(t *testing.T) {
	test := modeReplyTest{late: "\x1b[?1;2c"}
	test.checkLateReply(t, ansi.RequestPrimaryDeviceAttributes, "", make([]byte, 4))
}
