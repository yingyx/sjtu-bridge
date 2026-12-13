"""Build all four clients and exercise the same temporary Broker, offline.

Run after npm ci in sdk/typescript and cargo fetch --locked in sdk/rust.
No installed sjtu executable, connection file or campus account is used.
"""

import os
import shutil
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
TS = ROOT / "sdk/typescript"
RUST = ROOT / "sdk/rust"


def main():
    exe = ROOT / "bin" / ("sjtu-sdk-check.exe" if os.name == "nt" else "sjtu-sdk-check")
    exe.parent.mkdir(parents=True, exist_ok=True)
    npm = shutil.which("npm.cmd" if os.name == "nt" else "npm")
    if not npm:
        raise SystemExit("Install Node.js with npm first")
    subprocess.run([npm, "run", "build"], cwd=TS, check=True)
    subprocess.run(["cargo", "test", "--locked", "--offline", "--no-run"], cwd=RUST, check=True)
    subprocess.run(
        ["go", "build", "-mod=readonly", "-trimpath", "-o", exe, "./cmd/sjtu"], cwd=ROOT, check=True
    )
    relay = exe.with_name("sjtu-mcp-check" + exe.suffix)
    subprocess.run(
        ["go", "build", "-mod=readonly", "-trimpath", "-o", relay, "./cmd/sjtu-mcp"], cwd=ROOT, check=True
    )
    env = dict(
        os.environ,
        SJTU_BRIDGE_TEST_EXE=str(exe),
        SJTU_BRIDGE_TEST_PYTHON=sys.executable,
        SJTU_BRIDGE_TEST_MCP=str(relay),
    )
    env.pop("SJTU_BRIDGE_TEST_CONNECTION", None)
    subprocess.run(
        ["go", "test", "-count=1", "-timeout=240s", "-v", "-run", "^TestPolyglotSDK$", "./client"],
        cwd=ROOT,
        env=env,
        check=True,
    )


if __name__ == "__main__":
    main()
