#!/usr/bin/env python3
"""A remote tmux in an sx pane: prefix passthrough, mouse, OSC 52, focus events.

Runs inside the client container after it.py, once per host in TMUX_HOSTS
(keyuser with ~/.ssh/k), each with another tmux version.
"""
import base64, fcntl, os, pty, re, select, signal, struct, termios, time

SX = "/sx/sx"
ENTER, F12 = "\r", "\x1b[24~"
ANSI = re.compile(r"\x1b\[[0-9;?<>=]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[()][0-9A-Za-z]|\x1b[=>78DEHM]")
fails = 0


def ok(cond, what, extra=""):
    global fails
    print(("PASS " if cond else "FAIL ") + what + ("" if cond else "  " + str(extra)[-800:]), flush=True)
    if not cond:
        fails += 1


class TUI:
    """sx with a controlling pty of 120x36."""

    def __init__(self, *args):
        self.pid, self.fd = pty.fork()
        if self.pid == 0:
            os.execv(SX, [SX, *args])
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", 36, 120, 0, 0))
        self.raw = ""
        self.buf = ""

    def _read(self, t=0.2):
        r, _, _ = select.select([self.fd], [], [], t)
        if not r:
            return False
        try:
            d = os.read(self.fd, 65536).decode(errors="replace")
        except OSError:
            return None
        self.raw += d
        self.buf += ANSI.sub("", d)
        return True

    def expect(self, pat, timeout=20):
        end = time.time() + timeout
        while True:
            m = re.search(pat, self.buf)
            if m:
                self.buf = self.buf[m.end():]
                return True
            if time.time() > end or self._read() is None:
                break
        print("   expect %r timed out; screen: %r" % (pat, self.buf[-600:]))
        return False

    def send(self, s, pause=0.3):
        os.write(self.fd, s.encode())
        time.sleep(pause)

    def drain(self, t=0.5):
        end = time.time() + t
        while time.time() < end and self._read(0.1) is not None:
            pass
        self.buf = ""

    def wait(self, timeout=15):
        end = time.time() + timeout
        while time.time() < end:
            self._read(0.1)
            pid, st = os.waitpid(self.pid, os.WNOHANG)
            if pid:
                return os.waitstatus_to_exitcode(st)
        os.kill(self.pid, signal.SIGKILL)
        os.waitpid(self.pid, 0)
        return -1


def click(t, x, y):
    """A left click at the 1-based cell x, y of the terminal (SGR report)."""
    t.send("\x1b[<0;%d;%dM" % (x, y), 0.1)
    t.send("\x1b[<0;%d;%dm" % (x, y))


def host(h):
    tag = "[%s] " % h
    t = TUI("-t", h, "keyuser@" + h, "-i", "~/.ssh/k")
    ok(t.expect(r'Tenant "%s" does not exist' % h), tag + "new tenant asks")
    t.send("y")
    ok(t.expect(r"keyuser@%s:~\$" % h, 20), tag + "logged in")
    t.send("printf 'set -g mouse on\\nset -g set-clipboard on\\nset -g focus-events on\\n' > ~/.tmux.conf; "
           "tmux -V; tmux new -s it" + ENTER)
    ok(t.expect(r"\[it\] 0:"), tag + "remote tmux started")
    t.drain(1)

    # passthrough: the prefix reaches the remote tmux
    t.send("\x02" + F12)
    ok(t.expect(r"passthrough on"), tag + "prefix F12: passthrough on")
    t.send("\x02c")
    t.send("tmux display -p WIN-#{session_windows}" + ENTER)
    ok(t.expect(r"WIN-2"), tag + "the prefix made a remote tmux window")
    t.send(F12)
    ok(t.expect(r"passthrough off"), tag + "F12: passthrough off")
    t.send("\x02m")
    ok(t.expect(r"enter opens the host in a new tab"), tag + "the prefix is sx's again")
    t.send("\x021")
    t.drain(1)

    # mouse: a click picks a remote tmux pane, the wheel enters its copy mode
    t.send("clear; tmux split-window -h" + ENTER, 1)
    click(t, 10, 10)
    t.send("tmux display -p ACT-#{pane_index}" + ENTER)
    ok(t.expect(r"ACT-0"), tag + "a click selects the left remote pane")
    t.send("seq 200" + ENTER)
    t.drain(1)
    t.send("\x1b[<64;10;10M")
    ok(t.expect(r"\[\d+/\d+\]"), tag + "the wheel enters remote copy mode")
    t.send("q")
    t.drain(1)

    # OSC 52: a remote tmux copy reaches the local clipboard
    t.send("printf OSC52-%s DATA | tmux load-buffer -w -" + ENTER)
    want = "\x1b]52;c;" + base64.b64encode(b"OSC52-DATA").decode()
    ok(t.expect(r"copied 10 characters"), tag + "remote OSC 52 copied")
    ok(want in t.raw, tag + "OSC 52 passed on to the terminal", t.raw[-300:])

    # focus events: the terminal's focus out/in reach a program in remote tmux
    t.send("printf '\\033[?1004h'; cat -v" + ENTER, 1)
    t.send("\x1b[O")
    ok(t.expect(r"\^\[\[O"), tag + "focus out reached the remote program")
    t.send("\x1b[I")
    ok(t.expect(r"\^\[\[I"), tag + "focus in reached the remote program")
    t.send("\x03printf '\\033[?1004l'" + ENTER)

    t.send("tmux kill-server" + ENTER)
    # until the tmux client has gone, what is typed goes to it and is lost
    ok(t.expect(r"\[(server exited|lost server)\]"), tag + "remote tmux ended")
    t.drain(0.5)
    t.send("exit" + ENTER)
    ok(t.expect(r"enter connect"), tag + "back to the list")
    t.send("\x1b", 0.5)
    ok(t.wait() == 0, tag + "quit")


for h in os.environ.get("TMUX_HOSTS", "").split():
    host(h)
print("FAILED: %d" % fails if fails else "ALL PASSED", flush=True)
raise SystemExit(1 if fails else 0)
