#!/usr/bin/env python3
"""sx integration test (TUI through a pty); runs inside the client container.

bastion: keyuser (key ~/.ssh/k), pwuser (password); target: pwuser (password),
reachable only through bastion.
"""
import fcntl, glob, hashlib, json, os, pty, re, select, signal, struct, subprocess, termios, time

SX = "/sx/sx"
M = "Master-Pass-0042"
PW = "Pw-Secret-4711"
HOME = os.environ["HOME"]
CFG = HOME + "/.config/sx"
fails = 0

ANSI = re.compile(r"\x1b\[[0-9;?<>=]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(\x07|\x1b\\)|\x1b[()][0-9A-Za-z]|\x1b[=>78DEHM]")

UP, DOWN, ENTER, TAB, STAB = "\x1b[A", "\x1b[B", "\r", "\t", "\x1b[Z"
CTRL = {c: chr(ord(c) - 96) for c in "adepqtsxy"}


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

    def send(self, s, pause=0.15):
        os.write(self.fd, s.encode())
        time.sleep(pause)

    def pane_at(self, x, marker):
        # A redraw can update the shell prompt without repainting the divider.
        self.send(f"\x1b[<0;{x};10M\x1b[<0;{x};10m")
        self.send(f"echo AT-{x}-$sx_pane" + ENTER)
        return self.expect(f"AT-{x}-{marker}")

    def esc(self):
        self.send("\x1b", 0.4)  # bubbletea needs a gap to tell Esc from a sequence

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


def hosts(tenant):
    try:
        return open(f"{CFG}/tenants/{tenant}/hosts.yaml").read()
    except FileNotFoundError:
        return ""


def leaks(secret):
    """Files and process args/env (other than sx itself) that contain secret."""
    found = []
    for root in (HOME + "/.config", HOME + "/.local", HOME + "/.ssh", HOME + "/.cache", "/tmp"):
        for dp, _, fs in os.walk(root):
            for f in fs:
                try:
                    if secret.encode() in open(os.path.join(dp, f), "rb").read():
                        found.append(os.path.join(dp, f))
                except OSError:
                    pass
    for p in glob.glob("/proc/[0-9]*"):
        for what in ("cmdline", "environ"):
            try:
                if secret.encode() in open(f"{p}/{what}", "rb").read():
                    found.append(f"{p}/{what}")
            except OSError:
                pass
    return found


# --- no tty, flags ---
r = subprocess.run([SX], stdin=subprocess.DEVNULL, capture_output=True, text=True)
ok(r.returncode == 64 and "terminal" in r.stderr, "no tty -> exit 64", r)
r = subprocess.run([SX, "-v"], capture_output=True, text=True)
ok(r.returncode == 0 and r.stdout.startswith("sx "), "sx -v", r)
r = subprocess.run([SX, "--bogus"], capture_output=True, text=True)
ok(r.returncode == 64 and "usage" in r.stderr, "unknown flag -> 64", r)

# --- first start: tenant global, Include via ctrl+x ---
t = TUI()
ok(t.expect(r"tenant: global") and t.expect(r"no hosts yet"), "first start opens global")
t.send(CTRL["x"])
ok(t.expect(r"add Include"), "ctrl+x menu")
t.send(DOWN + ENTER)
ok(t.expect(r"\[y/N\]"), "Include confirmation")
t.send("y")
ok(t.expect(r"Include added"), "Include added")
ok("Include ~/.config/sx/ssh_config" in open(HOME + "/.ssh/config").read(), "~/.ssh/config has Include")

# --- address -> login -> saved ---
t.send("/keyuser@bastion -i ~/.ssh/k" + ENTER)
ok(t.expect(r"saved as bastion", 20), "address saved at login")
ok(t.expect(r"keyuser@bastion:~\$|\$ $"), "ssh shell on bastion in a tab")
t.send("echo REMOTE-$((40+2))" + ENTER)
ok(t.expect(r"REMOTE-42"), "remote command ran in the tab")
ok("\x1b[?1006h" in t.raw, "mouse reports requested outside tmux")
t.send("for i in $(seq 60); do echo L$i; done" + ENTER)
ok(t.expect(r"L60"), "output with scrollback")
t.send("\x1b[<64;10;10M")  # wheel up over the pane
ok(t.expect(r"scroll \d+/\d+"), "wheel enters scroll mode")
t.send("q")
t.send("echo NOUP-$((5+5))" + ENTER)
ok(t.expect(r"NOUP-10"), "the wheel sent no arrow key to ssh")
t.send("\x02" + "m")  # ctrl+b m: the host list, the session stays open
ok(t.expect(r"enter opens the host in a new tab"), "prefix m shows the list")
t.esc()
t.send("echo ESC-$((2+3))" + ENTER)
ok(t.expect(r"ESC-5"), "esc returns to the live session")
t.send("\x02" + "m")
t.send("\x02" + "1")
# Keep a redraw of the left shell from matching the new shell's prompt.
t.send(r"sx_pane=1; PS1='left> '; printf '\033[2J\033[H'; echo TAB-$((1+2))" + ENTER)
ok(t.expect(r"TAB-3"), "prefix 1 returns to the live session")
t.send("\x02" + "%")  # split: the host is chosen in the list
ok(t.expect(r"new pane in bastion"), "prefix % opens the list to pick a host")
t.send("/bastion" + ENTER + ENTER)  # the filter, then the host
prompt = t.expect(r"keyuser@bastion:~\$")
t.send("echo PANE-${sx_pane:=4}" + ENTER)
focused = t.expect(r"PANE-4")
left, right = t.pane_at(10, 1), t.pane_at(110, 4)
ok(prompt and left and right, "second pane beside the first")
ok(focused, "input goes to the new pane")
t.send("\x02" + "x")
ok(t.expect(r"Close pane bastion"), "close pane asks")
t.send("y")
ok(t.expect(r"bastion closed"), "pane closed, the first stays")
t.send("echo MARK-$((6+6))" + ENTER)
ok(t.expect(r"MARK-12"), "marker before detach")
t.send("\x02" + "d")  # detach: sx and the ssh session keep running
ok(t.wait(10) == 0 and "detached" in t.raw, "prefix d detaches", t.raw[-300:])
t = TUI()
ok(t.expect(r"MARK-12"), "sx attaches again with the session")
t.send("echo BACK-$((3+4))" + ENTER)
ok(t.expect(r"BACK-7"), "the session still runs after reattach")
t.send("exit" + ENTER)
ok(t.expect(r"saved as bastion"), "exit closes the tab, list back")
h = hosts("global")
ok("name: bastion" in h and "user: keyuser" in h and "identity: ~/.ssh/k" in h, "hosts.yaml has bastion", h)

# --- failed logins are not saved ---
t.send("/nouser@bastion -o PasswordAuthentication=no -o KbdInteractiveAuthentication=no" + ENTER)
ok(t.expect(r"\(not saved\): .*Permission denied", 20), "refused login: error in the TUI, not saved")
t.esc()
t.send("/keyuser@bastion:2" + ENTER)
ok(t.expect(r"\(not saved\)", 20), "closed port: not saved")
t.esc()
h = hosts("global")
ok("nouser" not in h and "port: 2\n" not in h, "nothing saved for failures", h)

# --- ctrl+a: password host behind the jump, without connecting ---
t.send(CTRL["a"])
ok(t.expect(r"new host"), "ctrl+a form")
t.send(TAB + "pwuser@target")     # name stays empty: defaults to the address
t.send(TAB * 4 + "bastion")       # address -> port, user, key, jump
t.send(TAB * 3 + " ")              # groups, note, auth: toggle -> password
t.send(TAB + PW)                   # password
t.send(CTRL["s"])
ok(t.expect(r"new master password for all tenants"), "new vault: master prompt")
t.send(M + ENTER)
ok(t.expect(r"repeat master password"), "repeat master")
t.send(M + ENTER)
ok(t.expect(r"stored in the vault", 30), "password stored")
h = hosts("global")
ok("name: target" in h and "jump: bastion" in h and "auth: password" in h and PW not in h, "target saved", h)
ok(os.path.exists(f"{CFG}/vault.age"), "vault.age created")

# --- connect via jump with the stored password (askpass) ---
t.drain()
t.send("/target" + ENTER + ENTER)
ok(t.expect(r"connecting to target"), "connecting screen, master remembered")
seen = t.expect(r"\(yes/no", 30)
if seen:  # unknown host key of target: asked in the TUI
    t.send("yes" + ENTER)
ok(t.expect(r"pwuser@target:~\$|\$ $", 30), "logged in to target with the stored password")
time.sleep(0.5)
ok(not leaks(PW), "password not in files/argv/env during session", leaks(PW))
ok(not leaks(M), "master not in files/argv/env during session", leaks(M))
t.send("echo T-$((1+1))" + ENTER)
ok(t.expect(r"T-2"), "command on target")
t.send("exit" + ENTER)
ok(t.expect(r"target closed"), "TUI back after target")

# --- lock the vault, then wrong master three times ---
t.send(CTRL["t"])
ok(t.expect(r"lock vault"), "lock vault in ctrl+t")
t.send(DOWN * 3 + ENTER)        # global, new tenant, change master, lock
ok(t.expect(r"vault locked"), "vault locked")
t.drain()
t.send("/target" + ENTER + ENTER)
for want in (r"master password: ", r"attempts left: 2", r"attempts left: 1"):
    t.expect(want)
    t.send("wrong-master-xyz" + ENTER)
ok(t.expect(r"not connected: wrong master password"), "3 wrong masters -> not connected")

# --- plain ssh through the Include ---
r = subprocess.run(["ssh", "-o", "BatchMode=yes", "global.bastion", "echo", "INC-OK"], capture_output=True, text=True,
                   stdin=subprocess.DEVNULL, timeout=30)
ok(r.returncode == 0 and "INC-OK" in r.stdout, "ssh global.bastion via Include", r)

# --- manual password -> offer to store; new tenant via ctrl+t ---
t.send(CTRL["t"])
ok(t.expect(r"\+ new tenant"), "ctrl+t menu")
t.send(DOWN + ENTER)
ok(t.expect(r"name \[a-z0-9-\]"), "new tenant prompt")
t.send("lab" + ENTER)
ok(t.expect(r"created tenant lab"), "tenant lab created")
t.send("/pwuser@bastion" + ENTER)
ok(t.expect(r"pwuser@bastion(\)|'s) [Pp]assword", 20), "ssh password asked in the TUI")
t.send(PW + ENTER)
ok(t.expect(r"pwuser@bastion:~\$|\$ $", 20), "manual password login")
t.send("exit" + ENTER)
ok(t.expect(r"typed the password for bastion"), "offer to store the typed password")
t.send("y")
ok(t.expect(r"master password: "), "shared vault: master asked (locked)")
t.send(M + ENTER)
ok(t.expect(r"stored in the vault", 30), "typed password stored without retyping")
ok("auth: password" in hosts("lab"), "lab/bastion switched to password auth", hosts("lab"))
ok(not glob.glob(f"{CFG}/tenants/*/vault.age"), "no per-tenant vaults")
t.drain()
t.send("/bastion" + ENTER + ENTER)  # lab/bastion: stored password, master remembered
ok(t.expect(r"pwuser@bastion:~\$|\$ $", 20), "lab/bastion with the stored password, no prompts")
t.send("exit" + ENTER)
ok(t.expect(r"bastion closed"), "back from lab/bastion")
t.send(CTRL["q"])
ok(t.wait() == 0, "ctrl+q quits with 0")
ok("current: lab" in open(f"{CFG}/config.yaml").read(), "last tenant remembered")

# --- start with -t (new tenant) and -n: connects, saved under the name ---
t = TUI("-t", "ops", "-n", "jump", "keyuser@bastion", "-i", "~/.ssh/k")
ok(t.expect(r'Tenant "ops" does not exist'), "-t new tenant asks")
t.send("y")
ok(t.expect(r"keyuser@bastion:~\$|\$ $", 20), "-t/-n target: logged in")
t.send("exit" + ENTER)
ok(t.expect(r"saved as jump"), "saved under -n name")
ok("name: jump" in hosts("ops"), "ops/jump in hosts.yaml", hosts("ops"))
t.send(CTRL["q"])
ok(t.wait() == 0, "quit")


# --- a command runs once, without the TUI ---
def sx(*args):
    return subprocess.run([SX, *args], stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=40)


r = sx("-t", "global", "bastion", "--", "echo", "SAVED-OK")
ok(r.returncode == 0 and r.stdout == "SAVED-OK\n" and "\x1b" not in r.stdout, "command without a tty: plain output", r)
r = sx("-t", "global", "bast", "--", "exit 7")
ok(r.returncode == 2 and "not a saved host" in r.stderr, "partial name rejected", r)
r = sx("run", "-t", "global", "--regex", "bast.*", "--", "echo MATCH")
ok(r.returncode == 0 and "bastion | MATCH" in r.stdout, "explicit regex selection", r)
r = sx("-t", "global", "target", "--", "true")
ok(r.returncode == 2 and "master password" in r.stderr, "vault host without a tty -> 2", r)
env = dict(os.environ, SX_MASTER=M)
r = subprocess.run([SX, "-t", "global", "target", "--", "echo PW-$((2+2)); env | grep -c SX_MASTER"],
                   stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=40, env=env)
ok(r.returncode == 1 and r.stdout == "PW-4\n0\n", "SX_MASTER: vault host without a tty, not passed on", r)
env["SX_MASTER"] = "wrong"
r = subprocess.run([SX, "-t", "global", "target", "--", "true"],
                   stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=40, env=env)
ok(r.returncode == 2 and "SX_MASTER" in r.stderr, "wrong SX_MASTER -> 2", r)
r = sx("run", "-t", "global", "--json", "bastion", "--", "echo RUN-OK; exit 4")
ok(r.returncode == 4 and '"host": "bastion"' in r.stdout and '"stdout": "RUN-OK\\n"' in r.stdout
   and '"exit": 4' in r.stdout, "sx run --json on one host", r)
y = re.sub(r"(?m)^(\s*)- name: (bastion|target)$", r"\g<0>\n\1  groups: [it]", hosts("global"))
open(f"{CFG}/tenants/global/hosts.yaml", "w").write(y)
env["SX_MASTER"] = M
r = subprocess.run([SX, "run", "-t", "global", "-g", "it", "--", "hostname"],
                   stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=60, env=env)
ok(r.returncode == 0 and re.search(r"(?m)^bastion \| bastion$", r.stdout) and re.search(r"(?m)^target  \| target$", r.stdout),
   "sx run -g: both hosts, the vault one with SX_MASTER", r)
r = subprocess.run([SX, "run", "-t", "global", "--hosts", "target,bastion", "--and", "it",
                    "--diff", "--json", "--", "echo SAME"],
                   stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=60, env=env)
groups = json.loads(r.stdout) if r.returncode == 0 else []
ok(len(groups) == 1 and groups[0]["hosts"] == ["bastion", "target"] and groups[0]["stdout"] == "SAME\n",
   "sx run --diff groups matching results through the bastion", r)
r = subprocess.run([SX, "run", "-t", "global", "-g", "it", "--script", "-", "--ndjson"],
                   input='x=check\necho "$x-$(hostname)"\n', capture_output=True, text=True, timeout=60, env=env)
rows = [json.loads(line) for line in r.stdout.splitlines()] if r.returncode == 0 else []
ok(sorted(row["stdout"] for row in rows) == ["check-bastion\n", "check-target\n"],
   "sx run --script - sends the whole script to both hosts", r)
path = f"{CFG}/tenants/global/hosts.yaml"
forced = re.sub(r"(?m)^( *)- name: target$", r"\g<0>\n\1  options: {RequestTTY: force}", y)
open(path, "w").write(forced)
try:
    r = subprocess.run([SX, "run", "-t", "global", "target", "--", "test -t 0"],
                       stdin=subprocess.DEVNULL, capture_output=True, timeout=40, env=env)
    ok(r.returncode == 0, "target requests a tty through the bastion", r)
    r = subprocess.run([SX, "run", "-t", "global", "--script", "-", "target"],
                       input=b"echo SCRIPT-OK\nexit 7\n", capture_output=True, timeout=40, env=env)
    ok(r.returncode == 7 and r.stdout == b"SCRIPT-OK\n", "script overrides RequestTTY force through the bastion", r)
finally:
    open(path, "w").write(y)
src = HOME + "/cp-src.txt"
open(src, "w").write("CP-DATA\n")
r = subprocess.run([SX, "cp", "-t", "global", src, "target:/tmp/cp.txt"],
                   stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=60, env=env)
ok(r.returncode == 0, "sx cp up to target (jump, vault password)", r)
r = subprocess.run([SX, "cp", "-t", "global", "target:/tmp/cp.txt", HOME + "/cp-back.txt"],
                   stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=60, env=env)
ok(r.returncode == 0 and open(HOME + "/cp-back.txt").read() == "CP-DATA\n", "sx cp back from target", r)
r = sx("cp", "-t", "global", src, "bastion:/nonexistent/dir/x")
ok(r.returncode not in (0, 2), "sx cp: scp's error code", r)


def copy_json(*args):
    result = subprocess.run([SX, "cp", "-t", "global", "--json", *args],
                            stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=60, env=env)
    return result, json.loads(result.stdout) if result.stdout else []


dest = "/tmp/sx group.txt"
r, rows = copy_json("--hosts", "target,bastion", "--verify", src, dest)
ok(r.returncode == 0 and [row["host"] for row in rows] == ["bastion", "target"]
   and all(row["exit"] == 0 and row["verified"] for row in rows), "sx cp group through the bastion", r)

payload = bytes(range(256)) * 257
updated = HOME + "/updated.bin"
open(updated, "wb").write(payload)
remote = "target:" + dest
r, rows = copy_json("--atomic", "--verify", "--backup", "--progress", updated, remote)
ok(r.returncode == 0 and len(rows) == 1 and rows[0]["verified"] and rows[0]["bytes"] == len(payload)
   and rows[0]["sha256"] == hashlib.sha256(payload).hexdigest() and rows[0].get("backup") and r.stderr,
   "sx cp verified upload, remote backup and progress outside JSON", r)
if rows and rows[0].get("backup"):
    saved = HOME + "/saved.txt"
    r, _ = copy_json("--verify", "target:" + rows[0]["backup"], saved)
    ok(r.returncode == 0 and open(saved).read() == "CP-DATA\n", "sx cp remote backup has old data", r)

r, rows = copy_json("--no-clobber", src, remote)
ok(r.returncode != 0 and len(rows) == 1 and rows[0]["exit"] != 0, "sx cp rejects overwrite", r)
back = HOME + "/cp-back.txt"
r, rows = copy_json("--atomic", "--verify", "--backup", remote, back)
ok(r.returncode == 0 and len(rows) == 1 and rows[0]["verified"] and open(back, "rb").read() == payload
   and rows[0].get("backup") and open(rows[0]["backup"]).read() == "CP-DATA\n",
   "sx cp downloads the intact file and preserves the local version", r)

r = sx("-t", "lab", "keyuser@bastion", "-i", "~/.ssh/k", "--", "hostname")
ok(r.returncode == 0 and "bastion" in r.stdout and "keyuser" not in hosts("lab"), "new address runs, not saved", r)
r = sx("-t", "nosuch", "bastion", "--", "true")
ok(r.returncode == 2 and "not found" in r.stderr, "unknown tenant -> 2", r)
t = TUI("-t", "global", "target", "--", "echo", "PW-$((1+1))")
ok(t.expect(r"master password: "), "command with a tty: master asked")
t.send(M + ENTER)
ok(t.expect(r"PW-2", 30), "command on target with the stored password")
ok(t.wait() == 0, "command with a tty exits with its code")

for wrong in (1, 2, 3):
    t = TUI("-t", "global", "target", "--", "echo", "RETRY-$((1+1))")
    prompt = "sx: master password: "
    expected = prompt
    ok(t.expect(re.escape(prompt)), "command prompts for the master password")
    for attempt in range(1, min(wrong, 2) + 1):
        t.send("wrong-master-xyz" + ENTER)
        retry = f"sx: wrong master password, attempts left: {3 - attempt}"
        ok(t.expect(re.escape(retry) + r"\r?\n" + re.escape(prompt)), retry)
        expected += "\n" + retry + "\n" + prompt
    if wrong == 3:
        t.send("wrong-master-xyz" + ENTER)
        result, status = "sx: wrong master password", 2
    else:
        t.send(M + ENTER)
        result, status = "RETRY-2", 0
    ok(t.expect(re.escape(result) + r"\r?\n", 30), f"command result (wrong attempts: {wrong})")
    ok(t.wait() == status, f"command exits {status} (wrong attempts: {wrong})")
    t.drain()
    os.close(t.fd)
    ok(t.raw.replace("\r\n", "\n") == expected + "\n" + result + "\n",
       f"exact prompts and hidden input (wrong attempts: {wrong})")

y = hosts("global").replace("jump: bastion", "preset: vpn")
y += "\ndefaults: {user: keyuser}\npresets:\n  vpn: {jump: bastion}\n  direct: {direct: true}\n"
open(f"{CFG}/tenants/global/hosts.yaml", "w").write(y)
r = subprocess.run([SX, "run", "-t", "global", "target", "--", "hostname"],
                   stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=40, env=env)
ok(r.returncode == 0 and r.stdout.strip() == "target", "saved preset through bastion", r)
r = subprocess.run([SX, "cp", "-t", "global", "--preset", "vpn", "target:/tmp/cp.txt", HOME + "/preset.txt"],
                   stdin=subprocess.DEVNULL, capture_output=True, text=True, timeout=40, env=env)
ok(r.returncode == 0 and open(HOME + "/preset.txt").read() == "CP-DATA\n", "preset with scp", r)
r = sx("-t", "global", "--preset", "direct", "bastion", "--", "whoami")
ok(r.returncode == 0 and r.stdout.strip() == "keyuser", "one-off direct preset", r)

ok(not leaks(PW) and not leaks(M), "no secrets left on disk", leaks(PW) + leaks(M))
print("FAILED: %d" % fails if fails else "ALL PASSED", flush=True)
raise SystemExit(1 if fails else 0)
