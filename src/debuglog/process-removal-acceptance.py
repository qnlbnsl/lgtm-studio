#!/usr/bin/env python3
"""Build the product after removing the temporary Go process integrations."""
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

root = Path(__file__).resolve().parents[2]
with tempfile.TemporaryDirectory(prefix="lgtm-debug-removal-") as folder:
    copy = Path(folder)
    for name in ("go.mod", "go.sum"):
        shutil.copy2(root / name, copy / name)
    for name in ("client", "server", "contracts", "screening"):
        shutil.copytree(root / "src" / name, copy / "src" / name)
    for name in ("client", "server"):
        for path in (copy / "src" / name).rglob("debug_shipping*.go"):
            path.unlink()
    for name in ("client", "server"):
        path = copy / "src" / name / "cmd" / ("lgtm-" + name) / "main.go"
        text, count = re.subn(
            r"\t// Temporary debug installation\..*?\tdefer closeDebug\(\)\n",
            "", path.read_text(), flags=re.S,
        )
        assert count == 1, "The removable command installation changed."
        text = text.replace("\topts.Stderr = stderr\n", "")
        path.write_text(text)
    for relative in (
        "src/client/internal/app/client.go",
        "src/client/clienttest/clienttest.go",
        "src/client/internal/runner/runner.go",
        "src/client/internal/runner/keeper_client.go",
    ):
        path = copy / relative
        lines = path.read_text().splitlines(keepends=True)
        text = "".join(line for line in lines if not any(marker in line for marker in (
            "DebugOutput", "r.debugOutput(event)", "debugObserver(",
        )))
        if relative in ("src/client/internal/app/client.go", "src/client/clienttest/clienttest.go"):
            text = "".join(line for line in text.splitlines(keepends=True) if "linkv1 " not in line)
        path.write_text(text)
    commands = ["./src/server/...", "./src/client/..."]
    subprocess.run(["go", "build", *commands], cwd=copy, check=True)
    env = dict(os.environ, GOOS="darwin", GOARCH="arm64", CGO_ENABLED="0")
    subprocess.run(["go", "build", *commands], cwd=copy, env=env, check=True)
print("Removability passed: the server and client build on Linux and Apple silicon without debug modules.")
