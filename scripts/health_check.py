"""Opt-in private health report. Run after the maintainer standards tests."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import subprocess
import sys

ROOT = Path(__file__).resolve().parents[1]
PINS = {
    "registry.json": "f7d5ebdc1695c022e3cda1079fd5e54e0b8c47249aff21b20edfc1e9573d71e0",
    "standards-index-linux-amd64": "33b7fb9d7244608024a2dad3e9b2b789294b337e330a4e27fc76ff3f89fd97e2",
    "standards-index-windows-amd64.exe": "3ea6ba60bdcf017452b945c27db57b6658deeb37de3195c2a44ba6692108c4dd",
}


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("output", type=Path)
    parser.add_argument("--baseline", type=Path)
    args = parser.parse_args()
    out = args.output.resolve()
    if out.is_relative_to(ROOT):
        parser.error("choose a private directory outside the checkout")
    release = Path(os.environ["GO_STANDARDS"]).resolve(strict=True).parent
    runner = Path(os.environ["GO_STANDARDS_RUNNER"]).resolve(strict=True).with_name("health.py")
    tools = Path(os.environ["GO_STANDARDS_TOOLS"]).resolve(strict=True)
    registry = release / "registry.json"
    index = release / ("standards-index-windows-amd64.exe" if os.name == "nt"
                       else "standards-index-linux-amd64")
    for asset in (registry, index):
        if hashlib.sha256(asset.read_bytes()).hexdigest() != PINS[asset.name]:
            parser.error(f"unexpected v0.6.0 digest for {asset.name}")

    os.environ.update(CGO_ENABLED="0", GOWORK="off", GOPROXY="off")
    out.mkdir(mode=0o700, parents=True, exist_ok=False)
    profile = out / "coverage.out"
    subprocess.run(["go", "test", "-count=1", "-coverprofile", profile, "./..."],
                   cwd=ROOT, check=True)
    # Package-specific restrictions stay in the local policy. No library
    # package should depend on the executable example or the private scanner.
    manifest = out / "manifest.json"
    manifest.write_text(json.dumps([dict(
        root=str(ROOT), policy=str(ROOT / ".go-standards.json"), profile=str(profile),
        forbid=["github.com/marcuoli/go-progress/examples/demo",
                "github.com/marcuoli/go-standards"],
    )]), encoding="utf-8")
    cmd = [sys.executable, "-B", runner, manifest, "--registry", registry,
           "--index", index, "--tools", tools, "--sarif", out / "health.sarif"]
    if args.baseline:
        cmd.extend(["--baseline", args.baseline.resolve(strict=True)])
    with (out / "health.json").open("xb") as report:
        return subprocess.run(cmd, cwd=ROOT, stdout=report).returncode


if __name__ == "__main__":
    try:
        sys.exit(main())
    except (OSError, KeyError, subprocess.CalledProcessError) as exc:
        print(f"incomplete health scan: {exc}", file=sys.stderr)
        sys.exit(2)
