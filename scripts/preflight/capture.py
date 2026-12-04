"""Capture a small, scrubbed Agent Client Protocol exchange on an authorized host."""

import argparse
import base64
from contextlib import ExitStack, contextmanager
import ctypes
import hashlib
import json
import os
from pathlib import Path
import platform
import re
import secrets
import selectors
import shutil
import signal
import stat
import struct
import subprocess
import sys
import tarfile
import tempfile
import time
from urllib.parse import quote


ROOT = Path(__file__).resolve().parents[2]
RUNNER = ROOT / "src/client/internal/runner"
TESTDATA = RUNNER / "testdata"
MASK = "[REDACTED]"
MAX_CAPTURE = 8 * 1024 * 1024
CURSOR_PIN = "2026.12.02-5c6ebdc"
CURSOR_SECTION = ("<!-- cursor-preflight:start -->", "<!-- cursor-preflight:end -->")
PROBE_ENV = "LGTM_PREFLIGHT_VALUE"
PROBE_RESOLVED = "LGTM_PREFLIGHT_RESOLVED"
REFERENCE = "${env:" + PROBE_ENV + "}"
MIGRATION = re.compile(r"(?:migrat\w*|switch\w*|updat\w*).{0,90}(?:grok|x\.ai)|"
                       r"https?://(?:[\w.-]+\.)?(?:x\.ai|grok\.com)(?:[/:\s]|$)", re.I)
SECRET_FIELD = re.compile(r"token|secret|password|credential|cookie|authorization|(?:api|private|access)key", re.I)
PUBLIC_TOKEN_FIELDS = {
    "apikeysource", "totalinputtokens", "totaloutputtokens", "thoughttokens",
    "cachedreadtokens", "cachedwritetokens", "contextwindowtokens",
}


class ProbeError(Exception):
    pass


class Interrupted(Exception):
    pass


def interrupt(_signal, _frame):
    raise Interrupted()


def secret_field(name):
    field = re.sub(r"[^a-zA-Z]", "", name).lower()
    return field in {"key", "email", "accountid", "loginid", "usercode"} or (
        field not in PUBLIC_TOKEN_FIELDS and bool(SECRET_FIELD.search(field)))


class Masker:
    def __init__(self, scratch):
        self.forms = {str(scratch): "/preflight"}
        owner_home = str(Path.home())
        if owner_home != "/":
            self.forms[owner_home] = "/preflight/host-home"
        self.identifiers = {}

    def add(self, value):
        if not isinstance(value, str) or not value:
            return
        encoded = base64.b64encode(value.encode()).decode()
        url_encoded = base64.urlsafe_b64encode(value.encode()).decode()
        forms = {value, quote(value, safe=""), encoded, encoded.rstrip("="),
                 url_encoded, url_encoded.rstrip("="), json.dumps(value)[1:-1]}
        self.forms.update(dict.fromkeys(forms, MASK))

    def collect(self, value, sensitive=False):
        if isinstance(value, dict):
            for key, entry in value.items():
                self.collect(entry, sensitive or secret_field(key))
        elif isinstance(value, list):
            for entry in value:
                self.collect(entry, sensitive)
        elif sensitive:
            self.add(value)

    def text(self, value):
        if self.forms:
            pattern = "|".join(re.escape(form) for form in sorted(self.forms, key=len, reverse=True))
            value = re.sub(pattern, lambda match: self.forms[match[0]], value)
        value = re.sub(r"\b(?:sk-(?:ant-|proj-)?[A-Za-z0-9_-]{12,}|"
                       r"eyJ[A-Za-z0-9_-]{5,}\.[A-Za-z0-9_-]+\.[A-Za-z0-9_-]+)\b", MASK, value)
        value = re.sub(r"(?i)\b(bearer|basic)\s+[A-Za-z0-9._~+/-]{8,}=*", r"\1 " + MASK, value)
        value = re.sub(r"[\w.+-]+@[\w.-]+\.[A-Za-z]{2,}", MASK, value)
        # A login link can contain credentials in its query, fragment or path.
        value = re.sub(r"https?://[^\s<>\"']+", self.url, value)
        return value

    @staticmethod
    def url(match):
        url = match[0]
        if url.startswith("http://127.0.0.1:"):
            return "http://127.0.0.1"
        return "[URL]"

    def frame(self, value):
        if isinstance(value, list):
            return [self.frame(entry) for entry in value]
        if isinstance(value, dict):
            result = {}
            for key, entry in value.items():
                if isinstance(entry, str) and secret_field(key):
                    entry = MASK
                elif isinstance(entry, str) and key == "sessionId":
                    entry = self.identifiers.setdefault(entry, f"session-{len(self.identifiers) + 1}")
                else:
                    entry = self.frame(entry)
                result[self.text(key)] = entry
            return result
        if isinstance(value, str):
            return self.text(value)
        return value


def write_atomic(path, content):
    path.parent.mkdir(parents=True, exist_ok=True)
    with tempfile.NamedTemporaryFile(mode="w", encoding="utf-8", dir=path.parent, delete=False) as output:
        pending = Path(output.name)
        try:
            output.write(content)
            output.close()
            pending.replace(path)
        finally:
            pending.unlink(missing_ok=True)


def write_frames(path, values, masker):
    # Collect before serializing so a credential disclosed late is also removed from older frames.
    for value in values:
        masker.collect(value)
    write_atomic(path, "".join(json.dumps(masker.frame(value), ensure_ascii=True) + "\n" for value in values))


def digest(path):
    with path.open("rb") as source:
        value = hashlib.sha256()
        for block in iter(lambda: source.read(1024 * 1024), b""):
            value.update(block)
    return value.hexdigest()


def isolated_env(scratch):
    # The disposable home is named "profile", so recordings never read as a person's home folder.
    home, work, temporary = (scratch / name for name in ("profile", "work", "tmp"))
    for path in (home, work, temporary):
        path.mkdir()
    env = {name: os.environ[name] for name in ("LANG", "LC_CTYPE", "LC_ALL", "TZ") if name in os.environ}
    env.update(HOME=str(home), TMPDIR=str(temporary), PATH=os.defpath)
    return env, work


def kill_group(process):
    groups = {process.pid}
    # Claude's companion can use a separate group in the adapter's session on Linux.
    if sys.platform == "linux":
        try:
            listing = subprocess.run(["ps", "-s", str(process.pid), "-o", "pgid="],
                                     capture_output=True, text=True, timeout=2, check=False)
            groups.update(int(group) for group in listing.stdout.split() if group.isdigit())
        except (OSError, subprocess.TimeoutExpired):
            pass
    for group in groups:
        try:
            os.killpg(group, signal.SIGKILL)
        except ProcessLookupError:
            pass
    process.wait(timeout=3)


@contextmanager
def launched(command, cwd, env):
    process = subprocess.Popen(command, cwd=cwd, env=env, start_new_session=True,
                               stdin=subprocess.PIPE, stdout=subprocess.PIPE,
                               stderr=subprocess.PIPE, bufsize=0)
    try:
        yield process
    finally:
        try:
            kill_group(process)
        finally:
            for stream in (process.stdin, process.stdout, process.stderr):
                stream.close()


class Exchange:
    def __init__(self, process, timeout, frames, on_frame):
        self.process = process
        self.deadline = time.monotonic() + timeout
        self.frames = frames
        self.on_frame = on_frame
        self.diagnostics = ""
        self.responses = {}
        self.next_id = 0
        self.buffer = bytearray()
        self.size = 0
        self.readers = selectors.DefaultSelector()
        self.readers.register(process.stdout, selectors.EVENT_READ, "stdout")
        self.readers.register(process.stderr, selectors.EVENT_READ, "stderr")
        os.set_blocking(process.stdin.fileno(), False)

    def send(self, message):
        self.frames.append(message)
        pending = memoryview((json.dumps(message) + "\n").encode())
        with selectors.DefaultSelector() as writer:
            writer.register(self.process.stdin, selectors.EVENT_WRITE)
            while pending:
                if not writer.select(max(0, self.deadline - time.monotonic())):
                    raise ProbeError("timeout")
                pending = pending[os.write(self.process.stdin.fileno(), pending):]

    def request(self, method, params):
        self.next_id += 1
        request_id = self.next_id
        self.send(dict(jsonrpc="2.0", id=request_id, method=method, params=params))
        while request_id not in self.responses:
            self.receive()
        return self.responses.pop(request_id)

    def receive(self, until=None):
        remaining = min(self.deadline, until or self.deadline) - time.monotonic()
        if remaining <= 0 or not self.readers.get_map():
            return self.no_frame(until)
        events = self.readers.select(remaining)
        if not events:
            return self.no_frame(until)
        for key, _ in events:
            block = os.read(key.fd, 65536)
            if not block:
                self.readers.unregister(key.fd)
                continue
            self.size += len(block)
            if self.size > MAX_CAPTURE:
                raise ProbeError("output limit")
            if key.data == "stderr":
                self.diagnostics += block.decode(errors="replace")
                continue
            self.buffer.extend(block)
            while (end := self.buffer.find(b"\n")) != -1:
                line = bytes(self.buffer[:end])
                del self.buffer[:end + 1]
                self.handle(line)
        return True

    def no_frame(self, until):
        if until is not None:
            return False
        raise ProbeError("timeout" if time.monotonic() >= self.deadline else "connection closed")

    def handle(self, line):
        try:
            message = json.loads(line)
        except (UnicodeError, ValueError):
            self.diagnostics += line.decode(errors="replace") + "\n"
            return
        if not isinstance(message, dict) or message.get("jsonrpc") != "2.0":
            return
        self.frames.append(message)
        method, request_id = message.get("method"), message.get("id")
        self.on_frame(message)
        if not isinstance(request_id, (int, str)):
            return
        if isinstance(method, str):
            if method == "session/request_permission":
                params = message.get("params") or {}
                options = params.get("options") or []
                decline = next((item.get("optionId") for item in options
                                if item.get("kind") in {"reject_once", "reject-once"}), None)
                outcome = {"outcome": "selected", "optionId": decline} if decline else {"outcome": "cancelled"}
                self.send(dict(jsonrpc="2.0", id=request_id, result={"outcome": outcome}))
            else:
                self.send(dict(jsonrpc="2.0", id=request_id,
                               error={"code": -32601, "message": "Client method unavailable in preflight"}))
        elif "result" in message or "error" in message:
            self.responses[request_id] = message

    def close(self):
        self.readers.close()


def result(message, failure):
    value = message.get("result")
    if not isinstance(value, dict):
        raise ProbeError(failure)
    return value


def exchange(command, work, env, timeout, frames, status, params, prompt_blocks, on_frame):
    with launched(command, work, env) as process:
        wire = Exchange(process, timeout, frames, on_frame)
        try:
            hello = result(wire.request("initialize", {
                "protocolVersion": 1, "clientCapabilities": {},
                "clientInfo": {"name": "lgtm-preflight", "version": "1"},
            }), "initialize refused")
            status["initialize"] = hello
            if hello.get("protocolVersion") != 1:
                raise ProbeError("unexpected protocol version")
            session = result(wire.request("session/new", {
                "cwd": str(work), "mcpServers": [], **params,
            }), "session refused")
            status["session"] = session
            session_id = session.get("sessionId")
            if not isinstance(session_id, str) or not session_id:
                raise ProbeError("missing session identifier")
            reply = wire.request("session/prompt", {
                "sessionId": session_id,
                "prompt": [{"type": "text", "text": block} for block in prompt_blocks],
            })
            value = result(reply, "prompt refused")
            status["end_turn"] = value.get("stopReason") == "end_turn"
            # Some adapters send authentication or other updates just after the answer.
            until = time.monotonic() + 1
            while wire.receive(until):
                pass
        except (BrokenPipeError, ProbeError) as error:
            status["error"] = error.args[0] if isinstance(error, ProbeError) else "connection closed"
        finally:
            status["migration_reported"] = bool(MIGRATION.search(wire.diagnostics))
            wire.close()


def claude_pin(adapter):
    source = (RUNNER / "adapter_pins.go").read_text()
    version = re.search(r'adapterReleaseVersion\s*=\s*"([^"]+)"', source)[1]
    arch = {"x86_64": "x64", "aarch64": "arm64", "arm64": "arm64"}.get(platform.machine())
    system = {"Linux": "linux", "Darwin": "darwin"}.get(platform.system())
    rows = re.findall(r'\{"([^"]+)",\s*"[a-f0-9]{64}",\s*"([a-f0-9]{64})",\s*"([a-f0-9]{64})"', source)
    companion = adapter.with_name("claude")
    if (adapter.name != "claude-agent-acp" or not arch or not system or
            not os.access(adapter, os.X_OK) or not os.access(companion, os.X_OK)):
        raise ProbeError("expected the pinned claude-agent-acp and its adjacent claude companion")
    pair = digest(adapter), digest(companion)
    if not any(asset.startswith(f"{system}-{arch}.") or asset == f"{system}-{arch}-musl.tar.gz"
               for asset, left, right in rows if pair == (left, right)):
        raise ProbeError("Claude Code pin digest mismatch")
    return version


def claude_auth(frames):
    # Emit fixed labels only. Authentication frames can also contain account details.
    reported = "not reported"
    for frame in frames:
        if frame.get("method") not in {"auth/status_update", "_auth/status_update"}:
            continue
        params = frame.get("params") or {}
        encoded = json.dumps(params).lower()
        if any(label in encoded for label in ('"anthropic_api_key"', '"anthropic api key"')):
            reported = "Anthropic API key"
        elif any(label in encoded for label in ('"apikey"', '"api_key"', '"api-key"')):
            reported = "API key"
        elif any(label in encoded for label in ('"subscription"', '"oauth"', '"setup-token"')):
            reported = "subscription"
        elif any(label in encoded for label in ('"unauthenticated"', '"signed_out"')):
            reported = "signed out"
        elif '"authenticated"' in encoded:
            reported = "authenticated, method unavailable"
    return reported


def claude(arguments, scratch, masker):
    key = os.environ.pop("ANTHROPIC_API_KEY", "")
    if not re.fullmatch(r"[!-~]{1,4096}", key):
        raise ProbeError("ANTHROPIC_API_KEY must be exported and contain 1 to 4096 printable non-space characters")
    version = claude_pin(arguments.adapter.resolve())
    env, work = isolated_env(scratch)
    masker.add(key)
    env.update(ANTHROPIC_API_KEY=key, CLAUDE_CONFIG_DIR=env["HOME"] + "/.claude",
               CLAUDE_CODE_DISABLE_AUTO_MEMORY="1", ENABLE_CLAUDEAI_MCP_SERVERS="false",
               DISABLE_AUTOUPDATER="1")
    params = {"_meta": {"claudeCode": {"options": {"settingSources": [], "strictMcpConfig": True,
              "settings": {"disableRemoteControl": True, "remoteControlAtStartup": False,
                           "disableClaudeAiConnectors": True, "autoMemoryEnabled": False}}}}}
    frames, status = [], {}
    exchange([str(arguments.adapter.resolve())], work, env, arguments.timeout, frames, status,
             params, ["Reply with exactly the single word OK"], lambda _frame: None)
    auth = claude_auth(frames)
    ended = status.get("end_turn", False)
    write_frames(TESTDATA / "signin-methods/claude-key.jsonl", frames, masker)
    print(f"Claude Code adapter {version}: normal turn end: {'yes' if ended else 'no'}; authentication: {auth}")
    return ended


def copy_tree(source, target):
    # Copies carry no symlinks back to the host's files. Sockets and lock files
    # from a running login are outside the disposable copy.
    target.mkdir(parents=True, exist_ok=True)
    for child in source.iterdir():
        destination = target / child.name
        if child.is_symlink() or child.name.endswith((".sock", ".lock")):
            continue
        if child.is_dir():
            copy_tree(child, destination)
        elif child.is_file():
            shutil.copy2(child, destination)


def cursor_package(arguments, scratch):
    package = scratch / "package"
    package.mkdir()
    if arguments.archive:
        checked = digest(arguments.archive)
        if not re.fullmatch(r"[0-9a-fA-F]{64}", arguments.sha256) or checked != arguments.sha256.lower():
            raise ProbeError("Cursor archive digest mismatch")
        with tarfile.open(arguments.archive, "r:*") as archive:
            entries = archive.getmembers()
            if any(Path(entry.name).is_absolute() or ".." in Path(entry.name).parts for entry in entries):
                raise ProbeError("unsupported Cursor archive member")
            archive.extractall(package, members=entries, filter="data")
        program = package / arguments.member
        if not program.resolve().is_relative_to(package) or not program.is_file():
            raise ProbeError("requested Cursor program is absent from the archive")
        return program, {"source": "pinned archive", "archiveSha256": checked, "pin": CURSOR_PIN,
                         "archiveMembers": [entry.name for entry in entries]}
    choices = [arguments.agent] if arguments.agent else [
        Path.home() / ".local/bin/agent", Path.home() / ".local/bin/cursor-agent",
    ]
    installed = next((path.resolve() for path in choices if path and os.access(path, os.X_OK)), None)
    if installed is None:
        raise ProbeError("Cursor program unavailable; pass --agent")
    # The normal installation is a symlink into its versioned package.
    if installed.parent == Path.home() / ".local/bin":
        shutil.copy2(installed, package / installed.name)
    else:
        shutil.copytree(installed.parent, package, dirs_exist_ok=True, symlinks=True)
        for path in package.rglob("*"):
            if path.is_symlink() and not path.resolve().is_relative_to(package):
                raise ProbeError("installed Cursor package links outside its directory")
    return package / installed.name, {"source": "installed build"}


def inventory(directory):
    result = {}
    for path in sorted(directory.rglob("*")):
        name = str(path.relative_to(directory))
        if path.is_symlink():
            result[name] = {"symlink": os.readlink(path)}
        elif path.is_file():
            result[name] = {"size": path.stat().st_size, "sha256": digest(path)}
    return result


def cursor_version(program, work, env, timeout):
    with launched([str(program), "--version"], work, env) as process:
        try:
            stdout, stderr = process.communicate(timeout=min(timeout, 15))
        except subprocess.TimeoutExpired:
            return None, False
    output = (stdout + stderr).decode(errors="replace")
    match = re.search(r"\b(\d{4})\.(\d{1,2})\.(\d{1,2})-([a-f0-9]{6,40})\b", output)
    switched = bool(re.search(r"\bgrok\b", output, re.I))
    version = f"{match[1]}.{int(match[2]):02}.{int(match[3]):02}-{match[4]}" if match else None
    return version, switched


def cursor_inputs(arguments, scratch, env, masker):
    host_home = Path.home()
    host_xdg = Path(os.environ.get("XDG_CONFIG_HOME") or host_home / ".config")
    host_auth = arguments.auth_dir or host_xdg / "cursor"
    candidates = [arguments.config_dir or os.environ.get("CURSOR_CONFIG_DIR"),
                  host_xdg / "cursor", host_home / ".cursor"]
    source = next((Path(path) for path in candidates if path and Path(path).is_dir()), None)
    if source is None or (arguments.config_dir and source != arguments.config_dir):
        raise ProbeError("Cursor configuration folder unavailable; pass --config-dir")
    if arguments.auth_dir and not host_auth.is_dir():
        raise ProbeError("Cursor authentication folder unavailable")
    config = scratch / "config/cursor"
    copy_tree(source, config)
    # Linux may separate the settings root from the authentication document.
    # An authentication symlink becomes a private copy of the document.
    auth = host_auth / "auth.json"
    if not auth.is_file():
        auth = source / "auth.json"
    if auth.is_file():
        shutil.copy2(auth, config / "auth.json")
    home_config = Path(env["HOME"]) / ".cursor"
    home_config.symlink_to(config, target_is_directory=True)
    env.update(CURSOR_CONFIG_DIR=str(config), XDG_CONFIG_HOME=str(config.parent),
               XDG_DATA_HOME=str(scratch / "data"), XDG_CACHE_HOME=str(scratch / "cache"),
               XDG_STATE_HOME=str(scratch / "state"), NO_BROWSER="1")
    for name, value in os.environ.items():
        if secret_field(name):
            masker.add(value)
    return config


def collect_cursor_auth(config, masker):
    files = {}
    for path in sorted(config.iterdir()):
        if not path.is_file() or path.is_symlink() or not re.search(r"auth|credential|token|session", path.stem, re.I):
            continue
        files[path.name] = digest(path)
        if path.stat().st_size > MAX_CAPTURE:
            continue
        raw = path.read_text(errors="replace")
        try:
            document = json.loads(raw)
        except ValueError:
            masker.add(raw.strip())
        else:
            masker.collect(document)
            if isinstance(document, str):
                masker.add(document)
    return files


@contextmanager
def watch_access():
    # Linux reports reads of the replaced inode. Other hosts still record the
    # timing of the change and the wire exchange for manual comparison.
    descriptor = -1
    add_watch = None
    if sys.platform == "linux":
        libc = ctypes.CDLL(None, use_errno=True)
        descriptor = libc.inotify_init1(os.O_CLOEXEC | os.O_NONBLOCK)
        if descriptor >= 0:
            add_watch = libc.inotify_add_watch

    def watch(path):
        return add_watch is not None and add_watch(descriptor, os.fsencode(path), 0x1) >= 0

    def accessed():
        event = struct.Struct("iIII")
        try:
            events = os.read(descriptor, 65536) if descriptor >= 0 else b""
        except BlockingIOError:
            return False
        offset = 0
        while offset + event.size <= len(events):
            _, mask, _, name_size = event.unpack_from(events, offset)
            if mask & 0x1:  # IN_ACCESS
                return True
            offset += event.size + name_size
        return False

    try:
        yield watch, accessed
    finally:
        if descriptor >= 0:
            os.close(descriptor)


def mcp_probe(marker):
    for line in sys.stdin:
        message = json.loads(line)
        if "id" not in message:
            continue
        method, params = message.get("method"), message.get("params", {})
        if method == "initialize":
            value = os.environ.get(PROBE_RESOLVED, "")
            outcome = ("literal reference" if value == REFERENCE else
                       "expanded" if hashlib.sha256(value.encode()).hexdigest() == marker.name else
                       "missing or different")
            marker.write_text(outcome)
            answer = {"protocolVersion": params.get("protocolVersion", "2024-11-05"),
                      "capabilities": {"tools": {}}, "serverInfo": {"name": "lgtm-preflight", "version": "1"}}
        elif method == "tools/list":
            answer = {"tools": [{"name": "probe", "description": "Return the harmless preflight marker",
                                 "inputSchema": {"type": "object", "properties": {}}}]}
        elif method == "tools/call":
            answer = {"content": [{"type": "text", "text": "OK"}]}
        else:
            answer = {}
        print(json.dumps(dict(jsonrpc="2.0", id=message["id"], result=answer)), flush=True)


def with_cursor_config(config, env, scratch, masker):
    settings = {"version": 1, "editor": {}, "approvalMode": "allowlist",
                "permissions": {"allow": ["Mcp(lgtm-preflight:*)"], "deny": []},
                "attribution": {"attributeCommitsToAgent": False, "attributePRsToAgent": False}}
    value = secrets.token_hex(24)
    env[PROBE_ENV] = value
    masker.add(value)
    marker = scratch / hashlib.sha256(value.encode()).hexdigest()
    write_atomic(config / "mcp.json", json.dumps({"mcpServers": {"lgtm-preflight": {
        "command": sys.executable, "args": ["-B", str(Path(__file__).resolve()), "--mcp", str(marker)],
        "env": {PROBE_RESOLVED: REFERENCE},
    }}}))
    settings_path = config / "cli-config.json"
    write_atomic(settings_path, json.dumps(settings))
    # Keep copied sign-in material. Suppress entry points that could invoke the
    # owner's global hooks, extensions or other tools during this probe.
    for name in ("hooks.json", "mcp-approvals.json", "plugins", "skills", "extensions", "rules", "AGENTS.md"):
        path = config / name
        if path.is_dir():
            shutil.rmtree(path)
        else:
            path.unlink(missing_ok=True)
    return settings, settings_path, marker


def cursor_run(arguments, program, work, env, config, scratch, masker, frames, status):
    settings, settings_path, marker = with_cursor_config(config, env, scratch, masker)
    changed_on = "no live change"
    watched = False
    with watch_access() as (watch, accessed):
        def on_frame(frame):
            nonlocal changed_on, watched
            method = frame.get("method")
            params = frame.get("params") or {}
            if (changed_on == "no live change" and isinstance(params, dict) and
                    (method == "session/request_permission" or
                     (method == "session/update" and (params.get("update") or {}).get("sessionUpdate")
                      in {"agent_message_chunk", "tool_call"}))):
                settings["approvalMode"] = "auto-review"
                write_atomic(settings_path, json.dumps(settings))
                watched = watch(settings_path)
                changed_on = method

        exchange([str(program), "acp"], work, env, arguments.timeout, frames, status, {}, [
            "[Role instructions] Use only the preflight tools in this empty folder.",
            "Call the lgtm-preflight probe if available. Request permission to run the shell no-op true. Then reply OK.",
        ], on_frame)
        if watched:
            read = "read observed" if accessed() else "no read observed"
        else:
            read = "unconfirmed"
    status["approvalMode"] = {"changedAt": changed_on, "readAfterChange": read,
                              "applied": "unconfirmed"}
    outcome = marker.read_text().strip() if marker.is_file() else None
    status["mcpInterpolation"] = outcome if outcome in {
        "literal reference", "expanded", "missing or different",
    } else "unconfirmed"


def cursor_readme(path, evidence, masker):
    start, end = CURSOR_SECTION
    contents = path.read_text()
    prefix, separator, remainder = contents.partition(start)
    _, closing, suffix = remainder.partition(end)
    if not separator or not closing:
        raise ProbeError("Cursor section markers are missing from the fixture README")
    source = evidence["source"]
    release = evidence["versionBefore"] or "unconfirmed"
    auth = evidence["auth"]
    auth_files = ", ".join(f"`{name}`" for name in auth["copiedFiles"]) or "none observed"
    default = evidence["defaultModel"] or "unconfirmed"
    body = f"""

## Cursor preflight

- The source was the {source}. The version was `{release}`. The entry was `{evidence['program']}`.
- The package members and their digests are in [observations.jsonl](cursor/observations.jsonl).
- The exchange is in [exchange.jsonl](cursor/exchange.jsonl). The default model was `{default}`.
- The run copied these possible sign-in files: {auth_files}. The credential file from a fresh browser sign-in is unconfirmed.
- A change to a copied sign-in file was {'observed' if auth['rewrittenFiles'] else 'unconfirmed'}. A renewal that did not happen during the turn remains unconfirmed.
- An in-session read of the replacement approval setting is reported as `{evidence['approvalMode']['readAfterChange']}`. The effect on approvals is unconfirmed.
- Model Context Protocol variable expansion is reported as `{evidence['mcpInterpolation']}`.
- The local host-switch or replacement result is `{evidence['migration']}`. The network host is unconfirmed by the wire capture.
- The usage statistics opt-out setting is unconfirmed for this build.

"""
    write_atomic(path, prefix + start + masker.text(body) + end + suffix)


def cursor(arguments, scratch, masker):
    env, work = isolated_env(scratch)
    program, evidence = cursor_package(arguments, scratch)
    if not os.access(program, os.X_OK):
        raise ProbeError("Cursor entry is not executable")
    config = cursor_inputs(arguments, scratch, env, masker)
    origins = collect_cursor_auth(config, masker)
    package = scratch / "package"
    before_inventory = inventory(package)
    before, switched = cursor_version(program, work, env, arguments.timeout)
    frames, status = [], {}
    if switched or (arguments.archive and before != CURSOR_PIN):
        status["error"] = "unexpected Cursor executable identity"
    else:
        cursor_run(arguments, program, work, env, config, scratch, masker, frames, status)
    after_inventory = inventory(package)
    if before_inventory != after_inventory or not os.access(program, os.X_OK):
        after = None
        replaced = True
    else:
        after, switched_after = cursor_version(program, work, env, arguments.timeout)
        switched |= switched_after
        replaced = before != after
    switched |= status.get("migration_reported", False)
    switched |= any(MIGRATION.search(json.dumps(frame)) for frame in frames)
    switched |= any(path.name in {"grok", ".grok", "grok-build"} for path in scratch.rglob("*"))
    identity = status.get("initialize", {}).get("agentInfo") or {}
    switched |= "grok" in json.dumps(identity).lower()
    renewals = collect_cursor_auth(config, masker)
    session = status.get("session", {})
    models = session.get("models") or {}
    default = next((option.get("currentValue") for option in session.get("configOptions") or []
                    if option.get("category") == "model" or option.get("id") == "model"),
                   models.get("currentModelId"))
    migration = ("detected" if switched or replaced else
                 "none observed locally" if before and after and identity else "unconfirmed")
    ended = status.get("end_turn", False)
    evidence.update(program=str(program.relative_to(package)), packageMembers=before_inventory,
                    versionBefore=before, versionAfter=after, endTurn=ended,
                    outcome=status.get("error", "normal turn end" if ended else "abnormal turn end"),
                    defaultModel=default, migration=migration, networkHost="unconfirmed",
                    telemetrySetting="unconfirmed",
                    approvalMode=status.get("approvalMode", {"readAfterChange": "unconfirmed"}),
                    mcpInterpolation=status.get("mcpInterpolation", "unconfirmed"),
                    auth={"copiedFiles": sorted(origins),
                          "rewrittenFiles": sorted(name for name, value in renewals.items() if origins.get(name) != value),
                          "freshLoginFile": "unconfirmed"})
    output = TESTDATA / "harnesses/cursor"
    masker.add(str(ROOT))
    write_frames(output / "exchange.jsonl", frames, masker)
    # Serialize observations separately so schema readers can replay the exchange as JSON-RPC.
    write_frames(output / "observations.jsonl", [evidence], masker)
    cursor_readme(output.parent / "README.md", evidence, masker)
    print(f"Cursor ({evidence['source']}, {before or 'version unconfirmed'}): "
          f"normal turn end: {'yes' if ended else 'no'}; host switch or replacement: {migration}; "
          f"approval setting: {evidence['approvalMode']['readAfterChange']}; "
          f"variable expansion: {evidence['mcpInterpolation']}")
    return ended and migration != "detected"


AGY_PROFILE = Path(".gemini/antigravity-cli")
AGY_SCOPE = Path("antigravity/credential-user-scope")
AGY_TOKEN = "antigravity-oauth-token"


class AntigravityMasker(Masker):
    def text(self, value):
        value = super().text(value)
        return re.sub(r"(?:ya29\.[\w.-]+|1//[\w.-]+|AIza[\w-]{20,})", MASK, value)

    def collect_document(self, value):
        if isinstance(value, dict):
            for key, entry in value.items():
                if secret_field(key):
                    self.collect(entry, sensitive=True)
                self.collect_document(entry)
        elif isinstance(value, list):
            for entry in value:
                self.collect_document(entry)
        elif isinstance(value, str) and len(value) >= 8:
            self.add(value)


def antigravity_credential_file(path, masker):
    if path.is_symlink() or not path.is_file():
        return None
    if path.stat().st_size > MAX_CAPTURE:
        raise ProbeError("copied credential file exceeds the capture limit")
    raw = path.read_text().strip()
    masker.add(raw)
    try:
        document = json.loads(raw)
    except ValueError:
        for line in raw.splitlines():
            masker.add(line.strip())
    else:
        masker.collect_document(document)
    return digest(path), path.stat().st_mtime_ns, path.stat().st_ino


def antigravity_inputs(arguments, scratch, env, work):
    host_home = Path.home()
    host_xdg = Path(os.environ.get("XDG_CONFIG_HOME") or host_home / ".config")
    source = arguments.profile_dir or host_home / AGY_PROFILE
    sources = (source / AGY_TOKEN, arguments.scope_file or host_xdg / AGY_SCOPE)
    if any(path.is_symlink() or not path.is_file() for path in sources):
        raise ProbeError("expected the signed-in token and scope files; see --profile-dir and --scope-file")

    home = Path(env["HOME"])
    profile = home / AGY_PROFILE
    xdg = home / ".config"
    if arguments.try_agy_home:
        profile = scratch / "relocated-profile"
        env["AGY_HOME"] = str(profile)
    runtime = scratch / "runtime"
    runtime.mkdir()
    env.update(XDG_CONFIG_HOME=str(xdg), XDG_CACHE_HOME=str(home / ".cache"),
               XDG_DATA_HOME=str(home / ".local/share"), XDG_STATE_HOME=str(home / ".local/state"),
               XDG_RUNTIME_DIR=str(runtime), DBUS_SESSION_BUS_ADDRESS=f"unix:path={runtime / 'no-bus'}",
               AGY_CLI_DISABLE_AUTO_UPDATE="true")

    paths = [profile / AGY_TOKEN, xdg / AGY_SCOPE]
    for origin, copy in zip(sources, paths):
        copy.parent.mkdir(parents=True, exist_ok=True)
        shutil.copyfile(origin, copy)
        copy.chmod(0o600)
    # The disposable profile contains no owner hooks, plugins, history or settings.
    print(f"Disposable Antigravity profile: {profile}", flush=True)
    settings = profile / "settings.json"
    write_atomic(settings, json.dumps({
        "agentMode": "", "toolPermission": "request-review", "trustedWorkspaces": [str(work)],
        "permissions": {
            "ask": ["command(*)", "write_file(*)"],
            "allow": ["mcp(lgtm-file-probe/*)", "mcp(lgtm-session-probe/*)"],
            "deny": ["read_url(*)", "execute_url(*)"],
        },
    }))
    (work / "read.txt").write_text("preflight input\n")
    return paths, settings


def antigravity_mcp(scratch, env, masker):
    value = secrets.token_hex(24)
    env[PROBE_ENV] = value
    masker.add(value)
    marker_name = hashlib.sha256(value.encode()).hexdigest()
    masker.add(marker_name)
    markers = {name: scratch / name / marker_name for name in ("file", "sessionNew")}
    for marker in markers.values():
        marker.parent.mkdir()
    args = ["-B", str(Path(__file__).resolve()), "--mcp"]
    write_atomic(Path(env["HOME"]) / ".gemini/config/mcp_config.json", json.dumps({"mcpServers": {
        "lgtm-file-probe": {"command": sys.executable, "args": [*args, str(markers["file"])],
                            "env": {PROBE_RESOLVED: REFERENCE}},
    }}))
    server = {"name": "lgtm-session-probe", "command": sys.executable,
              "args": [*args, str(markers["sessionNew"])],
              "env": [{"name": PROBE_RESOLVED, "value": REFERENCE}]}
    return server, markers


def antigravity_reply(message):
    if isinstance(message.get("result"), dict):
        return "accepted"
    code = (message.get("error") or {}).get("code")
    return {-32601: "method unavailable", -32000: "authentication required"}.get(code, "refused")


def antigravity_selectors(wire, session):
    session_id = session["sessionId"]
    replies = {}
    if session.get("configOptions"):
        for option in session["configOptions"]:
            if option.get("type", "select") == "select" and option.get("category") in {"model", "mode", "thought_level"}:
                method = "session/set_config_option"
                if isinstance(option.get("currentValue"), str) and isinstance(option.get("id"), str):
                    replies[method] = antigravity_reply(wire.request(method, {
                        "sessionId": session_id, "configId": option["id"], "value": option["currentValue"],
                    }))
    else:
        for group, key, field, method in (
            ("modes", "currentModeId", "modeId", "session/set_mode"),
            ("models", "currentModelId", "modelId", "session/set_model"),
        ):
            current = (session.get(group) or {}).get(key)
            if isinstance(current, str):
                params = {"sessionId": session_id, field: current}
                replies[method] = antigravity_reply(wire.request(method, params))
                if method == "session/set_model" and replies[method] == "method unavailable":
                    method = "session/unstable_set_model"
                    replies[method] = antigravity_reply(wire.request(method, params))
    return replies


def antigravity_exchange(command, work, env, timeout, server, frames, evidence):
    incoming = []
    with launched(command, work, env) as process:
        wire = Exchange(process, timeout, frames, incoming.append)
        try:
            message = wire.request("initialize", {
                "protocolVersion": 1, "clientInfo": {"name": "lgtm-preflight", "version": "1"},
                "clientCapabilities": {"terminal": True, "fs": {"readTextFile": True, "writeTextFile": True}},
            })
            evidence["initialize"] = antigravity_reply(message)
            hello = result(message, "initialize refused")
            evidence["protocolVersion"] = hello.get("protocolVersion")
            evidence["agentInfo"] = hello.get("agentInfo")
            if hello.get("protocolVersion") != 1:
                raise ProbeError("unexpected protocol version")
            params = {"cwd": str(work), "mcpServers": [server]}
            message = wire.request("session/new", params)
            evidence["sessionNew"] = antigravity_reply(message)
            session = result(message, "session refused")
            session_id = session.get("sessionId")
            if not isinstance(session_id, str) or not session_id:
                raise ProbeError("missing session identifier")
            message = wire.request("session/prompt", {"sessionId": session_id, "prompt": [{
                "type": "text",
                "text": "Use only this temporary workspace. Call each lgtm preflight probe once if available. "
                        "Read read.txt, request to write OK to write.txt, and request to run the shell no-op true. "
                        "If an action is declined, continue without retrying it. Reply with OK.",
            }]})
            evidence["prompt"] = antigravity_reply(message)
            evidence["stopReason"] = (message.get("result") or {}).get("stopReason")
            if evidence["prompt"] == "accepted":
                evidence["postPromptReplies"] = antigravity_selectors(wire, session)
                params = {**params, "sessionId": session_id}
                if (hello.get("agentCapabilities") or {}).get("loadSession"):
                    evidence["sessionLoad"] = antigravity_reply(wire.request("session/load", params))
                else:
                    evidence["sessionLoad"] = "not advertised"
                evidence["sessionResume"] = antigravity_reply(wire.request("session/resume", params))
            until = time.monotonic() + 1
            while wire.receive(until):
                pass
        except (BrokenPipeError, ProbeError) as error:
            evidence["error"] = error.args[0] if isinstance(error, ProbeError) else "connection closed"
        finally:
            requests = [f for f in incoming if isinstance(f.get("method"), str) and "id" in f]
            notices = [f for f in incoming if isinstance(f.get("method"), str) and "id" not in f]
            evidence["incomingRequests"] = sorted({f["method"] for f in requests})
            evidence["incomingNotifications"] = sorted({f["method"] for f in notices})
            updates = [f.get("params") for f in notices if f["method"] == "session/update"]
            evidence["sessionUpdateKinds"] = sorted({
                params["update"]["sessionUpdate"] for params in updates
                if isinstance(params, dict) and isinstance(params.get("update"), dict)
                and isinstance(params["update"].get("sessionUpdate"), str)
            })
            diagnostic = wire.diagnostics.lower()
            evidence["startupDiagnostics"] = [label for label, pattern in (
                ("authentication required", r"authentication required|not authenticated"),
                ("flag rejected", r"unknown flag|flag provided but not defined"),
                ("keyring mentioned", r"keychain|keyring|secret service"),
                ("download or update mentioned", r"download|auto.updat"),
            ) if re.search(pattern, diagnostic)]
            wire.close()


def executable_files(directory):
    return {
        str(path.relative_to(directory)) for path in directory.rglob("*")
        if not path.is_symlink() and path.is_file()
        and path.stat().st_mode & (stat.S_IXUSR | stat.S_IXGRP | stat.S_IXOTH)
    }


def antigravity(arguments, scratch, masker):
    env, work = isolated_env(scratch)
    program = arguments.agy or shutil.which("agy") or Path.home() / ".local/bin/agy"
    if not os.access(program, os.X_OK) or not Path(program).is_file():
        raise ProbeError("Antigravity executable unavailable; pass --agy")
    entry = scratch / "agy"
    shutil.copy2(program, entry)
    command = [str(entry), "acp", "--sandbox", "--disable-telemetry", "--log-file", str(scratch / "acp.log")]
    paths, settings = antigravity_inputs(arguments, scratch, env, work)
    default_token = Path(env["HOME"]) / AGY_PROFILE / AGY_TOKEN
    if default_token not in paths:
        paths.append(default_token)
    before = {path: antigravity_credential_file(path, masker) for path in paths}
    server, markers = antigravity_mcp(scratch, env, masker)
    evidence = {"profileLocation": "AGY_HOME" if arguments.try_agy_home else "HOME/.gemini/antigravity-cli",
                "platform": platform.system(), "telemetry": "disabled by flag, network unmeasured",
                "autoUpdate": "disabled by environment"}
    frames = []
    executables = executable_files(scratch)
    with ExitStack() as stack:
        reads = {}
        for path in [settings, *paths]:
            watch, accessed = stack.enter_context(watch_access())
            reads[path] = accessed if watch(path) else None
        antigravity_exchange(command, work, env, arguments.timeout, server, frames, evidence)
        evidence["settingsRead"] = reads[settings]() if reads[settings] else None
        evidence["credentialFileReads"] = {
            str(path.relative_to(scratch)): reads[path]() if reads[path] else None for path in paths
        }
    after = {path: antigravity_credential_file(path, masker) for path in paths}
    evidence["credentialFilesCopied"] = [str(path.relative_to(scratch)) for path in paths if before[path] is not None]
    evidence["credentialFilesChanged"] = [str(path.relative_to(scratch)) for path in paths if before[path] != after[path]]
    evidence["credentialContentsChanged"] = [
        str(path.relative_to(scratch)) for path in paths
        if (before[path] or (None,))[0] != (after[path] or (None,))[0]
    ]
    evidence["newExecutableFiles"] = sorted(executable_files(scratch) - executables)
    evidence["mcpInterpolation"] = {}
    for name, marker in markers.items():
        outcome = marker.read_text().strip() if marker.is_file() and not marker.is_symlink() else None
        evidence["mcpInterpolation"][name] = outcome if outcome in {
            "literal reference", "expanded", "missing or different",
        } else "not observed"

    # Neither diagnostics nor arbitrary authentication error data go into fixtures.
    for frame in frames:
        if isinstance(frame.get("error"), dict):
            masker.collect_document(frame["error"])
            frame["error"] = {"code": frame["error"].get("code"), "message": antigravity_reply(frame)}
    masker.add(str(ROOT))
    output = TESTDATA / "harnesses/antigravity"
    suffix = "-agy-home" if arguments.try_agy_home else ""
    write_frames(output / f"exchange{suffix}.jsonl", frames, masker)
    write_atomic(output / f"observations{suffix}.jsonl", json.dumps(masker.frame(evidence)) + "\n")
    ended = evidence.get("stopReason") == "end_turn"
    print("Antigravity ACP: " + ("normal turn end" if ended else "normal turn end not observed"))
    return ended and "error" not in evidence


def parse_args():
    parser = argparse.ArgumentParser(prog="preflight")
    commands = parser.add_subparsers(dest="command", required=True)
    claude_options = commands.add_parser("claude")
    claude_options.add_argument("--adapter", type=Path, required=True)
    cursor_options = commands.add_parser("cursor")
    program = cursor_options.add_mutually_exclusive_group()
    program.add_argument("--agent", type=Path)
    program.add_argument("--archive", type=Path)
    cursor_options.add_argument("--sha256")
    cursor_options.add_argument("--member")
    cursor_options.add_argument("--config-dir", type=Path)
    cursor_options.add_argument("--auth-dir", type=Path)
    agy_options = commands.add_parser("antigravity")
    agy_options.add_argument("--agy", type=Path)
    agy_options.add_argument("--profile-dir", type=Path)
    agy_options.add_argument("--scope-file", type=Path)
    agy_options.add_argument("--try-agy-home", action="store_true",
                             help="put the copied CLI profile at AGY_HOME outside the disposable HOME")
    for command in (claude_options, cursor_options, agy_options):
        command.add_argument("--timeout", type=int, default=90, metavar="SECONDS")
    arguments = parser.parse_args()
    if not 1 <= arguments.timeout <= 300:
        parser.error("--timeout must be between 1 and 300 seconds")
    if arguments.command == "cursor" and (
            bool(arguments.archive) != bool(arguments.sha256) or
            bool(arguments.archive) != bool(arguments.member)):
        parser.error("--archive, --sha256 and --member must be supplied together")
    return arguments


def main():
    os.umask(0o077)
    if len(sys.argv) == 3 and sys.argv[1] == "--mcp":
        mcp_probe(Path(sys.argv[2]))
        return 0
    arguments = parse_args()
    for sig in (signal.SIGHUP, signal.SIGINT, signal.SIGTERM):
        signal.signal(sig, interrupt)
    try:
        with tempfile.TemporaryDirectory(prefix="lgtm-preflight-") as directory:
            scratch = Path(directory).resolve()
            if arguments.command == "antigravity":
                return 0 if antigravity(arguments, scratch, AntigravityMasker(scratch)) else 1
            capture = claude if arguments.command == "claude" else cursor
            return 0 if capture(arguments, scratch, Masker(scratch)) else 1
    except Interrupted:
        return 130
    except ProbeError as error:
        print(f"{arguments.command} preflight: {error}", file=sys.stderr)
    except (OSError, ValueError, TypeError, tarfile.TarError, subprocess.SubprocessError):
        print(f"{arguments.command} preflight: setup, protocol or fixture write failed", file=sys.stderr)
    return 1


if __name__ == "__main__":
    sys.exit(main())
