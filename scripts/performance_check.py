"""Capture focused timings and review module-wide source using private tools."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys
import time

from health_check import ROOT, PINS


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path)
    parser.add_argument("--host", required=True)
    parser.add_argument("--baseline", action="append", default=[])
    parser.add_argument("--peer", action="append", default=[])
    parser.add_argument("--benchmark", type=Path)
    parser.add_argument("--profile", action="append", default=[], metavar="NAME=FILE")
    args = parser.parse_args()
    out = args.output.resolve()
    if out.is_relative_to(ROOT):
        parser.error("choose an external private output directory")
    os.chdir(ROOT)
    os.environ.update(CGO_ENABLED="0", GOWORK="off", GOPROXY="off", GOMAXPROCS="1")
    release = Path(os.environ["GO_STANDARDS"]).resolve(strict=True).parent
    runner = Path(os.environ["GO_STANDARDS_RUNNER"]).resolve(strict=True).with_name("performance.py")
    registry = release / "registry.json"
    index = release / ("standards-index-windows-amd64.exe" if os.name == "nt"
                       else "standards-index-linux-amd64")
    for asset in (registry, index):
        if hashlib.sha256(asset.read_bytes()).hexdigest() != PINS[asset.name]:
            parser.error(f"unexpected digest for {asset.name}")
    if subprocess.check_output(["git", "status", "--porcelain"]):
        parser.error("commit changes before recording timings")
    revision = subprocess.check_output(["git", "rev-parse", "HEAD"], text=True).strip()
    env = json.loads(subprocess.check_output(["go", "env", "-json", "GOOS", "GOARCH", "GOVERSION", "GOFLAGS"]))
    module = subprocess.check_output(["go", "list", "-m"], text=True).strip()
    flags = ["-json", "-count=1", "-p=1", "-parallel=1", "-run", "^TestStandards$"]
    settings = dict(module=module, platform=env["GOOS"] + "/" + env["GOARCH"],
                    go=env["GOVERSION"], host=args.host, category="standards",
                    cache="warm", race=False, selection=".",
                    flags=" ".join(flags + [env["GOFLAGS"], "GOMAXPROCS=1 CGO_ENABLED=0 -args -standards"]))
    data = dict(revision=revision, settings=settings, runs=[], gate=[],
                source=dict(root=str(ROOT), registry=str(registry), index=str(index),
                            registrySHA256=PINS[registry.name], indexSHA256=PINS[index.name]),
                budgets=dict(packages={module: 15}, categories={"standards": 30}))
    if args.benchmark:
        data["benchmarks"] = str(args.benchmark.resolve(strict=True))
    for spec in args.profile:
        key, sep, path = spec.partition("=")
        if not sep or key in data.setdefault("profiles", {}):
            parser.error("expected distinct NAME=FILE profiles")
        data["profiles"][key] = str(Path(path).resolve(strict=True))

    out.mkdir(mode=0o700, parents=True, exist_ok=False)
    failed = 0
    for i in range(2):
        events = out / f"{i}.jsonl"
        with events.open("xb") as stdout, (out / f"{i}.stderr").open("xb") as stderr:
            start = time.monotonic()
            result = subprocess.run(["go", "test", *flags, ".", "-args", "-standards"],
                                    stdout=stdout, stderr=stderr)
            elapsed = time.monotonic() - start
        (out / f"{i}.status").write_text(str(result.returncode), encoding="ascii")
        failed = failed or result.returncode
        data["runs"].append(dict(events=str(events), wallSeconds=elapsed))
    manifest = out / "manifest.json"
    manifest.write_text(json.dumps(data), encoding="utf-8")
    cmd = [sys.executable, "-B", runner, manifest, "--out", out / "report"]
    for option, paths in (("--baseline", args.baseline), ("--peer", args.peer)):
        for path in paths:
            cmd.extend([option, path])
    status = subprocess.run(cmd).returncode
    return failed or status


if __name__ == "__main__":
    sys.exit(main())
