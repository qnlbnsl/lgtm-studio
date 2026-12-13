"""The driver of the checks of the real Claude Code program: it runs the real terminal program under a
pseudo-terminal of 120 columns and 40 rows against the local substitute (mockapi.py), in a network
namespace that has only the loopback interface, with a throwaway profile.

Every run has a folder runs/<name>/, new in the run, whose name is one of the table's, with:
  term.bytes       every byte that the program wrote to its terminal
  timeline.jsonl   the output chunks, the keys sent, the screens read and notes, each with its time
  hooks.jsonl      every hook that ran, with its start time and its input (written by hook.sh)
  api/             the substitute's request log and the body of each request
  screens/         the drawn screen at named moments
  transcripts/     the session's transcript files, copied before the profile is deleted
  result.json      what the check observed
"""
import codecs
import fcntl
import hashlib
import json
import os
import pty
import re
import select
import shutil
import signal
import socket
import struct
import sys
import termios
import threading
import time
import unicodedata
import uuid

import mockapi

HERE = os.path.dirname(os.path.abspath(__file__))
# The checks run only the copy of the program that run.sh installed in the output folder, and only
# after its digest was checked again here (checked_program).
PROGRAM = os.path.join(HERE, "bin", "claude")
PINNED_SHA256 = "4c00839cf46beb2b38ec310105f2d538f7f9321fe46c636299b74bcab94626b1"
RUNS = os.path.join(HERE, "runs")
COLS, ROWS = 120, 40
FAKE_KEY = "sk-ant-api03-not-a-real-key-real-program-check-00000000000000000"
PRODUCTION_HOOKS = ["SessionStart", "UserPromptSubmit", "Stop", "StopFailure", "SessionEnd", "PermissionRequest",
                    "PostToolUse"]


MOUNT = "/mnt/real-program-check"


def isolate():
    """Re-run this script in a network namespace with loopback only, as the ordinary user.

    The output folder, which holds a copy of these scripts, is also mounted at /mnt/real-program-check
    inside a private mount namespace. The program refuses to load instruction files below a path that
    is laid out like a session's scratch folder, so it must see a neutral path. Every byte still lands
    in the output folder, and the mount exists only for the processes of the check.
    """
    if os.environ.get("REAL_CHECK_ISOLATED") == "1":
        # The marker only says that this is the second run of the script. The isolation itself is
        # proven before any program starts.
        prove_isolated()
        return
    env = dict(os.environ, REAL_CHECK_ISOLATED="1", REAL_CHECK_ACCOUNT=os.path.basename(os.path.expanduser("~")))
    inner = ("ip link set lo up && mount -t tmpfs none /mnt && mkdir %s && mount --bind \"$0\" %s && "
             "exec unshare -U --map-user=%d --map-group=%d \"$@\"" % (MOUNT, MOUNT, os.getuid(), os.getgid()))
    script = os.path.join(MOUNT, os.path.basename(sys.argv[0]))
    os.execvpe("unshare", ["unshare", "-rnm", "sh", "-c", inner, HERE, sys.executable, "-B", script, *sys.argv[1:]], env)


def prove_isolated():
    """Stop the check unless this process sees the loopback interface and no other one, and runs
    from the neutral mount of the output folder. No variable of the environment counts as proof."""
    names = sorted(name for _, name in socket.if_nameindex())
    if names != ["lo"]:
        raise SystemExit(f"drv: the check is not isolated; it sees the network interfaces {names}")
    if HERE != MOUNT:
        raise SystemExit(f"drv: the check does not run from {MOUNT}")


_checked = None


def checked_program():
    """Return the copy of the program after checking its digest, once for each process."""
    global _checked
    prove_isolated()
    if _checked is None:
        digest = hashlib.sha256()
        with open(PROGRAM, "rb") as handle:
            for block in iter(lambda: handle.read(1 << 20), b""):
                digest.update(block)
        expected = os.environ.get("REAL_CHECK_SHA256") or PINNED_SHA256
        if digest.hexdigest() != expected:
            raise SystemExit("drv: the copy of the program has another digest than the pinned one")
        _checked = PROGRAM
    return _checked


class Emulator:
    """A small terminal emulator: enough of the control sequences to hold the drawn screen."""

    def __init__(self, cols, rows):
        self.resize(cols, rows, clear=True)
        self.state, self.params, self.saved, self.alt = "text", "", (0, 0), None

    def resize(self, cols, rows, clear=False):
        old = [] if clear else self.grid
        self.cols, self.rows = cols, rows
        self.grid = [[" "] * cols for _ in range(rows)]
        for y, line in enumerate(old[:rows]):
            for x, cell in enumerate(line[:cols]):
                self.grid[y][x] = cell
        self.x = min(getattr(self, "x", 0), cols - 1)
        self.y = min(getattr(self, "y", 0), rows - 1)
        self.top, self.bottom, self.wrap = 0, rows - 1, False

    def lines(self):
        return ["".join(cell for cell in line if cell != "").rstrip() for line in self.grid]

    def text(self):
        return "\n".join(self.lines())

    def scroll_up(self, count=1):
        for _ in range(count):
            del self.grid[self.top]
            self.grid.insert(self.bottom, [" "] * self.cols)

    def scroll_down(self, count=1):
        for _ in range(count):
            del self.grid[self.bottom]
            self.grid.insert(self.top, [" "] * self.cols)

    def linefeed(self):
        if self.y == self.bottom:
            self.scroll_up()
        elif self.y < self.rows - 1:
            self.y += 1

    def put(self, char):
        width = 2 if unicodedata.east_asian_width(char) in ("W", "F") else 1
        if unicodedata.combining(char) or unicodedata.category(char) in ("Mn", "Me", "Cf"):
            return
        if self.wrap or self.x + width > self.cols:
            self.x, self.wrap = 0, False
            self.linefeed()
        self.grid[self.y][self.x] = char
        if width == 2 and self.x + 1 < self.cols:
            self.grid[self.y][self.x + 1] = ""
        self.x += width
        if self.x >= self.cols:
            self.x, self.wrap = self.cols - 1, True

    def feed(self, text):
        for char in text:
            state = self.state
            if state == "text":
                if char == "\x1b":
                    self.state = "esc"
                elif char == "\r":
                    self.x, self.wrap = 0, False
                elif char == "\n":
                    self.wrap = False
                    self.linefeed()
                elif char == "\b":
                    self.x, self.wrap = max(0, self.x - 1), False
                elif char == "\t":
                    self.x = min(self.cols - 1, (self.x // 8 + 1) * 8)
                elif char >= " " and char != "\x7f":
                    self.put(char)
            elif state == "esc":
                if char == "[":
                    self.state, self.params = "csi", ""
                elif char in "]P_^X":
                    self.state = "string"
                elif char in "()*+#%":
                    self.state = "skip"
                else:
                    if char == "7":
                        self.saved = (self.x, self.y)
                    elif char == "8":
                        self.x, self.y = self.saved
                    elif char == "M":
                        if self.y == self.top:
                            self.scroll_down()
                        else:
                            self.y = max(0, self.y - 1)
                    elif char == "D":
                        self.linefeed()
                    elif char == "E":
                        self.x = 0
                        self.linefeed()
                    elif char == "c":
                        self.resize(self.cols, self.rows, clear=True)
                        self.x = self.y = 0
                    self.state = "text"
            elif state == "skip":
                self.state = "text"
            elif state == "string":
                if char == "\x07":
                    self.state = "text"
                elif char == "\x1b":
                    self.state = "string-esc"
            elif state == "string-esc":
                self.state = "text" if char == "\\" else "string"
            elif state == "csi":
                if "\x40" <= char <= "\x7e":
                    self.csi(self.params, char)
                    self.state = "text"
                else:
                    self.params += char

    def csi(self, params, final):
        private = params[:1] in ("?", ">", "<", "=")
        body = params[1:] if private else params
        body = "".join(c for c in body if c.isdigit() or c == ";")
        numbers = [int(p) if p else 0 for p in body.split(";")] if body else []

        def arg(index, default=1):
            return numbers[index] if index < len(numbers) and numbers[index] else default

        self.wrap = False
        if private:
            if final in "hl" and params[0] == "?" and any(n in (1049, 47, 1047) for n in numbers):
                if final == "h" and self.alt is None:
                    self.alt = ([line[:] for line in self.grid], self.x, self.y)
                    self.grid = [[" "] * self.cols for _ in range(self.rows)]
                    self.x = self.y = 0
                elif final == "l" and self.alt is not None:
                    grid, self.x, self.y = self.alt
                    self.alt = None
                    self.grid = [[" "] * self.cols for _ in range(self.rows)]
                    for y, line in enumerate(grid[:self.rows]):
                        for x, cell in enumerate(line[:self.cols]):
                            self.grid[y][x] = cell
            return
        if final == "A":
            self.y = max(0, self.y - arg(0))
        elif final in "Be":
            self.y = min(self.rows - 1, self.y + arg(0))
        elif final in "Ca":
            self.x = min(self.cols - 1, self.x + arg(0))
        elif final == "D":
            self.x = max(0, self.x - arg(0))
        elif final == "E":
            self.x, self.y = 0, min(self.rows - 1, self.y + arg(0))
        elif final == "F":
            self.x, self.y = 0, max(0, self.y - arg(0))
        elif final in "G`":
            self.x = min(self.cols - 1, arg(0) - 1)
        elif final == "d":
            self.y = min(self.rows - 1, arg(0) - 1)
        elif final in "Hf":
            self.y, self.x = min(self.rows - 1, arg(0) - 1), min(self.cols - 1, arg(1) - 1)
        elif final == "J":
            mode = numbers[0] if numbers else 0
            if mode == 0:
                self.erase_line(0)
                for y in range(self.y + 1, self.rows):
                    self.grid[y] = [" "] * self.cols
            elif mode == 1:
                self.erase_line(1)
                for y in range(self.y):
                    self.grid[y] = [" "] * self.cols
            else:
                self.grid = [[" "] * self.cols for _ in range(self.rows)]
        elif final == "K":
            self.erase_line(numbers[0] if numbers else 0)
        elif final == "L":
            if self.top <= self.y <= self.bottom:
                for _ in range(arg(0)):
                    del self.grid[self.bottom]
                    self.grid.insert(self.y, [" "] * self.cols)
        elif final == "M":
            if self.top <= self.y <= self.bottom:
                for _ in range(arg(0)):
                    del self.grid[self.y]
                    self.grid.insert(self.bottom, [" "] * self.cols)
        elif final == "P":
            line = self.grid[self.y]
            del line[self.x:self.x + arg(0)]
            line.extend([" "] * (self.cols - len(line)))
        elif final == "@":
            line = self.grid[self.y]
            for _ in range(arg(0)):
                line.insert(self.x, " ")
            del line[self.cols:]
        elif final == "X":
            for x in range(self.x, min(self.cols, self.x + arg(0))):
                self.grid[self.y][x] = " "
        elif final == "S":
            self.scroll_up(arg(0))
        elif final == "T":
            self.scroll_down(arg(0))
        elif final == "r":
            self.top = arg(0) - 1
            self.bottom = (numbers[1] if len(numbers) > 1 and numbers[1] else self.rows) - 1
            if not 0 <= self.top < self.bottom < self.rows:
                self.top, self.bottom = 0, self.rows - 1
            self.x = self.y = 0
        elif final == "s":
            self.saved = (self.x, self.y)
        elif final == "u":
            self.x, self.y = self.saved

    def erase_line(self, mode):
        line = self.grid[self.y]
        if mode == 0:
            line[self.x:] = [" "] * (self.cols - self.x)
        elif mode == 1:
            line[:self.x + 1] = [" "] * (self.x + 1)
        else:
            line[:] = [" "] * self.cols


class Check:
    """One run folder, its substitute and its profile."""

    def __init__(self, name):
        if not re.fullmatch(r"[a-z][a-z0-9_]*", name):
            raise ValueError(f"the check name {name!r} is no name of the table")
        self.name = name
        self.dir = os.path.join(RUNS, name)
        # The folder is new in this run: a folder of the same name fails the check, and nothing is
        # deleted.
        os.makedirs(RUNS, exist_ok=True)
        os.mkdir(self.dir)
        for sub in ("ctl", "screens", "profile/.claude", "tree/work"):
            os.makedirs(os.path.join(self.dir, sub))
        self.home = os.path.join(self.dir, "profile")
        self.config = os.path.join(self.home, ".claude")
        self.parent = os.path.join(self.dir, "tree")
        self.work = os.path.join(self.parent, "work")
        self.api = mockapi.Substitute(os.path.join(self.dir, "api"))
        self.timeline = open(os.path.join(self.dir, "timeline.jsonl"), "a", buffering=1)
        self.timeline_lock = threading.Lock()
        self.result = {"check": name, "program": None, "observations": {}}
        self.sessions = []
        open(os.path.join(self.dir, "hooks.jsonl"), "a").close()

    def path(self, relative):
        return os.path.join(self.dir, relative)

    def write(self, relative, content, mode=None):
        path = self.path(relative)
        os.makedirs(os.path.dirname(path), exist_ok=True)
        with open(path, "w") as handle:
            handle.write(content)
        if mode:
            os.chmod(path, mode)
        return path

    def note(self, kind, **fields):
        with self.timeline_lock:
            self.timeline.write(json.dumps({"t": time.time(), "kind": kind, **fields}) + "\n")

    def observe(self, key, value):
        self.result["observations"][key] = value
        self.note("observation", key=key, value=value)
        print(f"  [{self.name}] {key}: {json.dumps(value)[:600]}", flush=True)

    # -- hooks

    def ctl(self, label, out=None, exit=None, sleep=None, stderr=None):
        """Steer what the hook with this label does from now on. None removes a file."""
        for suffix, value in (("out", out), ("exit", exit), ("sleep", sleep), ("stderr", stderr)):
            path = self.path(f"ctl/{label}.{suffix}")
            if value is None:
                if os.path.exists(path):
                    os.remove(path)
            else:
                temporary = path + ".new"
                with open(temporary, "w") as handle:
                    handle.write(value if isinstance(value, str) else json.dumps(value))
                os.replace(temporary, path)

    def hooks(self, label=None, done=False):
        records = []
        with open(self.path("hooks.jsonl")) as handle:
            for line in handle:
                try:
                    record = json.loads(line)
                except ValueError:
                    continue
                if bool(record.get("done")) != done:
                    continue
                if label is None or record["label"] == label:
                    records.append(record)
        return records

    def wait_hooks(self, label, count, timeout=30):
        end = time.time() + timeout
        while time.time() < end:
            found = self.hooks(label)
            if len(found) >= count:
                return found
            time.sleep(0.05)
        raise TimeoutError(f"{self.name}: waited for {count} {label} hooks, saw {len(self.hooks(label))}")

    def wait_mains(self, count, timeout=30):
        end = time.time() + timeout
        while time.time() < end:
            found = self.api.mains()
            if len(found) >= count:
                return found
            time.sleep(0.05)
        raise TimeoutError(f"{self.name}: waited for {count} main requests, saw {len(self.api.mains())}")

    def hook_command(self, label):
        return f"'{os.path.join(HERE, 'hook.sh')}' '{self.dir}' {label}"

    def settings(self, events=PRODUCTION_HOOKS, extra_hooks=None, permission_timeout=86400, more=None,
                 permission_fields=None):
        """The settings of the program's command line, as claudeNativeSettings builds them."""
        table = {}
        for event in events:
            entry = {"type": "command", "command": self.hook_command(event)}
            if event == "PermissionRequest":
                if permission_timeout is not None:
                    entry["timeout"] = permission_timeout
                entry.update(permission_fields or {})
            table[event] = [{"hooks": [entry]}]
        for event, groups in (extra_hooks or {}).items():
            table.setdefault(event, []).extend(groups)
        status = os.path.join(self.config, "lgtm-status.json")
        settings = {
            "hooks": table,
            "statusLine": {"type": "command", "command": f"umask 077; p='{status}'; /bin/cat > \"$p.$$\" && /bin/mv -f \"$p.$$\" \"$p\""},
            "disableRemoteControl": True, "remoteControlAtStartup": False,
            "syncClaudeAiSkills": False, "syncClaudeAiPlugins": False,
            "disableClaudeAiConnectors": True, "autoMemoryEnabled": False,
            "apiKeyHelper": 'printf %s "$LGTM_CLAUDE_API_KEY"',
        }
        settings.update(more or {})
        return settings

    def seed_profile(self, work=None):
        """The first-run answers, as seedClaudeProfile writes them."""
        profile = {"hasCompletedOnboarding": True, "theme": "dark",
                   "projects": {work or self.work: {"hasTrustDialogAccepted": True}}}
        with open(os.path.join(self.config, ".claude.json"), "w") as handle:
            json.dump(profile, handle)

    def env(self, more=None):
        env = {
            "PATH": "/usr/local/bin:/usr/bin:/bin", "HOME": self.home, "CLAUDE_CONFIG_DIR": self.config,
            "TERM": "xterm-256color", "LANG": "C.UTF-8", "SHELL": "/bin/bash", "USER": "check", "LOGNAME": "check",
            "TMPDIR": os.path.join(self.dir, "tmp"),
            "ANTHROPIC_BASE_URL": f"http://127.0.0.1:{self.api.port}",
            "LGTM_CLAUDE_API_KEY": FAKE_KEY,
            "HTTPS_PROXY": f"http://127.0.0.1:{self.api.proxy_port}",
            "HTTP_PROXY": f"http://127.0.0.1:{self.api.proxy_port}",
            "NO_PROXY": "127.0.0.1,localhost",
            "DISABLE_AUTOUPDATER": "1", "DISABLE_TELEMETRY": "1", "DISABLE_ERROR_REPORTING": "1",
            "DISABLE_BUG_COMMAND": "1", "CLAUDE_CODE_DISABLE_NONESSENTIAL_TRAFFIC": "1",
            "CLAUDE_CODE_DISABLE_AUTO_MEMORY": "1", "ENABLE_CLAUDEAI_MCP_SERVERS": "false",
            "CLAUDE_CODE_DISABLE_FEEDBACK_SURVEY": "1",
        }
        os.makedirs(env["TMPDIR"], exist_ok=True)
        env.update(more or {})
        return env

    def start(self, session=None, resume=False, setting_sources_empty=True, settings=None, args=None, env=None,
              cwd=None, model="sonnet", mode=None, wait_ready=True, debug=True):
        """Start the program as prepareClaudeNative launches it."""
        session = session or str(uuid.uuid4())
        self.seed_profile(cwd)
        command = [checked_program(), "--resume" if resume else "--session-id", session]
        if setting_sources_empty:
            command += ["--setting-sources", ""]
        command += ["--strict-mcp-config", "--settings", json.dumps(settings if settings is not None else self.settings())]
        if model:
            command += ["--model", model]
        if mode:
            command += ["--permission-mode", mode]
        if debug:
            command += ["--debug-file", self.path(f"debug-{len(self.sessions) + 1}.log")]
        command += args or []
        program = Program(self, command, self.env(env), cwd or self.work, session)
        self.sessions.append(program)
        if wait_ready:
            program.wait_ready()
        return program

    def finish(self):
        """Stop what runs, keep the transcripts, delete the profile, write the result, mask paths."""
        for program in self.sessions:
            program.kill()
        self.result["program"] = self.result.get("program") or program_version()
        self.result["requests"] = [{k: entry[k] for k in ("n", "kind", "path", "model", "messages")}
                                   for entry in self.api.requests]
        self.result["other_hosts_asked"] = self.api.proxied()
        self.result["paths_other_than_messages"] = sorted({entry["path"] for entry in self.api.requests
                                                           if entry["kind"] == "other"})
        projects = os.path.join(self.config, "projects")
        if os.path.isdir(projects):
            shutil.copytree(projects, self.path("transcripts"), dirs_exist_ok=True)
        status = os.path.join(self.config, "lgtm-status.json")
        if os.path.exists(status):
            shutil.copy(status, self.path("status-line-last.json"))
        listing = []
        for root, _, files in os.walk(self.config):
            for name in files:
                listing.append(os.path.relpath(os.path.join(root, name), self.config))
        self.write("profile-files.txt", "\n".join(sorted(listing)) + "\n")
        shutil.rmtree(self.home, ignore_errors=True)
        shutil.rmtree(self.path("tmp"), ignore_errors=True)
        with open(self.path("result.json"), "w") as handle:
            json.dump(self.result, handle, indent=1)
        self.timeline.close()
        self.api.log.close()
        self.api.proxy_log.close()
        mask_folder(self.dir)
        print(f"[{self.name}] done", flush=True)


def program_version():
    import subprocess
    out = subprocess.run([checked_program(), "--version"], capture_output=True, text=True, timeout=60,
                         env={"PATH": "/usr/bin:/bin", "HOME": "/nonexistent", "DISABLE_AUTOUPDATER": "1"})
    return out.stdout.strip()


def mask_folder(folder):
    """Replace the output folder's path and the account's name in every kept text file."""
    forms = [(HERE, "<out>"), (re.sub(r"[^A-Za-z0-9]", "-", HERE), "-out-")]
    account = os.environ.get("REAL_CHECK_ACCOUNT") or os.path.basename(os.path.expanduser("~"))
    if account and len(account) > 3:
        forms.append((account, "<account>"))
    for root, dirs, files in os.walk(folder, topdown=False):
        for name in files:
            path = os.path.join(root, name)
            try:
                with open(path, "rb") as handle:
                    data = handle.read()
            except OSError:
                continue
            masked = data
            if name.endswith(".bytes"):
                # A recording keeps its length, so that the offsets of the timeline stay true.
                if account and len(account) > 3:
                    masked = masked.replace(account.encode(), b"x" * len(account.encode()))
                if masked != data:
                    with open(path, "wb") as handle:
                        handle.write(masked)
                continue
            for old, new in forms:
                masked = masked.replace(old.encode(), new.encode())
                masked = masked.replace(json.dumps(old)[1:-1].encode(), new.encode())
            if masked != data:
                with open(path, "wb") as handle:
                    handle.write(masked)
        for name in dirs + files:
            for old, new in forms[1::2]:
                if old in name:
                    os.rename(os.path.join(root, name), os.path.join(root, name.replace(old, new)))
                    break


class Program:
    """One run of the program under a pseudo-terminal."""

    def __init__(self, check, command, env, cwd, session):
        self.check, self.session, self.cwd = check, session, cwd
        self.emulator = Emulator(COLS, ROWS)
        self.lock = threading.Lock()
        self.offset = 0
        self.status = None
        self.changed = time.time()
        index = len(check.sessions) + 1
        self.bytes_path = check.path("term.bytes" if index == 1 else f"term-{index}.bytes")
        self.bytes = open(self.bytes_path, "ab", buffering=0)
        check.note("start", command=command[1:], cwd=cwd, bytes=os.path.basename(self.bytes_path),
                   env={k: v for k, v in env.items() if k != "LGTM_CLAUDE_API_KEY"})
        self.pid, self.fd = pty.fork()
        if self.pid == 0:
            try:
                os.chdir(cwd)
                os.execve(command[0], command, env)
            finally:
                os._exit(127)
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", ROWS, COLS, 0, 0))
        self.decoder = codecs.getincrementaldecoder("utf-8")("replace")
        self.reader = threading.Thread(target=self.read, daemon=True)
        self.reader.start()

    def read(self):
        while True:
            try:
                ready, _, _ = select.select([self.fd], [], [], 0.2)
                if not ready:
                    continue
                block = os.read(self.fd, 65536)
            except (OSError, ValueError):
                break
            if not block:
                break
            now = time.time()
            # The keeper answers the program's question for the cursor position in the same way.
            if b"\x1b[6n" in block:
                try:
                    os.write(self.fd, b"\x1b[1;1R")
                except OSError:
                    pass
            self.bytes.write(block)
            with self.lock:
                self.emulator.feed(self.decoder.decode(block))
                self.check.note("out", offset=self.offset, length=len(block))
                self.offset += len(block)
                self.changed = now

    # -- reading

    def lines(self):
        with self.lock:
            return self.emulator.lines()

    def screen(self):
        return "\n".join(self.lines())

    def snap(self, name):
        text = self.screen()
        self.check.write(f"screens/{name}.txt", text + "\n")
        self.check.note("screen", name=name)
        return text

    def editor(self):
        """The rows of the input box: the lines between the two long rules at the bottom, and the footer."""
        lines = self.lines()
        rules = [i for i, line in enumerate(lines) if re.fullmatch(r"─{8,}.*", line.strip()) or
                 re.fullmatch(r"[╭╰]?─{8,}[╮╯]?", line.strip())]
        if len(rules) < 2:
            return None
        top, bottom = rules[-2], rules[-1]
        footer = [line for line in lines[bottom + 1:] if line.strip()]
        return {"box": lines[top + 1:bottom], "footer": footer, "above": [l for l in lines[max(0, top - 3):top]]}

    def wait(self, predicate, timeout=30, what="a screen"):
        end = time.time() + timeout
        while time.time() < end:
            if self.status is None:
                self.poll()
            value = predicate(self.screen())
            if value:
                return value
            time.sleep(0.05)
        self.snap("timeout-" + re.sub(r"[^a-z0-9]+", "-", what.lower())[:40])
        raise TimeoutError(f"{self.check.name}: waited for {what}")

    def wait_text(self, text, timeout=30):
        flat = re.sub(r"\s+", "", text)
        return self.wait(lambda screen: flat in re.sub(r"\s+", "", screen), timeout, text)

    def wait_gone(self, text, timeout=30):
        flat = re.sub(r"\s+", "", text)
        return self.wait(lambda screen: flat not in re.sub(r"\s+", "", screen), timeout, "no " + text)

    def quiet(self, seconds=0.8, timeout=30):
        """Wait until the program has written nothing for a while."""
        end = time.time() + timeout
        while time.time() < end:
            with self.lock:
                still = time.time() - self.changed
            if still >= seconds:
                return
            time.sleep(0.05)

    def idle_box(self):
        editor = self.editor()
        return bool(editor and editor["box"] and editor["box"][0].startswith("❯") and
                    not any("esc to interrupt" in line for line in editor["footer"] + editor["above"]))

    def wait_ready(self, timeout=90):
        self.check.wait_hooks("SessionStart", len([p for p in self.check.sessions if p is not self]) + 1, timeout)
        self.wait(lambda _: self.idle_box(), timeout, "the first prompt box")
        self.quiet(1.0)

    def wait_idle(self, timeout=30):
        self.wait(lambda _: self.idle_box(), timeout, "an idle prompt box")
        self.quiet(0.5)

    # -- writing

    def send(self, data, note=None):
        if isinstance(data, str):
            data = data.encode()
        now = time.time()
        os.write(self.fd, data)
        self.check.note("keys", data=data.decode("latin-1"), note=note)
        return now

    def type(self, text, pause=0.5):
        self.send(text)
        time.sleep(pause)

    def submit(self, text, pause=0.5):
        """Type a prompt and press Enter, as the keeper does. Returns the time of the Enter."""
        self.type(text, pause)
        return self.send("\r", "enter")

    def paste(self, text, pause=0.5):
        self.send("\x1b[200~" + text + "\x1b[201~", "bracketed paste")
        time.sleep(pause)

    def resize(self, cols, rows):
        fcntl.ioctl(self.fd, termios.TIOCSWINSZ, struct.pack("HHHH", rows, cols, 0, 0))
        with self.lock:
            self.emulator.resize(cols, rows)
        self.check.note("resize", cols=cols, rows=rows)

    # -- the end

    def poll(self):
        if self.status is None:
            try:
                pid, status = os.waitpid(self.pid, os.WNOHANG)
            except ChildProcessError:
                pid, status = self.pid, 0
            if pid:
                self.status = os.waitstatus_to_exitcode(status)
                self.check.note("exit", code=self.status)
        return self.status

    def wait_exit(self, timeout=20):
        end = time.time() + timeout
        while time.time() < end:
            if self.poll() is not None:
                return self.status
            time.sleep(0.05)
        return None

    def exit(self, timeout=20):
        """Type /exit and wait for the program's end."""
        self.type("/exit", 0.5)
        self.send("\r", "enter")
        return self.wait_exit(timeout)

    def kill(self):
        if self.poll() is None:
            for sig in (signal.SIGTERM, signal.SIGKILL):
                try:
                    os.killpg(self.pid, sig)
                except (ProcessLookupError, PermissionError):
                    break
                if self.wait_exit(3) is not None:
                    break
        try:
            os.close(self.fd)
        except OSError:
            pass
        self.reader.join(2)
        try:
            self.bytes.close()
        except OSError:
            pass


def texts_of(value):
    """Every string inside a JSON value, for a search of marker sentences."""
    if isinstance(value, str):
        yield value
    elif isinstance(value, dict):
        for item in value.values():
            yield from texts_of(item)
    elif isinstance(value, list):
        for item in value:
            yield from texts_of(item)


def find_marker(body, marker):
    """Where a marker appears in a request body: the system prompt, or a message with its role and wrapper."""
    places = []
    system = body.get("system")
    for index, part in enumerate(system if isinstance(system, list) else [system]):
        text = part.get("text", "") if isinstance(part, dict) else (part or "")
        if marker in text:
            places.append({"where": "system", "index": index, "around": around(text, marker)})
    for index, message in enumerate(body.get("messages") or []):
        content = message.get("content")
        parts = content if isinstance(content, list) else [{"type": "text", "text": content}]
        for part_index, part in enumerate(parts):
            for text in texts_of(part):
                if marker in text:
                    places.append({"where": "messages", "message": index, "role": message.get("role"),
                                   "part": part_index, "part_type": part.get("type"),
                                   "around": around(text, marker)})
    return places


def around(text, marker, before=260, after=200):
    at = text.find(marker)
    return text[max(0, at - before):at + len(marker) + after]
