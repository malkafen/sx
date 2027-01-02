#!/usr/bin/env python3
"""Restored tabs and panes: sx saves its layout on quit and logs into the
same sessions again at the next start; restore: false turns it off. With
restore_text: true a pane's text comes back above the new prompt.

Runs inside the client container after it.py (keyuser@bastion with ~/.ssh/k).
"""
import codecs, fcntl, glob, os, pty, re, select, signal, stat, struct, termios, time

from status import expect_status

SX = "/sx/sx"
ENTER = "\r"
HOME = os.environ["HOME"]
CFG = HOME + "/.config/sx"
SNAPS = HOME + "/.local/state/sx/resurrect"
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
        self.decode = codecs.getincrementaldecoder("utf-8")(errors="replace")
        self.raw = ""
        self.buf = ""

    def _read(self, t=0.2):
        r, _, _ = select.select([self.fd], [], [], t)
        if not r:
            return False
        try:
            d = self.decode.decode(os.read(self.fd, 65536))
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

    def pane_at(self, x, marker):
        # A redraw can update the shell prompt without repainting the divider.
        self.send(f"\x1b[<0;{x};10M\x1b[<0;{x};10m")
        self.send(f"echo AT-{x}-$sx_pane" + ENTER)
        return self.expect(f"AT-{x}-{marker}")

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


def snaps():
    return sorted(glob.glob(SNAPS + "/snap-*.age"))


def shown(t, keys):
    """The text drawn after keys (a tab switch repaints the whole tab)."""
    t.drain(1)
    mark = len(t.raw)
    t.send(keys)
    t.drain(1.5)
    return ANSI.sub("", t.raw[mark:])


def quit(t, sessions, tag):
    t.send("\x020")
    t.send("\x11")
    ok(t.expect(r"%d ssh sessions are open" % sessions), tag + ": quit asks")
    t.send("y")
    ok(t.wait() == 0, tag + ": quit")


# --- a tab with two panes and a renamed second tab ---
t = TUI("-t", "rs", "keyuser@bastion", "-i", "~/.ssh/k")
ok(t.expect(r'Tenant "rs" does not exist'), "new tenant asks")
t.send("y")
ok(t.expect(r"keyuser@bastion:~\$", 20), "logged in")
# Keep a redraw of the left shell from matching the new shell's prompt.
t.send(r"sx_pane=1; PS1='left> '; printf '\033[2J\033[H'" + ENTER)
t.send("\x02%")
ok(t.expect(r"new pane in bastion"), "split: pick the host")
t.send("/bastion" + ENTER + ENTER)
prompt = t.expect(r"keyuser@bastion:~\$")
t.send("echo PANE-${sx_pane:=4}" + ENTER)
focused = t.expect(r"PANE-4")
left, right = t.pane_at(10, 1), t.pane_at(110, 4)
ok(prompt and focused and left and right, "second pane beside the first")
t.send("\x02m")
ok(t.expect(r"enter opens the host in a new tab"), "host list")
t.send("/bastion" + ENTER + ENTER)
ok(t.expect(r" 2 bastion ", 20), "second tab")
t.send("\x02,")
ok(t.expect(r"rename tab"), "rename asks")
t.send("\x15logs" + ENTER)
ok(t.expect(r"tab renamed to logs"), "second tab renamed")
t.send("\x02\x13")
ok(expect_status(t, r"layout (saved|unchanged)"), "prefix ctrl+s saves the layout")
quit(t, 3, "first run")

files = snaps()
ok(files, "snapshots written", os.listdir(SNAPS) if os.path.isdir(SNAPS) else "no directory")
ok(files and all(b"bastion" not in open(f, "rb").read() for f in files), "snapshots are encrypted")
key = CFG + "/session.key"
ok(os.path.exists(key) and stat.S_IMODE(os.stat(key).st_mode) == 0o600, "session.key 0600")
ok(stat.S_IMODE(os.stat(SNAPS).st_mode) == 0o700, "resurrect directory 0700")

# --- the next start brings the tabs back and logs in again ---
t = TUI("-t", "rs")
ok(expect_status(t, r"restored 2 tabs · 3 of 3 panes connected", 90), "restored at start, every pane logged in again")
plain = ANSI.sub("", t.raw)
ok(" 1 bastion " in plain and " 2 logs " in plain, "both tabs with their names", plain[-600:])
t.send("\x021")
t.send("\x02\x1b[D")
t.send("echo LEFT-$((1+1))" + ENTER)
ok(t.expect(r"LEFT-2"), "the left pane runs again")
t.send("\x02\x1b[C")
t.send("echo SECOND-$((2+2))" + ENTER)
ok(t.expect(r"SECOND-4"), "the right pane runs again")
t.send("\x022")
t.send("echo TWO-$((3+3))" + ENTER)
ok(t.expect(r"TWO-6"), "the renamed tab runs again")
t.send("echo KEEP-OFF-$((5+5))" + ENTER)
ok(t.expect(r"KEEP-OFF-10"), "a marker without restore_text")
quit(t, 3, "second run")

# --- restore: false: nothing is restored, the snapshots stay ---
before = snaps()
cfg = CFG + "/config.yaml"
orig = open(cfg).read()
open(cfg, "a").write("restore: false\n")
t = TUI("-t", "rs")
ok(t.expect(r"tenant: rs"), "start with restore: false")
t.drain(3)
plain = ANSI.sub("", t.raw)
ok("restored" not in plain and "connecting" not in plain and " 1 bastion" not in plain, "nothing restored", plain[-600:])
t.send("\x11")
ok(t.wait() == 0, "quit without sessions")
ok(snaps() == before, "snapshots left as they were")
open(cfg, "w").write(orig)

# --- restore_text off (the default): the text does not come back ---
t = TUI("-t", "rs")
ok(expect_status(t, r"restored 2 tabs · 3 of 3 panes connected", 90), "restored without text")
seg = shown(t, "\x022")
ok("KEEP-OFF-10" not in seg and "── saved" not in seg, "no saved text without restore_text", seg[-600:])
quit(t, 3, "third run")

# --- restore_text: true: the text comes back above the new prompt ---
open(cfg, "a").write("restore_text: true\n")
t = TUI("-t", "rs")
ok(expect_status(t, r"restored 2 tabs · 3 of 3 panes connected", 90), "restored with restore_text")
t.send("\x022")
t.send("echo KEEP-ON-$((6+6))" + ENTER)
ok(t.expect(r"KEEP-ON-12"), "a marker with restore_text")
quit(t, 3, "fourth run")
ok(all(b"KEEP-ON" not in open(f, "rb").read() for f in snaps()), "saved text is encrypted")
t = TUI("-t", "rs")
ok(expect_status(t, r"restored 2 tabs · 3 of 3 panes connected", 90), "restored with text")
seg = shown(t, "\x022")
at = seg.find("── saved")
ok(0 <= seg.find("KEEP-ON-12") < at and seg.find("keyuser@bastion:~$", at) > at,
   "the marker is shown above the new prompt", seg[-800:])
quit(t, 3, "fifth run")
open(cfg, "w").write(orig)

print("FAILED: %d" % fails if fails else "ALL PASSED", flush=True)
raise SystemExit(1 if fails else 0)
