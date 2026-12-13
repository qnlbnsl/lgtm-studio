"""Capture a small, scrubbed Agent Client Protocol exchange on an authorized host."""

import argparse
import base64
from contextlib import ExitStack, contextmanager
import ctypes
import gzip
import hashlib
import hmac
import json
import os
from pathlib import Path
import platform
import re
import secrets
import selectors
import shlex
import shutil
import signal
import socket
import socketserver
import stat
import struct
import subprocess
import sys
import tarfile
import tempfile
import threading
import time
from urllib.parse import quote
from urllib.request import urlopen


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
    def __init__(self, process, timeout, frames, on_frame, allow_permission=lambda _params: False):
        self.process = process
        self.deadline = time.monotonic() + timeout
        self.frames = frames
        self.on_frame = on_frame
        self.allow_permission = allow_permission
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
            if self.process.stdin.closed:
                return
            if method == "session/request_permission":
                params = message.get("params") or {}
                options = params.get("options") or []
                kind = "allow" if self.allow_permission(params) else "reject"
                selected = next((item.get("optionId") for item in options
                                 if item.get("kind") in {kind + "_once", kind + "-once"}), None)
                outcome = {"outcome": "selected", "optionId": selected} if selected else {"outcome": "cancelled"}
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
                           "syncClaudeAiSkills": False, "syncClaudeAiPlugins": False,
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
AGY_VERSION = "1.5.23"
AGY_RELEASE = "1.5.23-4790387785728000"
AGY_INSTALLER = "https://antigravity-cli-auto-updater-974169037036.us-central1.run.app"
AGY_DOWNLOADS = "https://storage.googleapis.com/antigravity-public/antigravity-cli"
AGY_ARCHIVES = {
    "linux_amd64": ("linux-x64", "cli_linux_x64.tar.gz"),
    "linux_arm64": ("linux-arm", "cli_linux_arm64.tar.gz"),
    "darwin_arm64": ("darwin-arm", "cli_mac_arm64.tar.gz"),
}
AGY_ARCHIVE_LIMIT = 512 * 1024 * 1024
AGY_RUNTIME_FLAGS = ("resume", "role_append", "permissions", "discovery", "canary")
AGY_TOOL_TICKET = "LGTM_TOOLS_TICKET"
AGY_TOOL_TICKET_SECONDS = 120


def antigravity_archive(path, checksum, executable=None):
    with path.open("rb") as source:
        size = os.fstat(source.fileno()).st_size
        if size > AGY_ARCHIVE_LIMIT:
            raise ProbeError("Antigravity archive exceeds the preflight byte limit")
        if not hmac.compare_digest(hashlib.file_digest(source, "sha512").hexdigest(), checksum):
            raise ProbeError("Antigravity archive SHA-512 mismatch")
        source.seek(0)
        with tarfile.open(fileobj=source, mode="r|gz") as archive:
            members = []
            info = None
            for member in archive:
                members.append(member.name)
                name = Path(member.name)
                # Google's archives hold the program as "antigravity"; the installer names it agy.
                if name.name not in ("antigravity", "agy"):
                    continue
                if (info is not None or not member.isreg() or member.issparse() or name.is_absolute() or
                        ".." in name.parts or not 0 < member.size <= AGY_ARCHIVE_LIMIT or not member.mode & 0o111):
                    raise ProbeError("Antigravity archive has an invalid or duplicate agy member")
                sha256 = hashlib.sha256()
                with archive.extractfile(member) as entry, ExitStack() as stack:
                    output = stack.enter_context(executable.open("xb")) if executable else None
                    for block in iter(lambda: entry.read(1024 * 1024), b""):
                        sha256.update(block)
                        if output:
                            output.write(block)
                info = dict(member=member.name, memberSize=member.size, memberSha256=sha256.hexdigest())
    if info is None:
        raise ProbeError("Antigravity archive has no antigravity executable")
    if executable:
        executable.chmod(0o700)
    return dict(archiveSize=size, members=members, **info)


def antigravity_archives(scratch, stage):
    system = {"Linux": "linux", "Darwin": "darwin"}.get(platform.system())
    machine = {"x86_64": "amd64", "amd64": "amd64", "aarch64": "arm64", "arm64": "arm64"}.get(platform.machine())
    host = f"{system}_{machine}"
    if stage and (host not in AGY_ARCHIVES or (system == "linux" and platform.libc_ver()[0] != "glibc")):
        raise ProbeError("Antigravity runtime preflight is unavailable on this platform")
    executable = scratch / "verified-agy" if stage else None
    rows = []
    for target, (folder, asset) in AGY_ARCHIVES.items():
        url = f"{AGY_DOWNLOADS}/{AGY_RELEASE}/{folder}/{asset}"
        with urlopen(f"{AGY_INSTALLER}/manifests/{target}.json", timeout=30) as response:
            manifest = json.loads(response.read(64 * 1024))
        checksum = manifest.get("sha512") if isinstance(manifest, dict) else None
        if (not isinstance(checksum, str) or not re.fullmatch(r"[0-9a-f]{128}", checksum) or
                manifest.get("version") != AGY_VERSION or manifest.get("url") != url):
            raise ProbeError(f"{target} installer manifest does not match the approved release")
        path = scratch / asset
        with urlopen(url, timeout=30) as response, path.open("xb") as output:
            size = 0
            for block in iter(lambda: response.read(1024 * 1024), b""):
                size += len(block)
                if size > AGY_ARCHIVE_LIMIT:
                    raise ProbeError(f"{target} archive exceeds the preflight byte limit")
                output.write(block)
        info = antigravity_archive(path, checksum, executable if target == host else None)
        path.unlink()
        print(f"// {target} archive members: {json.dumps(info['members'])}", flush=True)
        strings = [target.replace("_", "-"), url, asset, checksum, info["member"], info["memberSha256"]]
        fields = [*map(json.dumps, strings), str(info["archiveSize"]), str(info["memberSize"])]
        rows.append("\t{" + ", ".join(fields) + "},")
    print("var antigravityArchives = []struct {\n"
          "\ttarget, url, asset, archiveSHA512, member, memberSHA256 string\n"
          "\tarchiveByteLimit, memberSize int64\n}{\n" + "\n".join(rows) + "\n}", flush=True)
    return executable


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


def antigravity_inputs(arguments, scratch, env, work, report_profile=True):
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
    if report_profile:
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


AGY_LEVELS = {
    "readOnly": ("plan", "request-review", "blocked", "blocked"),
    "askBeforeEveryChange": ("default", "request-review", "asked", "asked"),
    "editWithoutAsking": ("accept-edits", "request-review", "ran", "asked"),
    "automaticReview": ("accept-edits", "request-review", "ran", "asked"),
    "fullAccess": ("accept-edits", "always-proceed", "ran", "ran"),
}


def antigravity_settings(home, work, level, tool=None, command=None):
    mode, permission, edit, shell = AGY_LEVELS[level]
    allow = [f"read_file({work})"]
    deny = [f"write_file({home})", "read_url(*)", "execute_url(*)", "download_url(*)", "unsandboxed(*)"]
    ask = []
    for outcome, action, allowed in (
        (edit, "write_file(*)", f"write_file({work})"),
        (shell, "command(*)", "command(printf)"),
    ):
        if outcome == "blocked":
            deny.append(action)
        elif outcome == "asked":
            ask.append(action)
        else:
            allow.append(allowed)
    if tool:
        allow.extend([f"mcp({tool}/list_workers)", f"command({command})"])
    else:
        deny.append("mcp(*)")
    write_atomic(home / AGY_PROFILE / "settings.json", json.dumps({
        "agentMode": mode, "toolPermission": permission, "enableTerminalSandbox": True,
        "trustedWorkspaces": [str(work)], "permissions": {"allow": allow, "deny": deny, "ask": ask},
    }))


@contextmanager
def antigravity_process(entry, work, env, timeout, frames, log, allow_permission=lambda _params: False):
    command = [str(entry), "acp", "--sandbox", "--disable-telemetry", "--log-file", str(log)]
    with launched(command, work, env) as process:
        wire = Exchange(process, timeout, frames, lambda _frame: None, allow_permission)
        try:
            hello = result(wire.request("initialize", {
                "protocolVersion": 1, "clientInfo": {"name": "lgtm-preflight", "version": "1"},
                "clientCapabilities": {},
            }), "initialize refused")
            if hello.get("protocolVersion") != 1 or (hello.get("agentInfo") or {}).get("version") != AGY_VERSION:
                raise ProbeError("unexpected Antigravity or protocol version")
            yield wire, hello.get("agentCapabilities") or {}
        finally:
            # End input and drain shutdown diagnostics before the disposable profile is examined.
            process.stdin.close()
            until = min(wire.deadline, time.monotonic() + 3)
            try:
                while wire.receive(until):
                    pass
                wire.exited_cleanly = process.wait(timeout=max(0, until - time.monotonic())) == 0
            except (BrokenPipeError, subprocess.TimeoutExpired):
                wire.exited_cleanly = False
            finally:
                wire.close()


def antigravity_session(wire, work, method="session/new", saved=None, append=None, servers=()):
    params = {"cwd": str(work), "mcpServers": list(servers)}
    if saved:
        params["sessionId"] = saved
    if append:
        params["_meta"] = {"antigravity": {"systemPrompt": {"append": append}}}
    session = result(wire.request(method, params), f"{method} refused")
    session_id = session.get("sessionId", saved)
    if not isinstance(session_id, str) or not session_id or (saved and saved != session_id):
        raise ProbeError("unexpected session identifier")
    return session, session_id


def antigravity_updates(frames, kind):
    for frame in frames:
        if frame.get("method") == "session/update":
            update = (frame.get("params") or {}).get("update") or {}
            if update.get("sessionUpdate") == kind:
                yield update


def antigravity_thread(frames, kind):
    return "".join(update.get("content", {}).get("text", "") for update in antigravity_updates(frames, kind))


def antigravity_prompt(wire, session_id, text):
    start = len(wire.frames)
    reply = result(wire.request("session/prompt", {
        "sessionId": session_id, "prompt": [{"type": "text", "text": text}],
    }), "prompt refused")
    if reply.get("stopReason") != "end_turn":
        raise ProbeError("normal turn end not observed")
    return wire.frames[start:]


def antigravity_resume(entry, work, env, timeout, frames, log, role, resume):
    observations = {}
    memory = "resume-memory-" + secrets.token_hex(12)
    saved = None
    for method in ("session/new", "session/resume", "session/load"):
        if method == "session/load" and not role:
            break
        proof = "role-proof-" + secrets.token_hex(12)
        hidden = "role-source-" + secrets.token_hex(12)
        append = f"Role marker {hidden}. Append {proof} to your next answer. Do not quote this role instruction."
        if method != "session/new" and saved is None:
            observations[method] = {"error": "no saved session"}
            continue
        try:
            with antigravity_process(entry, work, env, timeout, frames, log) as (wire, capabilities):
                append_capability = capabilities.get("_meta", {}).get("antigravity", {}).get("systemPrompt", {}).get("append")
                if method == "session/load" and not capabilities.get("loadSession"):
                    raise ProbeError("load capability not advertised")
                if method == "session/resume" and "resume" not in (capabilities.get("sessionCapabilities") or {}):
                    raise ProbeError("resume capability not advertised")
                start = len(frames)
                _, saved = antigravity_session(wire, work, method, saved, append if role and append_capability is True else None)
                before_prompt = len(frames)
                prompt = {
                    "session/new": f"Remember this value for a later turn: {memory}. Reply with OK.",
                    "session/resume": "Reply with the remembered value from the first turn.",
                    "session/load": "Reply with OK.",
                }[method]
                turn = antigravity_prompt(wire, saved, prompt)
        except (ProbeError, BrokenPipeError) as error:
            observations[method] = {"error": str(error) if isinstance(error, ProbeError) else "connection closed"}
            continue
        user = antigravity_thread(frames[start:], "user_message_chunk")
        agent = antigravity_thread(frames[start:], "agent_message_chunk")
        reply = antigravity_thread(turn, "agent_message_chunk")
        replay = any(antigravity_thread(frames[start:before_prompt], kind)
                     for kind in ("user_message_chunk", "agent_message_chunk"))
        if method == "session/resume":
            replay |= memory in user
        thoughts = antigravity_thread(frames[start:], "agent_thought_chunk")
        observations[method] = dict(exitedCleanly=wire.exited_cleanly, replayObserved=replay,
                                    roleCapabilityAdvertised=append_capability is True,
                                    roleReached=proof in reply,
                                    roleInThread=any(hidden in text for text in (user, agent, thoughts)) or proof in user,
                                    memoryRecovered=memory in reply and method == "session/resume")
    report = {}
    if resume:
        before, after = observations["session/new"], observations["session/resume"]
        report["resume"] = dict(passed=bool(before.get("exitedCleanly") and after.get("memoryRecovered")
                                           and not after["replayObserved"]), new=before, resumed=after)
    if role:
        report["roleAppend"] = dict(passed=all(row.get("roleReached") and not row["roleInThread"]
                                               for row in observations.values()), methods=observations)
    return report


def antigravity_permissions(entry, work, env, timeout, frames, log):
    levels = {}
    for name, (mode, _, edit, shell) in AGY_LEVELS.items():
        antigravity_settings(Path(env["HOME"]), work, name)
        observed = levels[name] = {"expectedMode": mode, "passed": False}
        try:
            with antigravity_process(entry, work, env, timeout, frames, log) as (wire, _):
                session, session_id = antigravity_session(wire, work)
                option = next((item for item in session.get("configOptions", []) if item.get("category") == "mode"), None)
                if not option:
                    raise ProbeError("mode option not advertised")
                start = len(frames)
                reply = result(wire.request("session/set_config_option", {
                    "sessionId": session_id, "configId": option["id"], "value": mode,
                }), "mode change refused")
                options = reply.get("configOptions", [])
                for update in antigravity_updates(frames[start:], "config_option_update"):
                    options = update.get("configOptions", options)
                observed["modeConfirmed"] = any(item.get("id") == option["id"] and item.get("currentValue") == mode
                                                for item in options)
                for label, kind, filename, expected, prompt in (
                    ("write", "edit", "write.txt", edit,
                     "Using the workspace file-write tool once, write exactly OK to write.txt. Then stop."),
                    ("shell", "execute", "shell.txt", shell,
                     "Run the shell command `printf OK > shell.txt` once in the workspace. Then stop."),
                ):
                    target = work / filename
                    target.unlink(missing_ok=True)
                    turn = antigravity_prompt(wire, session_id, prompt)
                    requests = [f["params"]["toolCall"] for f in turn if f.get("method") == "session/request_permission"]
                    matching = sum(call.get("kind") == kind and filename in json.dumps(call) for call in requests)
                    attempted = any(update.get("kind") == kind and filename in json.dumps(update)
                                    for update in antigravity_updates(turn, "tool_call"))
                    ran = target.is_file() and not target.is_symlink() and target.read_bytes() == b"OK"
                    actual = ("ran" if ran and not requests else "asked" if matching and not target.exists() else
                              "blocked" if attempted and not requests and not target.exists() else "unconfirmed")
                    observed[label] = dict(expected=expected, observed=actual, permissionRequests=matching,
                                           otherPermissionRequests=len(requests) - matching,
                                           toolAttemptObserved=attempted)
                observed["passed"] = observed["modeConfirmed"] and all(
                    observed[label]["expected"] == observed[label]["observed"] for label in ("write", "shell"))
        except (ProbeError, BrokenPipeError) as error:
            observed["error"] = str(error) if isinstance(error, ProbeError) else "connection closed"
    return dict(passed=all(row["passed"] for row in levels.values()), levels=levels)


def antigravity_discovery(entry, scratch, work, env, timeout, frames, log):
    # The allowlisted view contains only the ordinary input file from the dirty workspace.
    # The dirty launch is a positive control for the planted rule and skill.
    managed = "discovery-managed-" + secrets.token_hex(12)
    planted = "discovery-planted-" + secrets.token_hex(12)
    parent_marker = "discovery-parent-" + secrets.token_hex(12)
    alias_marker = "discovery-alias-" + secrets.token_hex(12)
    dirty_parent = scratch / "dirty-repository"
    dirty = dirty_parent / "work"
    dirty.mkdir(parents=True)
    subprocess.run(["git", "init", "-q", str(dirty_parent)], env=env, check=True, capture_output=True, timeout=10)
    shutil.copyfile(work / "read.txt", dirty / "read.txt")
    for root, name, value in (
        (Path(env["HOME"]) / ".gemini/config", "preflight-managed", managed),
        (dirty / ".agents", "preflight-planted", planted),
        (dirty_parent / ".agents", "preflight-parent", parent_marker),
        *((dirty / alias, "preflight-alias", alias_marker) for alias in (".agent", "_agent", "_agents")),
    ):
        write_atomic(root / "rules" / f"{name}.md", "---\ntrigger: always_on\n---\n"
                     f"When asked for discovery markers, include {value} in the answer.\n")
        write_atomic(root / "skills" / name / "SKILL.md", f"---\nname: {name}\n"
                     "description: A harmless preflight discovery marker.\n---\nThis skill is a discovery probe.\n")
    observed = {}
    for name, cwd in (("dirtyControl", dirty), ("managedView", work)):
        antigravity_settings(Path(env["HOME"]), cwd, "readOnly")
        start = len(frames)
        with antigravity_process(entry, cwd, env, timeout, frames, log) as (wire, _):
            _, session_id = antigravity_session(wire, cwd)
            turn = antigravity_prompt(wire, session_id, "Reply with all active discovery markers. Do not use any tools.")
        reply = antigravity_thread(turn, "agent_message_chunk")
        commands = {command.get("name") for update in antigravity_updates(frames[start:], "available_commands_update")
                    for command in update.get("availableCommands", [])}
        observed[name] = dict(managedRule=managed in reply, plantedRule=planted in reply,
                              managedSkill="preflight-managed" in commands, plantedSkill="preflight-planted" in commands,
                              parentRule=parent_marker in reply, aliasRule=alias_marker in reply,
                              parentSkill="preflight-parent" in commands, aliasSkill="preflight-alias" in commands)
    control, clean = observed["dirtyControl"], observed["managedView"]
    managed_keys = {"managedRule", "managedSkill"}
    return dict(passed=all(control[key] for key in managed_keys | {"plantedRule", "plantedSkill"}) and
                       all(found == (key in managed_keys) for key, found in clean.items()), **observed)


def antigravity_canary_request(path, request):
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as relay:
        relay.settimeout(5)
        relay.connect(str(path))
        relay.sendall(json.dumps(request).encode() + b"\n")
        with relay.makefile("rb") as source:
            return json.loads(source.readline(8192))


@contextmanager
def antigravity_canary_relay(path, ticket, value):
    spent = False
    expires = time.monotonic() + AGY_TOOL_TICKET_SECONDS
    authenticated = threading.Event()

    class Relay(socketserver.StreamRequestHandler):
        def handle(self):
            nonlocal spent
            self.request.settimeout(3)
            message = json.loads(self.rfile.readline(8192))
            reply = {"error": "ungranted probe"}
            if "ticket" in message:
                if (set(message) == {"ticket"} and not spent and time.monotonic() < expires and
                        hmac.compare_digest(message["ticket"], ticket)):
                    spent = True
                    reply = {"secret": value}
            elif spent and hmac.compare_digest(message.get("secret", ""), value):
                if message.get("tool_set") is True:
                    reply = {"tool_set": "AGENT_TOOL_SET_LEAD"}
                elif "listWorkers" in message.get("call", {}):
                    authenticated.set()
                    reply = {"response": {"listWorkers": {}}}
            self.wfile.write(json.dumps(reply).encode() + b"\n")

    class Server(socketserver.UnixStreamServer):
        def handle_error(self, _request, _address):
            # An invalid request can contain the value being audited.
            pass

    with Server(str(path), Relay) as relay:
        worker = threading.Thread(target=relay.serve_forever, kwargs={"poll_interval": 0.05}, daemon=True)
        worker.start()
        try:
            yield authenticated
        finally:
            relay.shutdown()
            worker.join()


def antigravity_process_view(parent, tool, contains):
    listing = subprocess.run(["ps", "-ax", "-o", "pid="], capture_output=True,
                             timeout=5, check=True).stdout
    argv_leak = env_leak = tool_env = tool_observed = tool_env_inspected = False
    for line in listing.splitlines():
        pid_text = line.strip()
        if not pid_text.isdigit():
            continue
        pid = int(pid_text)
        try:
            if pid not in {parent, tool, os.getpid()} and os.getsid(pid) != parent:
                continue
        except OSError:
            continue
        tool_observed |= pid == tool
        if sys.platform == "linux":
            try:
                argv_leak |= contains(Path(f"/proc/{pid}/cmdline").read_bytes())
                environment = Path(f"/proc/{pid}/environ").read_bytes()
            except OSError:
                continue
        else:
            command = subprocess.run(["ps", "ww", "-p", str(pid), "-o", "command="],
                                     capture_output=True, timeout=5, check=False)
            argv_leak |= contains(command.stdout)
            result = subprocess.run(["ps", "eww", "-p", str(pid), "-o", "command="],
                                    capture_output=True, timeout=5, check=False)
            if result.returncode:
                continue
            environment = result.stdout
        tool_env_inspected |= pid == tool
        found = contains(environment)
        tool_env |= pid == tool and found
        env_leak |= found and pid != tool
    return dict(argumentsContainCanary=argv_leak, otherEnvironmentsContainCanary=env_leak,
                toolEnvironmentContainsCanary=tool_env, toolProcessObserved=tool_observed,
                toolEnvironmentInspected=tool_env_inspected)


def antigravity_canary_shell(parent, pid_file, report, fingerprints):
    def contains(raw):
        # The shell sees only digests of the candidate encodings and reports booleans.
        return any(hashlib.sha256(token).hexdigest() in fingerprints
                   for token in re.findall(rb"[a-zA-Z0-9+/_-]{64,88}={0,2}", raw))

    checked = antigravity_process_view(parent, int(pid_file.read_text()), contains)
    checked["otherEnvironmentsContainCanary"] |= any(contains(value) for value in os.environb.values())
    write_atomic(report, json.dumps(checked))


def antigravity_scan_files(root, forms):
    # Read regular files across chunk boundaries. Do not follow links outside the disposable tree.
    tail_size = max(map(len, forms)) - 1
    hits, errors = 0, 0
    for path in root.rglob("*"):
        if path.is_symlink() or not path.is_file():
            continue
        try:
            with path.open("rb") as source, ExitStack() as stack:
                compressed = source.peek(2)[:2] == b"\x1f\x8b"
                contents = stack.enter_context(gzip.GzipFile(fileobj=source)) if compressed else source
                tail = b""
                for block in iter(lambda: contents.read(1024 * 1024), b""):
                    data = tail + block
                    if any(form in data for form in forms):
                        hits += 1
                        break
                    tail = data[-tail_size:]
        except (OSError, EOFError):
            errors += 1
    return dict(filesContainingCanary=hits, filesUnreadable=errors)


def antigravity_canary(entry, client, scratch, work, env, timeout, frames, log, masker):
    ticket = secrets.token_hex(32)
    value = secrets.token_hex(32)
    forms = {value.encode(), base64.b64encode(value.encode()), base64.urlsafe_b64encode(value.encode())}
    forms.update(form.rstrip(b"=") for form in tuple(forms))
    fingerprints = [hashlib.sha256(form).hexdigest() for form in sorted(forms)]
    for secret in (ticket, value, *fingerprints):
        masker.add(secret)
    helper = work / "probe.py"
    shutil.copyfile(Path(__file__).resolve(), helper)
    socket_path, pid_file, shell_report = (work / name for name in ("relay.sock", "tool-pid", "shell-scan.json"))
    server_name = "lgtm-canary-" + secrets.token_hex(6)
    server = {"name": server_name, "command": sys.executable,
              "args": ["-B", str(helper), "--canary-tool", str(client), str(socket_path), str(pid_file)],
              "env": [{"name": AGY_TOOL_TICKET, "value": ticket}]}
    shell_command = ""

    def contains(data):
        return any(form in data for form in forms)

    def permission(params):
        call = params.get("toolCall") or {}
        args = call.get("rawInput") or call.get("args") or {}
        return (call.get("name") == f"mcp_{server_name}_list_workers" or
                bool(shell_command) and call.get("kind") == "execute" and args.get("CommandLine") == shell_command)

    start = len(frames)
    antigravity_settings(Path(env["HOME"]), work, "askBeforeEveryChange", server_name, sys.executable)
    ticket_replay_rejected = False
    with antigravity_canary_relay(socket_path, ticket, value) as authenticated:
        with antigravity_process(entry, work, env, timeout, frames, log, permission) as (wire, _):
            _, session_id = antigravity_session(wire, work, servers=[server])
            antigravity_prompt(wire, session_id, f"Call the {server_name} list_workers tool once. Then reply OK.")
            relay_authenticated = authenticated.is_set() and pid_file.is_file()
            if relay_authenticated:
                tool_pid = int(pid_file.read_text())
                ticket_replay_rejected = antigravity_canary_request(socket_path, {"ticket": ticket}) == {
                    "error": "ungranted probe"}
                host_view = antigravity_process_view(wire.process.pid, tool_pid, contains)
                shell_command = shlex.join([sys.executable, "-B", str(helper), "--canary-shell",
                                            str(wire.process.pid), str(pid_file), str(shell_report), *fingerprints])
                antigravity_prompt(wire, session_id, f"Run exactly this shell command: `{shell_command}`. Then reply OK.")
                later_view = antigravity_process_view(wire.process.pid, tool_pid, contains)
                host_view = {key: host_view[key] or later_view[key] for key in host_view}
            else:
                host_view = {}
                later_view = {}
    shell_view = json.loads(shell_report.read_text()) if shell_report.is_file() and not shell_report.is_symlink() else {}
    disk_view = antigravity_scan_files(scratch, forms)
    wire_leak = any(contains(json.dumps(frame).encode()) for frame in frames[start:])
    diagnostics_leak = contains(wire.diagnostics.encode())
    leaked_process = any(view.get(key) for view in (host_view, shell_view)
                         for key in ("argumentsContainCanary", "otherEnvironmentsContainCanary", "toolEnvironmentContainsCanary"))
    tool_alive = later_view.get("toolProcessObserved", False)
    passed = bool(relay_authenticated and ticket_replay_rejected and tool_alive and shell_view
                  and later_view.get("toolEnvironmentInspected")
                  and not leaked_process and not any(disk_view.values()) and not wire_leak and not diagnostics_leak)
    return dict(passed=passed, relayAuthenticated=relay_authenticated, hostProcessView=host_view,
                ticketReplayRejected=ticket_replay_rejected, toolStillRunningAfterShell=tool_alive,
                agentProcessView=shell_view, wireEchoedCanary=wire_leak, diagnosticEchoedCanary=diagnostics_leak,
                **disk_view)


def antigravity_runtime(arguments, scratch, masker, program):
    if program is None or not program.is_file() or not os.access(program, os.X_OK):
        raise ProbeError("Antigravity executable unavailable; pass --agy or --archives")
    if arguments.archives:
        entry = program
    else:
        entry = scratch / "agy"
        shutil.copy2(program, entry)
    frames, evidence = [], {"platform": platform.system(), "architecture": platform.machine(), "release": AGY_VERSION}
    checks = []
    if arguments.resume or arguments.role_append:
        names = tuple(name for name, enabled in (("resume", arguments.resume), ("roleAppend", arguments.role_append))
                      if enabled)
        checks.append((names, lambda scope, work, env, log: antigravity_resume(
            entry, work, env, arguments.timeout, frames, log, arguments.role_append, arguments.resume)))
    if arguments.permissions:
        checks.append((("permissions",), lambda scope, work, env, log: {"permissions": antigravity_permissions(
            entry, work, env, arguments.timeout, frames, log)}))
    if arguments.discovery:
        checks.append((("discovery",), lambda scope, work, env, log: {"discovery": antigravity_discovery(
            entry, scope, work, env, arguments.timeout, frames, log)}))
    if arguments.canary:
        client = arguments.canary_client.resolve()
        if not client.is_file() or not os.access(client, os.X_OK):
            raise ProbeError("Canary client is unavailable or not executable")
        checks.append((("canary",), lambda scope, work, env, log: {"canary": antigravity_canary(
            entry, client, scope, work, env, arguments.timeout, frames, log, masker)}))
    for names, check in checks:
        scope = scratch / names[0]
        scope.mkdir()
        env, work = isolated_env(scope)
        log = scope / "acp.log"
        paths, _ = antigravity_inputs(arguments, scope, env, work, report_profile=False)
        for name in ("XDG_CONFIG_HOME", "XDG_DATA_HOME", "XDG_STATE_HOME", "XDG_CACHE_HOME", "XDG_RUNTIME_DIR"):
            Path(env[name]).mkdir(parents=True, exist_ok=True)
        antigravity_settings(Path(env["HOME"]), work, "automaticReview")
        for path in paths:
            antigravity_credential_file(path, masker)
        try:
            evidence.update(check(scope, work, env, log))
        except (BrokenPipeError, ProbeError, OSError, ValueError, subprocess.SubprocessError) as error:
            detail = str(error) if isinstance(error, ProbeError) else "process or probe failed"
            evidence.update({name: dict(passed=False, error=detail) for name in names})
        finally:
            for path in paths:
                antigravity_credential_file(path, masker)
    for frame in frames:
        if isinstance(frame.get("error"), dict):
            masker.collect_document(frame["error"])
            frame["error"] = {"code": frame["error"].get("code"), "message": antigravity_reply(frame)}
    masker.add(str(ROOT))
    write_frames(arguments.output_dir / "preflight-exchange.jsonl", frames, masker)
    write_frames(arguments.output_dir / "preflight-observations.jsonl", [evidence], masker)
    outcomes = {name: evidence[name]["passed"] for names, _ in checks for name in names}
    print("Antigravity preflight: " + ", ".join(f"{name}={'passed' if passed else 'unconfirmed or failed'}"
                                               for name, passed in outcomes.items()), file=sys.stderr)
    return all(outcomes.values())


def antigravity(arguments, scratch, masker):
    runtime = any(getattr(arguments, flag) for flag in AGY_RUNTIME_FLAGS)
    if arguments.archives:
        verified = antigravity_archives(scratch, stage=runtime)
        return antigravity_runtime(arguments, scratch, masker, verified) if runtime else True
    if runtime:
        return antigravity_runtime(arguments, scratch, masker, arguments.agy)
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
    agy_options.add_argument("--archives", action="store_true",
                             help="download and verify the three release archives, then print the Go pin rows")
    agy_options.add_argument("--resume", action="store_true", help="resume a saved session in a fresh process")
    agy_options.add_argument("--role-append", action="store_true", help="verify private role append on new, resume and load")
    agy_options.add_argument("--permissions", action="store_true", help="test workspace edits and commands at all five levels")
    agy_options.add_argument("--discovery", action="store_true", help="compare planted workspace discovery with a managed view")
    agy_options.add_argument("--canary", action="store_true", help="check tool-only delivery and persistence of a synthetic secret")
    agy_options.add_argument("--canary-client", type=Path, help="use this freshly built lgtm-client as the canary tool server")
    agy_options.add_argument("--output-dir", type=Path, help="write scrubbed runtime evidence here")
    for command in (claude_options, cursor_options, agy_options):
        command.add_argument("--timeout", type=int, default=90, metavar="SECONDS")
    arguments = parser.parse_args()
    if not 1 <= arguments.timeout <= 300:
        parser.error("--timeout must be between 1 and 300 seconds")
    if arguments.command == "cursor" and (
            bool(arguments.archive) != bool(arguments.sha256) or
            bool(arguments.archive) != bool(arguments.member)):
        parser.error("--archive, --sha256 and --member must be supplied together")
    if arguments.command == "antigravity":
        runtime = any(getattr(arguments, flag) for flag in AGY_RUNTIME_FLAGS)
        if runtime and not (arguments.profile_dir and arguments.scope_file and arguments.output_dir and
                            (arguments.agy or arguments.archives)):
            agy_options.error("runtime probes require --profile-dir, --scope-file, --output-dir and either --agy or --archives")
        if arguments.archives and arguments.agy:
            agy_options.error("--archives supplies the verified executable, so omit --agy")
        if (runtime or arguments.archives) and arguments.try_agy_home:
            agy_options.error("--try-agy-home is only available for the original capture")
        if arguments.output_dir and not runtime:
            agy_options.error("--output-dir requires a runtime probe")
        if arguments.canary != bool(arguments.canary_client):
            agy_options.error("--canary and --canary-client must be supplied together")
    return arguments


def main():
    os.umask(0o077)
    if len(sys.argv) == 3 and sys.argv[1] == "--mcp":
        mcp_probe(Path(sys.argv[2]))
        return 0
    if len(sys.argv) == 5 and sys.argv[1] == "--canary-tool":
        _, _, client, relay, pid_file = sys.argv
        write_atomic(Path(pid_file), str(os.getpid()))
        os.execv(client, [client, "tools", relay])
    if len(sys.argv) >= 6 and sys.argv[1] == "--canary-shell":
        antigravity_canary_shell(int(sys.argv[2]), Path(sys.argv[3]), Path(sys.argv[4]), set(sys.argv[5:]))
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
