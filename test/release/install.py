"""Run with Python 3 after go test ./... has cached the module dependencies."""

import json
import os
from pathlib import Path
import subprocess
import tempfile
import zipfile


ROOT = Path(__file__).resolve().parents[2]
MODULE = "github.com/malkafen/sx"
VERSION = "v0.0.0-install-test"


def package(proxy):
    target = proxy / MODULE / "@v"
    target.mkdir(parents=True)
    info = {"Version": VERSION, "Time": "2026-01-01T00:00:00Z"}
    (target / f"{VERSION}.info").write_text(json.dumps(info))
    (target / f"{VERSION}.mod").write_bytes((ROOT / "go.mod").read_bytes())
    (target / "list").write_text(VERSION + "\n")
    with zipfile.ZipFile(target / f"{VERSION}.zip", "w") as archive:
        files = ["go.mod", "go.sum"]
        for folder in ("cmd", "internal"):
            files.extend(p.relative_to(ROOT) for p in (ROOT / folder).rglob("*.go"))
        for path in files:
            archive.write(ROOT / path, f"{MODULE}@{VERSION}/{path}")


def verify(work):
    proxy = work / "proxy"
    package(proxy)
    # An install outside the module ignores go.sum. Use only the local cache
    # populated by go test, with no toolchain or checksum database downloads.
    env = dict(os.environ, GOTOOLCHAIN="local", GOPROXY="off", GONOPROXY="none", GOSUMDB="off")
    cache = subprocess.check_output(["go", "env", "GOMODCACHE"], env=env, text=True).strip()
    deps = (Path(cache) / "cache" / "download").as_uri()
    env.update(GOPROXY=f"{proxy.as_uri()},{deps}", GOMODCACHE=str(work / "modules"),
               GOBIN=str(work))
    binary = work / "sx"
    for flags, expected in [([], VERSION), (["-ldflags=-X main.version=custom"], "custom")]:
        subprocess.run(["go", "install", *flags, f"{MODULE}/cmd/sx@{VERSION}"],
                       env=env, cwd=work, check=True)
        metadata = subprocess.check_output(["go", "version", "-m", binary], env=env, text=True)
        if f"mod\t{MODULE}\t{VERSION}\t" not in metadata:
            raise RuntimeError("missing module version")
        for flag in ("-v", "--version"):
            actual = subprocess.check_output([binary, flag], text=True).strip()
            if actual != f"sx {expected}":
                raise RuntimeError(f"{flag}: {actual}, expected sx {expected}")


if __name__ == "__main__":
    with tempfile.TemporaryDirectory() as directory:
        verify(Path(directory).resolve())
