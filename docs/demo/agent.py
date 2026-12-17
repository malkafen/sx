"""Scripted demo agent with a read-only Unison feed and its own sx CLI."""

import json
import os
from pathlib import Path
import re
import subprocess
import time
import urllib.error
import urllib.request


def status(message, *, clear=True):
    if clear:
        print("\033[2J\033[H", end="")
    print(f"\033[1;32mDemo agent\033[0m   {message}")


def run(*args):
    print("\n\033[1;34m$\033[0m ", end="")
    for char in " ".join(args):
        print(char, end="", flush=True)
        time.sleep(0.045)
    print()
    subprocess.run(args, stdin=subprocess.DEVNULL, check=True)


os.chdir("/tmp")
status("Waiting for a shared pane...")
with open("/tmp/clipboard") as clipboard:
    link = clipboard.read().split()[-1]
address = re.fullmatch(r"(http://127\.0\.0\.1:\d+/)([\w-]+)/", link)
if not address:
    raise SystemExit("Unexpected share address")
visible = address[1] + "•" * len(address[2]) + "/"
if visible != Path("/tmp/visible-link").read_text():
    raise SystemExit("The masked link does not match the clipboard")
message = f"\033[2J\033[H\033[1;34mYou\033[0m   Read this pane on web3:\n      {visible}"
print(message)
input("\nPress Enter to send the link to the demo agent ")
client = urllib.request.build_opener(urllib.request.ProxyHandler({}))


def observe():
    while True:
        try:
            with client.open(link + "screen", timeout=2) as response:
                pane = json.load(response)
        except urllib.error.HTTPError as error:
            if error.code != 423:
                raise
            yield None
        except urllib.error.URLError as error:
            if isinstance(error.reason, ConnectionRefusedError):
                return
            raise
        else:
            if pane["host"] != "web3" or "private note" in str(pane["lines"]):
                raise SystemExit("Unexpected pane content")
            yield pane["lines"]
        time.sleep(0.2)


feed = observe()
version = next(line for line in next(feed) if re.fullmatch(r"\d+\.\d+\.\d+", line))
print(message)
status("Link received · reading web3 · read-only", clear=False)
print(f"I see version {version}. Can you show me deploy.log?")
lines = next(rows for rows in feed if rows and any("Rollback complete" in row for row in rows))
failure = next(line.split()[0] for line in lines if "Health check failed" in line)
rollback = next(line.split()[0] for line in lines if "Rollback complete" in line)
time.sleep(0.35)
status("Reading deploy.log on web3 · read-only")
print(f"\n{failure} failed its health check. web3 rolled back to {rollback}.")

next(rows for rows in feed if rows is None)
status("Sharing paused")
print("\nAccess denied (HTTP 423). I can’t see new output.")
resumed = next(rows for rows in feed if rows is not None)
hidden = next(row for row in resumed if row == "[hidden: sharing was paused]")
status("Connected again · read-only")
print(f"\nWhat I see on web3:\n{hidden}")
public = next(row for rows in feed if rows for row in rows if row == "public note")
print(public, end="", flush=True)
for _ in feed:
    pass
status("Sharing stopped · link closed")
print()
if input("Compare the web servers and save the log? [y/N] ") != "y":
    raise SystemExit(1)
status("Running commands from the local shell")
run("sx", "run", "-g", "web", "--diff", "--", "cat", "VERSION")
time.sleep(1.85)
run("sx", "cp", "web3:deploy.log", "./web3.log")
log = Path("web3.log").read_text()
if not all(line in lines for line in log.splitlines()) or "Rollback complete" not in log:
    raise SystemExit("Unexpected log contents")
status("Saved web3.log locally", clear=False)
Path("/tmp/demo-ok").touch()
time.sleep(20)
