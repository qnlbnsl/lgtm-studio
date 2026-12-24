#!/usr/bin/env python3
"""Build the product after removing the temporary Go process integrations."""
import os
from pathlib import Path
import re
import shutil
import subprocess
import tempfile

root = Path(__file__).resolve().parents[3]
with tempfile.TemporaryDirectory(prefix="lgtm-debug-removal-") as folder:
    copy = Path(folder)
    for name in ("go.mod", "go.sum"):
        shutil.copy2(root / name, copy / name)
    for name in ("src/runner", "src/server", "src/contracts", "src/internal", "third_party", "tools/ui-capture"):
        shutil.copytree(root / name, copy / name, ignore=shutil.ignore_patterns("node_modules"))
    for name in (
        "src/internal/debuglog",
        "src/server/internal/diagnostics",
        "src/server/cmd/lgtm-log-collector",
        "src/server/cmd/lgtm-log-capture",
    ):
        shutil.rmtree(copy / name)
    for name in ("runner", "server"):
        for path in (copy / "src" / name).rglob("debug_shipping*.go"):
            path.unlink()
    for name in ("runner", "server"):
        path = copy / "src" / name / "cmd" / ("lgtm-" + name) / "main.go"
        text, count = re.subn(
            r"\t// Temporary debug installation\..*?\tdefer closeDebug\(\)\n",
            "", path.read_text(), flags=re.S,
        )
        assert count == 1, "The removable command installation changed."
        text = text.replace("\topts.Stderr = stderr\n", "")
        path.write_text(text)
    for relative in (
        "src/runner/internal/app/runner.go",
        "src/runner/runnertest/runnertest.go",
        "src/runner/internal/agents/runner.go",
        "src/runner/internal/agents/keeper_client.go",
    ):
        path = copy / relative
        lines = path.read_text().splitlines(keepends=True)
        text = "".join(line for line in lines if not any(marker in line for marker in (
            "DebugOutput", "r.debugOutput(event)", "debugObserver(",
        )))
        if relative in ("src/runner/internal/app/runner.go", "src/runner/runnertest/runnertest.go"):
            text = "".join(line for line in text.splitlines(keepends=True) if "linkv1 " not in line)
        path.write_text(text)
    commands = ["./src/server/...", "./src/runner/..."]
    subprocess.run(["go", "build", *commands], cwd=copy, check=True)
    env = dict(os.environ, GOOS="darwin", GOARCH="arm64", CGO_ENABLED="0")
    subprocess.run(["go", "build", *commands], cwd=copy, env=env, check=True)
print("Removability passed: the server and runner build on Linux and Apple silicon without debug modules.")
