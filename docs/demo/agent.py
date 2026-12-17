"""Scripted demo agent with a read-only Unison feed and its own sx CLI."""

import json
import os
from pathlib import Path
import re
import subprocess
import time
import urllib.request


def status(message):
    print(f"\033[1;32mDemo agent\033[0m   {message}")


def run(*args):
    print("\n\033[1;34m$\033[0m ", end="")
    for char in " ".join(args):
        print(char, end="", flush=True)
        time.sleep(0.045)
    print()
    subprocess.run(args, stdin=subprocess.DEVNULL, check=True)


os.chdir("/tmp")
print("\033[2J\033[H", end="")
status("Waiting for a shared pane...")
with open("/tmp/clipboard") as clipboard:
    link = clipboard.read().split()[-1]
if not re.fullmatch(r"http://127\.0\.0\.1:\d+/[\w-]+/", link):
    raise SystemExit("Unexpected share address")
client = urllib.request.build_opener(urllib.request.ProxyHandler({}))
with client.open(link + "screen", timeout=2) as response:
    pane = json.load(response)
if pane["host"] != "web3":
    raise SystemExit("Wrong pane")
lines = pane["lines"]
failure = next(line.split()[0] for line in lines if "Health check failed" in line)
rollback = next(line.split()[0] for line in lines if "Rollback complete" in line)
print("\033[2J\033[H", end="")
status("Reading web3 via Unison...")
time.sleep(1.1)
print(f"\n{failure} failed its health check. web3 rolled back to {rollback}.")
time.sleep(0.6)
if input("Compare the web servers and save the log? [y/N] ") != "y":
    raise SystemExit(1)
print("\033[2J\033[H", end="")
status("Running commands from the local shell")
run("sx", "run", "-g", "web", "--diff", "--", "cat", "VERSION")
time.sleep(2.1)
run("sx", "cp", "web3:deploy.log", "./web3.log")
log = Path("web3.log").read_text()
if not all(line in lines for line in log.splitlines()) or "Rollback complete" not in log:
    raise SystemExit("Unexpected log contents")
status("Saved web3.log locally")
Path("/tmp/demo-ok").touch()
time.sleep(20)
