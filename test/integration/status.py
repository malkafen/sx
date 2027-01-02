"""Read status text from the final cells of each PTY frame."""

import re
import subprocess
import time


def expect_status(tui, pat, timeout=20):
    # An incremental redraw can leave the last letter from an earlier frame.
    end = time.monotonic() + timeout
    screen = ""
    while time.monotonic() < end:
        changed = tui._read()
        if changed is None:
            break
        if not changed:
            continue
        screen = subprocess.check_output(["/sx/it-screen"], input=tui.raw.encode()).decode()
        if re.search(pat, screen):
            tui.buf = ""
            return True
    print("   expect %r timed out; screen: %r" % (pat, screen[-600:]))
    return False
