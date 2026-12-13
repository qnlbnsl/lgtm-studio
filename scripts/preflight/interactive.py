"""Prove the native lifecycle of the interactive run mode with the pinned Claude Code program.

The preflight runs the companion program of the pinned Agent Client Protocol (ACP) adapter under a
pseudo-terminal in a disposable home folder. It observes, in four phases, that a session can be
created with a chosen identifier, initialised without a dialog, given a prompt, detected idle,
recovered after the keeper's process is killed, handed back to the ACP adapter, and taken over from
the ACP adapter on the same session. The masked observations are written under
src/client/internal/runner/testdata/interactive/claude/, where a Go test of the runner reads them.

Codex is not run here: the repository holds no OpenAI key, so its native preflight needs the
owner's sign-in.
"""

import argparse
import fcntl
import json
import os
from pathlib import Path
import platform
import pty
import re
import select
import signal
import struct
import sys
import tarfile
import tempfile
import termios
import time
from urllib.request import urlopen
import uuid

import capture


FIXTURES = capture.TESTDATA / "interactive/claude"
ROWS, COLUMNS = 40, 120
HOOK_EVENTS = ("SessionStart", "UserPromptSubmit", "Stop", "StopFailure", "SessionEnd")
IDLE_EVENTS = {"Stop", "StopFailure"}
# The program reads its key from this variable through apiKeyHelper. It never sees
# ANTHROPIC_API_KEY, so it asks no question about a key in its environment, and no part of the
# key is written into the disposable profile.
KEY_VARIABLE = "LGTM_PREFLIGHT_KEY"
HOOKS_VARIABLE = "LGTM_PREFLIGHT_HOOKS"
PROMPTS = {
    "native-start": "Reply with exactly the single word PLUM",
    "recovery": "Reply with exactly the single word FIG",
    "give-back": "Reply with exactly the single word PEAR",
    "acp-start": "Reply with exactly the single word LIME",
    "take-over": "Reply with exactly the single word KIWI",
}
ANSI = re.compile(r"\x1b\[[0-9;?<>=]*[ -/]*[@-~]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)|\x1b[()][A-Z0-9]|\x1b[=>78DEHMc]")


def screen_text(data):
    """Return the printable text of terminal output, with control sequences removed."""
    text = ANSI.sub(" ", data.decode(errors="replace"))
    text = re.sub(r"[\x00-\x08\x0b-\x1f\x7f]", " ", text)
    return re.sub(r"[ \t]+", " ", text)


def flat(text):
    """Return text without any white space, for matching words that the screen split."""
    return re.sub(r"\s+", "", text)


def native_settings():
    hook = [{"hooks": [{"type": "command",
                        "command": f'cat >> "${HOOKS_VARIABLE}"; echo >> "${HOOKS_VARIABLE}"'}]}]
    return {
        "apiKeyHelper": f'printf %s "${KEY_VARIABLE}"',
        "hooks": {event: hook for event in HOOK_EVENTS},
        "disableRemoteControl": True, "remoteControlAtStartup": False,
        "syncClaudeAiSkills": False, "syncClaudeAiPlugins": False,
        "disableClaudeAiConnectors": True, "autoMemoryEnabled": False,
    }


def profile_seed(work):
    """Return the first-run answers that the keeper writes into the program's own profile."""
    return {"hasCompletedOnboarding": True, "theme": "dark",
            "projects": {str(work): {"hasTrustDialogAccepted": True}}}


def native_command(program, session, resume):
    return [str(program), "--resume" if resume else "--session-id", session,
            "--setting-sources", "", "--strict-mcp-config",
            "--settings", json.dumps(native_settings()), "--model", "haiku"]


def summarise_hook(record, labels):
    """Return the observed fields of one hook record, with the session identifier as its label."""
    event = record.get("hook_event_name")
    summary = {"event": "hook", "hook": event, "session": labels.get(record.get("session_id"), "unknown")}
    if event == "SessionStart":
        summary["source"] = record.get("source")
    elif event == "UserPromptSubmit":
        summary["prompt"] = record.get("prompt")
    elif event == "SessionEnd":
        summary["reason"] = record.get("reason")
    elif event == "StopFailure":
        summary["error"] = "reported" if record.get("error") or record.get("reason") else "not reported"
    return summary


def transcript_summary(path):
    """Return the user prompts and the error state of a Claude Code transcript."""
    prompts, errors, sessions = [], 0, set()
    for line in path.read_text().splitlines():
        try:
            record = json.loads(line)
        except ValueError:
            continue
        if record.get("sessionId"):
            sessions.add(record["sessionId"])
        message = record.get("message") or {}
        if record.get("type") == "user" and message.get("role") == "user" and not record.get("isMeta"):
            content = message.get("content")
            if isinstance(content, str):
                prompts.append(content)
            elif isinstance(content, list):
                prompts.extend(part.get("text", "") for part in content
                               if isinstance(part, dict) and part.get("type") == "text")
        if record.get("type") == "assistant" and record.get("isApiErrorMessage"):
            errors += 1
    return {"prompts": [prompt for prompt in prompts if prompt in PROMPTS.values()],
            "apiErrors": errors, "sessions": len(sessions)}


class Native:
    """One run of the native program under a pseudo-terminal, as a keeper would hold it."""

    def __init__(self, command, work, env, hooks, timeout):
        # The hook file is shared by every run of a preflight; a run reads only the lines after
        # the ones that existed when it started.
        self.hooks, self.screen, self.pending = hooks, b"", []
        self.seen = len(hooks.read_text().splitlines()) if hooks.exists() else 0
        self.deadline = time.monotonic() + timeout
        self.pid, self.fd = pty.fork()
        if self.pid == 0:
            try:
                os.chdir(work)
                os.execve(command[0], command, env)
            finally:
                os._exit(127)
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLUMNS, 0, 0))
        self.status = None

    def pump(self, seconds):
        end = min(self.deadline, time.monotonic() + seconds)
        while (remaining := end - time.monotonic()) > 0:
            ready, _, _ = select.select([self.fd], [], [], min(remaining, 0.2))
            if not ready:
                continue
            try:
                block = os.read(self.fd, 65536)
            except OSError:
                return False
            if not block:
                return False
            # The program asks for the cursor position at start and waits for an answer.
            if b"\x1b[6n" in block:
                os.write(self.fd, b"\x1b[1;1R")
            self.screen = (self.screen + block)[-capture.MAX_CAPTURE:]
        return True

    def write(self, data):
        os.write(self.fd, data)

    def new_hooks(self):
        if not self.hooks.exists():
            return []
        lines = self.hooks.read_text().splitlines()
        records = []
        for line in lines[self.seen:]:
            try:
                records.append(json.loads(line))
            except ValueError:
                pass
        self.seen = len(lines)
        return records

    def until_hook(self, events, collected):
        """Pump output until one of events arrives, and collect every hook record on the way."""
        while time.monotonic() < self.deadline:
            alive = self.pump(0.5)
            self.pending.extend(self.new_hooks())
            while self.pending:
                record = self.pending.pop(0)
                collected.append(record)
                if record.get("hook_event_name") in events:
                    return record
            if not alive:
                break
        raise capture.ProbeError("timeout waiting for " + " or ".join(sorted(events)))

    def until_quiet(self, seconds=1.5):
        """Pump output until the screen has not changed for seconds."""
        while time.monotonic() < self.deadline:
            before = len(self.screen)
            if not self.pump(seconds) or len(self.screen) == before:
                return
        raise capture.ProbeError("timeout waiting for the screen to settle")

    def send_prompt(self, text):
        self.write(text.encode())
        self.pump(0.5)
        self.write(b"\r")

    def wait_exit(self, seconds):
        end = time.monotonic() + seconds
        while time.monotonic() < end:
            self.pump(0.2)
            pid, status = os.waitpid(self.pid, os.WNOHANG)
            if pid:
                self.status = status
                return os.waitstatus_to_exitcode(status)
        return None

    def kill(self):
        if self.status is None:
            try:
                os.killpg(self.pid, signal.SIGKILL)
            except ProcessLookupError:
                pass
            _, self.status = os.waitpid(self.pid, 0)
        try:
            os.close(self.fd)
        except OSError:
            pass


def acp_session(adapter, work, env, timeout, frames, method, session=None, prompt=None):
    """Run one ACP adapter process: open a session, optionally send a prompt, and close it."""
    params = {"_meta": {"claudeCode": {"options": {"settingSources": [], "strictMcpConfig": True,
              "settings": {"disableRemoteControl": True, "remoteControlAtStartup": False,
                           "syncClaudeAiSkills": False, "syncClaudeAiPlugins": False,
                           "disableClaudeAiConnectors": True, "autoMemoryEnabled": False}}}}}
    outcome = {"method": method}
    with capture.launched([str(adapter)], work, env) as process:
        wire = capture.Exchange(process, timeout, frames, lambda _frame: None)
        try:
            hello = capture.result(wire.request("initialize", {
                "protocolVersion": 1, "clientCapabilities": {},
                "clientInfo": {"name": "lgtm-preflight", "version": "1"},
            }), "initialize refused")
            capabilities = hello.get("agentCapabilities") or {}
            outcome["resumeOffered"] = "resume" in (capabilities.get("sessionCapabilities") or {})
            outcome["loadOffered"] = bool(capabilities.get("loadSession"))
            request = {"cwd": str(work), "mcpServers": [], **params}
            if session:
                request["sessionId"] = session
            reply = wire.request(method, request)
            outcome["accepted"] = isinstance(reply.get("result"), dict)
            if not outcome["accepted"]:
                outcome["error"] = (reply.get("error") or {}).get("code")
                return None, outcome
            session = session or reply["result"].get("sessionId")
            if method == "session/load":
                # The replay arrives as notifications before the answer.
                outcome["replayedPrompts"] = replayed_prompts(frames, session)
            if prompt:
                answer = wire.request("session/prompt", {
                    "sessionId": session, "prompt": [{"type": "text", "text": prompt}]})
                value = answer.get("result")
                outcome["promptStop"] = value.get("stopReason") if isinstance(value, dict) else "error"
                until = time.monotonic() + 1
                while wire.receive(until):
                    pass
        finally:
            wire.close()
    return session, outcome


def replayed_prompts(frames, session):
    prompts = []
    for frame in frames:
        params = frame.get("params") or {}
        update = params.get("update") or {}
        if (frame.get("method") == "session/update" and params.get("sessionId") == session and
                update.get("sessionUpdate") == "user_message_chunk"):
            text = (update.get("content") or {}).get("text", "")
            if text in PROMPTS.values():
                prompts.append(text)
    return prompts


def download(scratch):
    """Download and verify the pinned adapter archive of this host, and return the adapter path."""
    source = (capture.RUNNER / "adapter_pins.go").read_text()
    tag = re.search(r'adapterReleaseTag\s*=\s*"([^"]+)"', source)[1]
    repository = re.search(r'adapterReleaseRepository\s*=\s*"([^"]+)"', source)[1]
    arch = {"x86_64": "x64", "aarch64": "arm64", "arm64": "arm64"}.get(platform.machine())
    system = {"Linux": "linux", "Darwin": "darwin"}.get(platform.system())
    suffix = f"{system}-{arch}.tar.gz" if system == "linux" else f"{system}-{arch}.zip"
    rows = dict(re.findall(r'\{"([^"]+)",\s*"([a-f0-9]{64})"', source))
    if suffix not in rows or system != "linux":
        raise capture.ProbeError("no pinned Linux archive for this host; pass --adapter")
    archive = scratch / "adapter.tar.gz"
    with urlopen(f"https://github.com/{repository}/releases/download/{tag}/claude-agent-acp-{suffix}",
                 timeout=300) as response, archive.open("wb") as output:
        while block := response.read(1024 * 1024):
            output.write(block)
    if capture.digest(archive) != rows[suffix]:
        raise capture.ProbeError("adapter archive digest mismatch")
    target = scratch / "adapter"
    target.mkdir()
    with tarfile.open(archive) as members:
        for name in ("claude-agent-acp", "claude"):
            members.extract(name, target, filter="data")
    archive.unlink()
    return target / "claude-agent-acp"


class Run:
    def __init__(self, arguments, scratch, masker):
        self.arguments, self.scratch, self.masker = arguments, scratch, masker
        self.observations, self.frames, self.labels = [], [], {}
        self.timeout = arguments.timeout

    def label(self, session):
        if session not in self.labels:
            self.labels[session] = f"session-{len(self.labels) + 1}"
            self.masker.forms[session] = self.labels[session]
            self.masker.identifiers[session] = self.labels[session]
        return self.labels[session]

    def note(self, phase, **fields):
        self.observations.append({"phase": phase, **fields})

    def native(self, phase, session, resume, close):
        """Run the native program on session, deliver the phase's prompt and wait until idle."""
        run = Native(native_command(self.program, session, resume), self.work, self.native_env,
                     self.hooks, self.timeout)
        collected = []
        try:
            started = run.until_hook({"SessionStart"}, collected)
            run.until_quiet()
            screen = screen_text(run.screen)
            dialogs = [name for name, words in (("theme", "Choose the text style"),
                                                ("key", "Detected a custom API key"),
                                                ("login", "Select login method"),
                                                ("trust", "Is this a project you created"))
                       if flat(words) in flat(screen)]
            self.note(phase, event="ready", dialogs=dialogs, promptBox="❯" in screen)
            if resume:
                earlier = [prompt for prompt in PROMPTS.values() if flat(prompt) in flat(screen)]
                self.note(phase, event="history", promptsOnScreen=earlier)
            run.send_prompt(PROMPTS[phase])
            run.until_hook({"UserPromptSubmit"}, collected)
            run.until_hook(IDLE_EVENTS, collected)
            run.until_quiet()
            self.note(phase, event="idle-screen", promptBox="❯" in screen_text(run.screen[-4096:]))
            if close == "kill":
                run.kill()
                self.note(phase, event="killed", signal="SIGKILL")
            else:
                run.write(b"/exit")
                run.pump(0.5)
                run.write(b"\r")
                code = run.wait_exit(15)
                self.note(phase, event="closed", command="/exit", exitCode=code)
        finally:
            run.kill()
            collected.extend(run.pending + run.new_hooks())
            for record in collected:
                self.observations.append({"phase": phase, **summarise_hook(record, self.labels)})
        return started

    def transcript(self, phase, session):
        files = sorted(self.native_home.glob(f"projects/*/{session}.jsonl"))
        summary = transcript_summary(files[0]) if len(files) == 1 else {}
        self.note(phase, event="transcript", session=self.labels[session], files=len(files), **summary)

    def acp(self, phase, method, session=None, prompt=None):
        session, outcome = acp_session(self.adapter, self.work, self.acp_env, self.timeout,
                                       self.frames, method, session, prompt)
        if session:
            outcome["session"] = self.label(session)
        self.note(phase, event="acp", **outcome)
        return session

    def __call__(self):
        key = os.environ.pop("ANTHROPIC_API_KEY", "")
        if not re.fullmatch(r"[!-~]{1,4096}", key):
            raise capture.ProbeError("ANTHROPIC_API_KEY must be exported and contain 1 to 4096 printable non-space characters")
        self.masker.add(key)
        for length in (8, 12, 16, 20):
            self.masker.add(key[-length:])
        adapter = self.arguments.adapter or download(self.scratch)
        self.adapter = adapter.resolve()
        version = capture.claude_pin(self.adapter)
        self.program = self.adapter.with_name("claude")
        env, self.work = capture.isolated_env(self.scratch)
        # Claude Code names a project folder after the worktree's path with every other character
        # replaced by a dash.
        self.masker.forms[re.sub(r"[^A-Za-z0-9]", "-", str(self.scratch))] = "-preflight"
        self.native_home = Path(env["HOME"]) / ".claude"
        self.native_home.mkdir()
        (self.native_home / ".claude.json").write_text(json.dumps(profile_seed(self.work)))
        self.hooks = self.scratch / "hooks.jsonl"
        common = dict(CLAUDE_CONFIG_DIR=str(self.native_home), CLAUDE_CODE_DISABLE_AUTO_MEMORY="1",
                      ENABLE_CLAUDEAI_MCP_SERVERS="false", DISABLE_AUTOUPDATER="1")
        self.native_env = {**env, **common, KEY_VARIABLE: key, HOOKS_VARIABLE: str(self.hooks),
                           "TERM": "xterm-256color"}
        self.acp_env = {**env, **common, "ANTHROPIC_API_KEY": key}
        self.note("pin", event="pin", adapter=version, program=program_version(self.program, self.native_env))
        self.note("pin", event="profile-seed", keys=["hasCompletedOnboarding", "theme",
                                                    "projects.<worktree>.hasTrustDialogAccepted"],
                  signIn="apiKeyHelper")

        # Phase 1: the keeper starts an agent in the interactive mode with an identifier it chose.
        chosen = str(uuid.uuid4())
        self.label(chosen)
        self.native("native-start", chosen, resume=False, close="kill")
        # Phase 2: a new keeper recovers the same session after the old one was killed.
        self.native("recovery", chosen, resume=True, close="exit")
        # Phase 3: "Give back" resumes the same session in the ACP adapter.
        self.acp("give-back", "session/resume", chosen, PROMPTS["give-back"])
        self.transcript("give-back", chosen)
        # Phase 4: "Take over" moves an ACP session to the native program and back.
        started = self.acp("acp-start", "session/new", prompt=PROMPTS["acp-start"])
        if not started:
            raise capture.ProbeError("the adapter refused a new session")
        self.native("take-over", started, resume=True, close="exit")
        self.acp("take-over", "session/load", started)
        self.transcript("take-over", started)

        FIXTURES.mkdir(parents=True, exist_ok=True)
        capture.write_frames(FIXTURES / "acp.jsonl", self.frames, self.masker)
        capture.write_frames(FIXTURES / "observations.jsonl", self.observations, self.masker)
        verdict = check(self.observations)
        for line in verdict:
            print(line)
        return all(line.endswith(": yes") for line in verdict[1:])


def program_version(program, env):
    import subprocess
    output = subprocess.run([str(program), "--version"], env=env, capture_output=True, text=True,
                            timeout=30, check=False).stdout.strip()
    return output.split(" ")[0] if output else "unknown"


def hooks_of(observations, phase, hook=None):
    return [entry for entry in observations
            if entry.get("phase") == phase and entry.get("event") == "hook" and (hook is None or entry["hook"] == hook)]


def check(observations):
    """Return one summary line and one line for each proven property, ending in yes or no."""
    def first(phase, event):
        return next((entry for entry in observations if entry.get("phase") == phase and entry.get("event") == event), {})

    pin = first("pin", "pin")
    start = hooks_of(observations, "native-start", "SessionStart")
    recovered = hooks_of(observations, "recovery", "SessionStart")
    taken = hooks_of(observations, "take-over", "SessionStart")
    idle = [entry["hook"] for phase in ("native-start", "recovery", "take-over")
            for entry in hooks_of(observations, phase) if entry["hook"] in IDLE_EVENTS]
    give_back = first("give-back", "acp")
    acp_start = first("acp-start", "acp")
    load = next((entry for entry in observations if entry.get("phase") == "take-over" and
                 entry.get("event") == "acp"), {})
    chosen = start[0]["session"] if start else None
    results = {
        "created with a chosen session": bool(start) and start[0].get("source") == "startup",
        "initialised without a dialog": all(not first(phase, "ready").get("dialogs") and first(phase, "ready").get("promptBox")
                                            for phase in ("native-start", "recovery", "take-over")),
        "prompt delivered": all(any(entry.get("prompt") == PROMPTS[phase]
                                    for entry in hooks_of(observations, phase, "UserPromptSubmit"))
                                for phase in ("native-start", "recovery", "take-over")),
        "idle detected": len(idle) == 3,
        "recovered on the same session": bool(recovered) and recovered[0].get("source") == "resume" and
                                         recovered[0]["session"] == chosen and
                                         PROMPTS["native-start"] in first("recovery", "history").get("promptsOnScreen", []),
        "given back to ACP on the same session": give_back.get("accepted") is True and give_back.get("session") == chosen and
                                                 first("give-back", "transcript").get("files") == 1 and
                                                 PROMPTS["give-back"] in first("give-back", "transcript").get("prompts", []),
        "taken over from ACP on the same session": bool(taken) and taken[0].get("source") == "resume" and
                                                   taken[0]["session"] == acp_start.get("session") and
                                                   PROMPTS["take-over"] in load.get("replayedPrompts", []),
    }
    completed = "normal end" if "Stop" in idle else "API error" if idle else "none"
    lines = [f"Claude Code {pin.get('program', 'unknown')} with adapter {pin.get('adapter', 'unknown')}: "
             f"native turns ended by {completed}"]
    lines.extend(f"{name}: {'yes' if value else 'no'}" for name, value in results.items())
    return lines


def parse_args():
    parser = argparse.ArgumentParser(prog="interactive-preflight")
    commands = parser.add_subparsers(dest="command", required=True)
    claude = commands.add_parser("claude")
    claude.add_argument("--adapter", type=Path, help="the pinned claude-agent-acp beside its claude companion; "
                                                    "without it the pinned archive is downloaded and verified")
    claude.add_argument("--timeout", type=int, default=120, metavar="SECONDS")
    commands.add_parser("codex")
    arguments = parser.parse_args()
    if arguments.command == "claude" and not 1 <= arguments.timeout <= 600:
        parser.error("--timeout must be between 1 and 600 seconds")
    return arguments


def main():
    os.umask(0o077)
    arguments = parse_args()
    if arguments.command == "codex":
        print("codex interactive preflight: needs the owner's sign-in; no OpenAI key is available to the preflight",
              file=sys.stderr)
        return 2
    for sig in (signal.SIGHUP, signal.SIGINT, signal.SIGTERM):
        signal.signal(sig, capture.interrupt)
    try:
        with tempfile.TemporaryDirectory(prefix="lgtm-preflight-") as directory:
            scratch = Path(directory).resolve()
            return 0 if Run(arguments, scratch, capture.Masker(scratch))() else 1
    except capture.Interrupted:
        return 130
    except capture.ProbeError as error:
        print(f"{arguments.command} interactive preflight: {error}", file=sys.stderr)
    except (OSError, ValueError, TypeError, tarfile.TarError) as error:
        print(f"{arguments.command} interactive preflight: setup, protocol or fixture write failed "
              f"({type(error).__name__})", file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())
