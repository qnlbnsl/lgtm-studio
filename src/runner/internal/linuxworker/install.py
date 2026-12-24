"""Replace only the worker executable inside Studio's registered distribution."""

import fcntl
import hashlib
import json
import os
import pwd
import signal
import stat
import subprocess
import sys
import tempfile


def require(ok):
    if not ok:
        raise RuntimeError("worker update refused")


def trusted(path, kind):
    info = os.lstat(path)
    require(kind(info.st_mode) and info.st_uid == os.geteuid() and not info.st_mode & 0o6022)
    return info


def busy(current):
    # A keeper can outlive the runner that held the enrollment lock.
    for pid in os.listdir("/proc"):
        if pid.isdecimal():
            try:
                if os.readlink("/proc/" + pid + "/exe") == current:
                    return True
            except (FileNotFoundError, ProcessLookupError):
                pass
    return False


def interrupt(signum, frame):
    protect_cleanup()
    raise InterruptedError("worker update interrupted")


def protect_cleanup():
    # This one-shot installer runs no more children after this point.
    signal.pthread_sigmask(signal.SIG_BLOCK, (signal.SIGTERM, signal.SIGHUP))


def install(directory, old, new, size, digest, invoke, end_agents=False):
    # Keep the lock on the directory across the rename. Never run either
    # runner as root, including its version, status or isolation checks.
    current = os.path.join(directory, "lgtm-runner")
    parent = os.open(directory, os.O_DIRECTORY | os.O_NOFOLLOW)
    try:
        fcntl.flock(parent, fcntl.LOCK_EX | fcntl.LOCK_NB)
        original = trusted(current, stat.S_ISREG)
        require(invoke(current, "version").strip() == old)
        before = identity(invoke(current, "linux-worker-guest", old, "status"))
        signal.signal(signal.SIGTERM, interrupt)
        signal.signal(signal.SIGHUP, interrupt)
        fd, staged = tempfile.mkstemp(dir=directory, prefix=".lgtm-stage-")
        backup = staged + ".previous"
        try:
            with os.fdopen(fd, "wb") as out:
                received = hashlib.sha256()
                while size > 0:
                    chunk = sys.stdin.buffer.read(min(size, 1 << 20))
                    require(chunk)
                    received.update(chunk)
                    out.write(chunk)
                    size -= len(chunk)
                require(not sys.stdin.buffer.read(1) and received.hexdigest() == digest)
                out.flush()
                os.fchmod(fd, 0o755)
                os.fsync(fd)
            require(invoke(staged, "version").strip() == new)
            require(os.path.samestat(original, trusted(current, stat.S_ISREG)))
            if busy(current):
                if end_agents:
                    invoke(current, "linux-worker-guest", old, "end-agents")
                if not end_agents or busy(current):
                    print("worker-busy")
                    sys.exit(75)
            require(not os.path.lexists(backup))
            try:
                os.link(current, backup, follow_symlinks=False)
                os.fsync(parent)
                os.replace(staged, current)
                os.fsync(parent)
                after = identity(invoke(current, "linux-worker-guest", new, "status"))
                require(after == before)
                invoke(current, "linux-worker-guest", new, "check")
                protect_cleanup()
            except BaseException:
                # A signal can arrive on either side of the rename. Renaming
                # two links to the same inode would leave the backup behind.
                protect_cleanup()
                if os.path.lexists(backup):
                    require(os.path.samestat(original, trusted(backup, stat.S_ISREG)))
                    if os.path.samestat(original, trusted(current, stat.S_ISREG)):
                        os.unlink(backup)
                    else:
                        os.replace(backup, current)
                    os.fsync(parent)
                raise
            os.unlink(backup)
            os.fsync(parent)
        finally:
            if os.path.lexists(staged):
                os.unlink(staged)
    finally:
        os.close(parent)


def identity(raw):
    result = json.loads(raw)
    enrolled = result["enrolled"]
    address = result.get("address", "")
    machine = result.get("machineId", "")
    require(result["state"] == "ready" and type(enrolled) is bool)
    require(bool(address) == enrolled and bool(machine) == enrolled)
    return enrolled, address, machine


def main():
    require(os.geteuid() == 0)
    for directory in ("/", "/usr", "/usr/local", "/usr/local/bin"):
        trusted(directory, stat.S_ISDIR)
    user = pwd.getpwnam("lgtm")
    require(user.pw_uid != 0 and user.pw_gid != 0 and user.pw_dir == "/var/lib/lgtm-worker")

    def invoke(*args):
        env = dict(HOME=user.pw_dir, USER="lgtm", LOGNAME="lgtm",
                   PATH="/usr/local/bin:/usr/bin:/bin", LANG="C.UTF-8")
        return subprocess.run(args, user=user.pw_uid, group=user.pw_gid, extra_groups=(),
                              cwd="/", env=env, stdin=subprocess.DEVNULL,
                              stdout=subprocess.PIPE, stderr=subprocess.DEVNULL,
                              check=True, timeout=90, text=True).stdout

    old, new, size, digest, *options = sys.argv[1:]
    require(options in ([], ["--end-agents"]))
    install("/usr/local/bin", old, new, int(size), digest, invoke, bool(options))


if __name__ == "__main__":
    main()
