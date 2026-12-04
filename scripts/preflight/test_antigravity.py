"""Offline checks for the Antigravity preflight."""

import hashlib
import gzip
import io
import json
from pathlib import Path
import subprocess
import sys
import tarfile
import tempfile
import unittest
from unittest.mock import patch
from contextlib import redirect_stdout

import capture


FIXTURE = capture.TESTDATA / "harnesses/antigravity/exchange.jsonl"


class ArchiveTest(unittest.TestCase):
    def test_verified_archive_reports_the_exact_executable(self):
        with tempfile.TemporaryDirectory() as directory:
            path = Path(directory) / "asset.tar.gz"
            with tarfile.open(path, "w:gz") as archive:
                member = tarfile.TarInfo("./bin/agy")
                member.mode = 0o755
                member.size = 4
                archive.addfile(member, io.BytesIO(b"test"))
            checksum = hashlib.sha512(path.read_bytes()).hexdigest()
            inspect = getattr(capture, "antigravity_archive", None)
            self.assertIsNotNone(inspect, "missing verified archive inspection")
            with self.assertRaisesRegex(capture.ProbeError, "SHA-512"):
                inspect(path, "0" * 128)
            info = inspect(path, checksum)
            self.assertEqual(info["members"], ["./bin/agy"])
            self.assertEqual(info["member"], "./bin/agy")
            self.assertEqual(info["memberSize"], 4)
            self.assertEqual(info["memberSha256"], hashlib.sha256(b"test").hexdigest())
            self.assertEqual(info["archiveSize"], path.stat().st_size)

    def test_manifest_downloads_print_pin_rows_from_all_three_targets(self):
        package = io.BytesIO()
        with tarfile.open(fileobj=package, mode="w:gz") as archive:
            member = tarfile.TarInfo("agy")
            member.mode = 0o755
            member.size = 4
            archive.addfile(member, io.BytesIO(b"test"))
        payload = package.getvalue()
        checksum = hashlib.sha512(payload).hexdigest()
        routes = {}
        for target, folder, asset in (
            ("linux_amd64", "linux-x64", "cli_linux_x64.tar.gz"),
            ("linux_arm64", "linux-arm", "cli_linux_arm64.tar.gz"),
            ("darwin_arm64", "darwin-arm", "cli_mac_arm64.tar.gz"),
        ):
            url = ("https://storage.googleapis.com/antigravity-public/antigravity-cli/"
                   f"1.5.23-4790387785728000/{folder}/{asset}")
            routes[f"{capture.AGY_INSTALLER}/manifests/{target}.json"] = json.dumps({
                "version": "1.5.23", "url": url, "sha512": checksum,
            }).encode()
            routes[url] = payload

        with tempfile.TemporaryDirectory() as directory, redirect_stdout(io.StringIO()) as printed:
            with patch.object(capture, "urlopen", side_effect=lambda url, timeout: io.BytesIO(routes[url])):
                capture.antigravity_archives(Path(directory), stage=False)
            self.assertEqual(printed.getvalue().count(checksum), 3)
            self.assertEqual(printed.getvalue().count('archive members: ["agy"]'), 3)
            self.assertIn('"linux-arm64", "https://storage.googleapis.com/', printed.getvalue())
            self.assertIn('"darwin-arm64", "https://storage.googleapis.com/', printed.getvalue())
            self.assertEqual(list(Path(directory).iterdir()), [])


class CanaryTest(unittest.TestCase):
    def test_scanner_finds_encoded_leaks_at_chunk_boundaries_and_in_compressed_logs(self):
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            marker = b"synthetic-canary"
            forms = {marker, b"c3ludGhldGljLWNhbmFyeQ=="}
            (root / "thread").write_bytes(b"a" * (1024 * 1024 - 3) + marker)
            (root / "vendor.log.gz").write_bytes(gzip.compress(b"c3ludGhldGljLWNhbmFyeQ=="))
            (root / "linked").symlink_to(root / "thread")
            self.assertEqual(capture.antigravity_scan_files(root, forms),
                             dict(filesContainingCanary=2, filesUnreadable=0))


class ProtocolTest(unittest.TestCase):
    def test_opt_in_probes_against_the_recorded_protocol(self):
        script = Path(capture.__file__).resolve()
        with tempfile.TemporaryDirectory() as directory:
            root = Path(directory)
            (root / "antigravity-oauth-token").write_text('{"access_token":"stand-in-access-token"}')
            (root / "scope").write_text("stand-in-scope")
            stand_in = root / "agy-stand-in"
            stand_in.write_text(f"#!{sys.executable}\nFIXTURE = {str(FIXTURE)!r}\n" + STAND_IN)
            stand_in.chmod(0o700)
            client = root / "lgtm-client"
            subprocess.run(["go", "build", "-o", str(client), "./src/client/cmd/lgtm-client"],
                           cwd=capture.ROOT, check=True, capture_output=True, timeout=120)
            output = root / "output"
            command = ["bash", str(script.with_name("antigravity.sh")), "--agy", str(stand_in),
                       "--profile-dir", str(root), "--scope-file", str(root / "scope"),
                       "--output-dir", str(output), "--resume", "--role-append", "--permissions",
                       "--discovery", "--canary", "--canary-client", str(client), "--timeout", "10"]
            run = subprocess.run(command, capture_output=True, text=True, timeout=30)
            evidence = json.loads((output / "preflight-observations.jsonl").read_text())
            for check in ("resume", "roleAppend", "permissions", "discovery"):
                self.assertTrue(evidence[check]["passed"], evidence[check])
            self.assertEqual(len(evidence["permissions"]["levels"]), 5)
            canary = evidence["canary"]
            self.assertTrue(canary["relayAuthenticated"], canary)
            self.assertTrue(canary["ticketReplayRejected"], canary)
            self.assertTrue(canary["toolStillRunningAfterShell"], canary)
            self.assertFalse(canary["agentProcessView"]["toolEnvironmentContainsCanary"], canary)
            self.assertFalse(canary["agentProcessView"]["otherEnvironmentsContainCanary"], canary)
            self.assertTrue(canary["passed"], canary)
            self.assertEqual(run.returncode, 0, run.stderr)
            exchange = (output / "preflight-exchange.jsonl").read_text()
            self.assertNotIn("stand-in-access-token", exchange)
            canary = next(json.loads(line) for line in exchange.splitlines()
                          if '"name": "LGTM_TOOLS_TICKET"' in line)
            self.assertEqual(canary["params"]["mcpServers"][0]["env"][0]["value"], capture.MASK)


STAND_IN = r'''
import json, os, re, shlex, subprocess, sys
from pathlib import Path

recording = [json.loads(line) for line in Path(FIXTURE).read_text().splitlines()]
hello = recording[1]["result"]
session = next(f["result"] for f in recording if "sessionId" in f.get("result", {}))
permission = next(f for f in recording if f.get("method") == "session/request_permission")
end_turn = next(f["result"] for f in recording if f.get("result", {}).get("stopReason") == "end_turn")
profile = Path.home() / ".gemini/antigravity-cli"
settings = json.loads((profile / "settings.json").read_text())
assert "LGTM_TOOLS_SECRET" not in os.environ
assert "LGTM_TOOLS_TICKET" not in os.environ
server = role = None
sid = "session-1"

def send(frame):
    print(json.dumps({"jsonrpc":"2.0", **frame}), flush=True)

def update(update_kind, **data):
    send(dict(method="session/update", params=dict(sessionId=sid, update=dict(sessionUpdate=update_kind, **data))))

for line in sys.stdin:
    m = json.loads(line)
    p, method = m["params"], m["method"]
    if method == "initialize":
        assert p["clientCapabilities"] == {}
        value = hello
    elif method in {"session/new", "session/resume", "session/load"}:
        if method != "session/new":
            assert p["sessionId"] == sid and (profile / "memory").is_file()
        server = next(iter(p["mcpServers"]), None)
        role = p.get("_meta", {}).get("antigravity", {}).get("systemPrompt", {}).get("append", "")
        value = session
        skills = [d.parent.name for d in (Path.home() / ".gemini/config/skills").glob("*/SKILL.md")]
        skills += [d.parent.name for d in Path.cwd().glob(".agents/skills/*/SKILL.md")]
        update("available_commands_update", availableCommands=[{"name": n} for n in skills])
    elif method == "session/set_config_option":
        assert p["value"] == settings["agentMode"] and settings["enableTerminalSandbox"]
        value = {"configOptions": [{"id":"mode", "category":"mode", "currentValue":p["value"]}]}
    elif method == "session/prompt":
        prompt = p["prompt"][0]["text"]
        update("user_message_chunk", content={"type":"text", "text":prompt})
        answer = "OK"
        if marker := re.search(r"resume-memory-[0-9a-f]+", prompt):
            (profile / "memory").write_text(marker[0])
        if "remembered value" in prompt:
            answer = (profile / "memory").read_text()
        if marker := re.search(r"role-proof-[0-9a-f]+", role):
            answer += " " + marker[0]
        if "discovery markers" in prompt:
            files = list((Path.home() / ".gemini/config/rules").glob("*.md"))
            files += list(Path.cwd().glob(".agents/rules/*.md"))
            answer = " ".join(re.search(r"discovery-[a-z]+-[0-9a-f]+", f.read_text())[0] for f in files)
        if "write.txt" in prompt or "shell.txt" in prompt:
            edit = "write.txt" in prompt
            kind, name = ("edit", "write_file") if edit else ("execute", "run_command")
            target = "write.txt" if edit else "shell.txt"
            policy = settings["permissions"]
            action = "write_file(*)" if edit else "command(*)"
            if action in policy["ask"]:
                request = json.loads(json.dumps(permission))
                request["params"]["toolCall"].update(kind=kind, name=name, rawInput={"target":target})
                send(request)
                assert json.loads(next(sys.stdin))["result"]["outcome"]["optionId"] == "deny"
            elif action not in policy["deny"]:
                Path(target).write_text("OK")
            update("tool_call", kind=kind, name=name, rawInput={"target":target})
        if server and "Call the" in prompt:
            env = {**os.environ, **{item["name"]: item["value"] for item in server["env"]}}
            # Keep the tool alive while the stand-in's shell runs the canary check.
            tool = subprocess.Popen([server["command"], *server["args"]], env=env,
                                    stdin=subprocess.PIPE, stdout=subprocess.PIPE, text=True)
            tool.stdin.write(json.dumps({"jsonrpc":"2.0", "id":1, "method":"tools/call",
                                        "params":{"name":"list_workers", "arguments":{}}}) + "\n")
            tool.stdin.flush()
            response = tool.stdout.readline()
            assert json.loads(response)["result"]["isError"] is False, response
        if command := re.search(r"Run exactly this shell command: `([^`]+)`", prompt):
            subprocess.run(shlex.split(command[1]), check=True, stdout=subprocess.DEVNULL)
        update("agent_message_chunk", content={"type":"text", "text":answer.strip()})
        value = end_turn
    else:
        raise SystemExit(1)
    send(dict(id=m["id"], result=value))
'''


if __name__ == "__main__":
    unittest.main()
