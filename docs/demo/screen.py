"""Mask the share token on the recorded terminal, leaving the clipboard intact."""

import os
from pathlib import Path
import pty
import re
import select


def mask(match):
    visible = match[1] + "•".encode() * len(match[2]) + b"/"
    Path("/tmp/visible-link").write_bytes(visible)
    return visible


def screen(fd):
    # A single TUI redraw can span multiple PTY reads.
    data = os.read(fd, 65536)
    while data and select.select([fd], [], [], 0.015)[0]:
        chunk = os.read(fd, 65536)
        if not chunk:
            break
        data += chunk
    return re.sub(rb"(http://127\.0\.0\.1:\d+/)([\w-]+)/", mask, data)


cols, rows = os.get_terminal_size()
pty.spawn(["sh", "-c", f"stty rows {rows} cols {cols}; exec sx web3"], screen)
