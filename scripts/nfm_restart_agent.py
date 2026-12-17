#!/usr/bin/env python3
"""Host-only, single-service restart control. Run as root with Python -I -B."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import socket
import pwd
import sqlite3
import subprocess
from contextlib import closing
import stat
import struct
import sys
import tempfile
import threading
import time

HOME = Path(__file__).resolve().parent
CONTROL = HOME / "control"
PIN = HOME / "deployment.json"
MOUNT = "/run/nfm-restart"
sys.path.insert(0, str(HOME))
import apply_storage_watches as sync


def require(check):
    sync.require(check, "deployment_changed")


def digest(path):
    require(path.resolve() == path and path.is_file() and path.stat().st_size < 4 << 20)
    return hashlib.sha256(path.read_bytes()).hexdigest()


def deployment(container):
    """Pin the trusted installation, excluding only the generated watch binds."""
    labels = container["Config"]["Labels"]
    require(labels["com.docker.compose.service"] == sync.SERVICE and not container["HostConfig"]["Privileged"])
    user = container["Config"]["User"]
    account = sync.service_account(container)
    base = Path(labels["com.docker.compose.project.working_dir"])
    require(base.is_absolute() and base.resolve() == base)
    binds = sync.mounts(container)
    require(binds.get(MOUNT) == (str(CONTROL), False))
    cfg = Path(binds["/etc/nfm"][0]) / "config.json"
    require(base in cfg.parents and not binds["/etc/nfm"][1])
    config_digest = digest(cfg)
    admin = json.loads(cfg.read_text()).get("administration") or {}
    require(account.casefold() not in {u.casefold() for u in (admin.get("users") or [])})
    manifest = []
    old = {k: v for k, v in binds.items() if k.startswith(sync.PREFIX)}
    generated = False
    for name in labels["com.docker.compose.project.config_files"].split(","):
        layer = Path(name)
        require(base in layer.parents and not generated)
        checksum = digest(layer)
        if layer.name == sync.LAYER:
            require(old and layer.stat().st_uid == 0 and layer.parent.stat().st_uid == 0)
            require(json.loads(layer.read_text()) == sync.override(old))
            generated = True
        else:
            manifest.append([name, checksum])
    require(manifest and bool(old) == generated)
    env = base / ".env"
    return {
        "container": container["Name"].lstrip("/"), "user": user,
        "service_account": account,
        "project": labels["com.docker.compose.project"], "working_dir": str(base),
        "image": container["Image"], "config": config_digest, "layers": manifest,
        "environment": digest(env) if env.exists() else "",
        "mounts": {k: list(v) for k, v in binds.items() if k not in old},
    }


WATCH_LIMIT = 131072
KERNEL_LIMIT = Path("/proc/sys/fs/inotify/max_user_watches")


def watch_mode():
    marker = CONTROL / "watch-limit-v1"
    if not marker.exists():
        return None
    meta = marker.lstat()
    require(stat.S_ISREG(meta.st_mode) and meta.st_uid == os.geteuid() and not meta.st_mode & 0o022
            and meta.st_size < 64)
    mode = marker.read_text(encoding="ascii").strip()
    require(mode in ("available", "enabled"))
    return mode


def write_watch_mode(mode):
    require(mode in ("available", "enabled"))
    with tempfile.NamedTemporaryFile(dir=str(CONTROL), delete=False) as f:
        f.write((mode + "\n").encode("ascii"))
        f.flush()
        os.fchmod(f.fileno(), 0o644)
        os.fsync(f.fileno())
    os.replace(f.name, CONTROL / "watch-limit-v1")


def kernel_limit():
    value = int(KERNEL_LIMIT.read_text(encoding="ascii"))
    require(value > 0)
    return value


def ensure_watch_limit():
    # Fixed target only. Never lower a larger administrator setting.
    current = kernel_limit()
    if current < WATCH_LIMIT:
        KERNEL_LIMIT.write_text(str(WATCH_LIMIT) + "\n", encoding="ascii")
        require(kernel_limit() >= WATCH_LIMIT)


class WatchAdjustment:
    def __init__(self):
        self.before = None
        self.mode = None

    def apply(self):
        self.mode = watch_mode()
        require(self.mode is not None)
        self.before = kernel_limit()
        ensure_watch_limit()
        if self.mode != "enabled":
            write_watch_mode("enabled")

    def rollback(self):
        if self.before is None:
            return
        if self.mode == "available":
            write_watch_mode("available")
        if self.before < WATCH_LIMIT and kernel_limit() == WATCH_LIMIT:
            KERNEL_LIMIT.write_text(str(self.before) + "\n", encoding="ascii")
            require(kernel_limit() == self.before)


def access_ready():
    path = HOME / "setup_watch_access.py"
    return (path.is_file() and path.resolve() == path and path.stat().st_uid == 0
            and not path.stat().st_mode & 0o022 and (CONTROL / "watch-access-v1").is_file())


def selected_access(mask, desired, saved):
    bindings = iter(desired.items())
    selected, watches = {}, []
    for i, watch in enumerate(saved.get("storage_watches", [])):
        if not (watch["media"] or watch["finalize"]):
            continue
        key, value = next(bindings)
        if mask & (1 << i):
            selected[key] = value
            watches.append(watch)
            mask ^= 1 << i
    require(mask == 0 and watches and next(bindings, None) is None)
    return selected, {"storage_watches": watches}


class AccessAdjustment:
    def __init__(self, mask, ticket):
        self.mask, self.ticket, self.targets = mask, ticket, []

    def prepare(self, prior, desired, saved):
        require(access_ready())
        import setup_watch_access as access
        self.prior = prior
        self.account = sync.service_account(prior)
        chosen, scope = selected_access(self.mask, desired, saved)
        self.chosen = chosen
        targets = [access.Target(p, r, self.account) for p, r in access.permissions(chosen, scope).items()]
        require(targets and any(t.missing for t in targets))
        # Never grant on a redirected path, a separate filesystem or a special NAS directory.
        for t in targets:
            require(t.path.is_absolute() and t.path.resolve(strict=True) == t.path
                    and not any(a.startswith(("@", "#", ".")) for a in t.path.parts[2:]))
            require(t.path.stat().st_dev == Path(*t.path.parts[:2]).stat().st_dev)
        self.targets = targets
        log = HOME / "access-backups"
        log.mkdir(mode=0o700, exist_ok=True)
        require(log.resolve() == log and log.stat().st_uid == 0 and not log.stat().st_mode & 0o077)
        receipt = {"pin": digest(PIN), "bindings": self.chosen,
                   "targets": [[str(t.path), t.inode, t.original, t.required] for t in targets]}
        access.private_file(log / (self.ticket + ".json"), json.dumps(receipt).encode())

    def apply(self):
        require(sync.service_account(self.prior) == self.account)
        for t in self.targets:
            t.apply()

    def verify(self, container):
        import setup_watch_access as access
        require(sync.service_account(container) == self.account)
        for t in self.targets:
            with t.open() as fd:
                t.verify(access.acl(fd))
        results = sync.probe_access(container, self.chosen)
        require(not results["read_denied"] and not results["write_denied"])

    def rollback(self):
        failed = False
        for t in reversed(self.targets):
            try:
                t.undo()
            except Exception:
                failed = True
        require(not failed)


def parse(line):
    found = re.fullmatch(rb"(restart|watch-limit|access-[a-f0-9]{32}) ([a-f0-9]{64}) ([a-f0-9]{64})\n", line)
    require(found is not None)
    return tuple(value.decode("ascii") for value in found.groups())


def record(ticket, revision, state):
    temp = CONTROL / "receipt.tmp"
    data = {"ticket": ticket, "revision": revision, "state": state, "updated": int(time.time())}
    temp.write_text(json.dumps(data), encoding="ascii")
    temp.chmod(0o644)
    temp.replace(CONTROL / "receipt.json")


def reason(exc):
    code = str(exc) if isinstance(exc, ValueError) else ""
    if code == "active_tasks_try_later":
        return "active_transfer"
    if code in {"settings_changed", "settings_changed_during_restart"}:
        return "revision_changed"
    if code in {"missing_or_redirected_directory", "source_not_mapped", "unsafe_directory",
                "invalid_directory", "overlapping_watches", "ambiguous_share"}:
        return "invalid_directory"
    if code in {"deployment_changed", "unexpected_compose_changes", "unexpected_service"}:
        return "deployment_changed"
    return "failed"


def playback_record(state, share_id, publication):
    """The client cannot select a path, login or command on the host."""
    source = state / "nfm.db"
    require(source.resolve(strict=True) == source)
    with closing(sqlite3.connect(source.as_uri() + "?mode=ro", uri=True, timeout=0.5)) as db:
        # DSM SQLite 3.40 rejects the existing JSON expression indexes if
        # trusted_schema is disabled during initial schema loading. Inspect only
        # ordinary tables in the read-only database before the restricted JOIN.
        db.execute("PRAGMA query_only=ON")
        tables = {"video_shares", "videos", "video_assets", "video_publications"}
        present = db.execute("""SELECT name, sql FROM main.sqlite_master
             WHERE type='table' AND name IN ('video_shares','videos','video_assets','video_publications')""")
        require({name for name, sql in present if sql and sql.upper().startswith("CREATE TABLE ")} == tables)
        db.execute("PRAGMA trusted_schema=OFF")

        def allow(action, table, column, schema, origin):
            if origin is None and (action == sqlite3.SQLITE_SELECT or
                                   action == sqlite3.SQLITE_READ and schema == "main" and table in tables):
                return sqlite3.SQLITE_OK
            return sqlite3.SQLITE_DENY

        db.set_authorizer(allow)
        row = db.execute("""SELECT s.owner,s.root_id,a.path,a.identity,a.size_bytes,a.modified_ms
             FROM video_shares s JOIN videos v ON v.id=s.video_id
             JOIN video_assets a ON a.id=v.current_asset_id AND a.root_id=s.root_id
             JOIN video_publications p ON p.id=v.published_asset_id AND p.video_id=v.id
                AND p.source_asset_id=a.id AND p.root_id=s.root_id
             WHERE s.id=? AND s.revoked_ms=0 AND s.expires_ms>? AND p.id=?
               AND a.identity<>a.read_identity""", (share_id, int(time.time()*1000), publication)).fetchone()
    require(row is not None)
    return row


def playback_scope(binds, key, settings, root_id, relative):
    mount = Path(binds[sync.PREFIX + key][0])
    require(mount.is_absolute() and len(mount.parts) >= 3)
    volume, share = mount.parts[1:3]
    require(re.fullmatch(r"volume[1-9][0-9]*", volume) and share.lower() not in sync.EXCLUDED)
    require(not share.startswith(("-", "@", ".")) and sync.relative(share) == (share,))
    names = sync.relative(relative)
    require(names and names[-1].lower().endswith((".mov", ".mp4")))
    for w in settings.get("storage_watches", []):
        directory = w["location_directory"]
        parts = sync.relative(directory) + sync.relative(w["directory"])
        if not w["media"] or parts != mount.parts[3:] or sync.key(volume, share, "/".join(parts)) != key:
            continue
        rid = w["root_id"]
        if directory:
            rid = "dsm-folder-" + sync.key(rid, directory)
        if w["directory"] or directory and not w["root_id"].startswith("dsm-folder-"):
            rid = "watch-" + key
        prefix = sync.relative(w.get("media_directory", ""))
        require(root_id == rid and len(names) > len(prefix) and names[:len(prefix)] == prefix)
        return mount.joinpath(*names), share
    require(False)


def nas_info(tool, name):
    return subprocess.run(["/usr/syno/sbin/" + tool, "--get", name], check=True, timeout=1,
                          stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, stdin=subprocess.DEVNULL,
                          env={"PATH": "/usr/bin:/bin", "LC_ALL": "C"}).stdout.decode("utf-8")


def allowed_account(owner, share):
    match = re.fullmatch(r"nas-([1-9][0-9]{0,9})-([a-f0-9]{16})", owner)
    require(match and int(match[1]) >= 1024)
    account = pwd.getpwuid(int(match[1]))
    name = account.pw_name
    require(name and not name.startswith("-") and name.lower() != "guest" and
            hashlib.sha256(name.encode()).hexdigest()[:16] == match[2])
    require(re.search(r"(?m)^\s*Expired\s*:\s*\[false\]\s*$", nas_info("synouser", name)))
    # Only support DSM shares whose SMB access is controlled by filesystem ACL.
    # Do not guess a separate SMB allow/deny list on other installations.
    info = nas_info("synoshare", share)
    for field in ("ACL", "WinShare", "Skip smb perm"):
        require(re.search(r"(?m)^\s*" + field + r"\s*\.+\[yes\]\s*$", info))
    return account.pw_uid


def check_read():
    """One short-lived child, no privileged opens or file contents returned."""
    uid, filename, identity, size, modified = json.loads(sys.stdin.buffer.read(16384))
    require(isinstance(uid, int) and uid >= 1024)
    account = pwd.getpwuid(uid)
    os.initgroups(account.pw_name, account.pw_gid)
    os.setgid(account.pw_gid)
    os.setuid(uid)
    require(os.getuid() == uid and os.geteuid() == uid)
    parts = Path(filename).parts
    require(len(parts) >= 4 and parts[0] == "/" and ".." not in parts)
    flags = os.O_PATH | os.O_DIRECTORY | os.O_NOFOLLOW
    fd = os.open("/", flags)
    for part in parts[1:-1]:
        child = os.open(part, flags, dir_fd=fd)
        os.close(fd)
        fd = child
    target = os.open(parts[-1], os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK, dir_fd=fd)
    result = os.fstat(target)
    require(stat.S_ISREG(result.st_mode) and result.st_size == size and
            result.st_mtime_ns // 1000000 == modified and "%x:%x" % (result.st_dev, result.st_ino) == identity)


def verify_playback(binds, share_id, publication, key):
    state = Path(binds["/var/lib/nfm"][0])
    owner, root, relative, identity, size, modified = playback_record(state, share_id, publication)
    target, share = playback_scope(binds, key, sync.read_settings(state), root, relative)
    uid = allowed_account(owner, share)
    proof = json.dumps([uid, str(target), identity, size, modified]).encode()
    subprocess.run([sys.executable, "-I", "-B", str(Path(__file__).resolve()), "--check-read"],
                   input=proof, check=True, timeout=1, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)


class Agent:
    def __init__(self, pinned):
        self.pinned = pinned
        self.name = pinned["container"]
        self.uid = int(pinned["user"].split(":")[0])
        self.worker = None
        self.ticket = ""
        self.operation = None
        self.cooldown = 0.0
        self.playback_peer = None

    def guard(self, inspected):
        require(deployment(inspected) == self.pinned)

    def apply(self, ticket, revision, operation="restart"):
        state = "checking"

        def report(value):
            nonlocal state
            state = value
            record(ticket, revision, value)

        try:
            report("checking")
            time.sleep(0.8)  # Let the app flush the HTTP acceptance before a fast stop.
            adjustment = WatchAdjustment() if operation == "watch-limit" else None
            if operation.startswith("access-"):
                adjustment = AccessAdjustment(int(operation[7:], 16), ticket)
            sync.synchronize(self.name, True, revision=revision, guard=self.guard,
                             progress=report, adjustment=adjustment)
            report("ready")
        except Exception as exc:
            if state != "restored":
                report(reason(exc))
        finally:
            if state in {"ready", "restored", "failed"}:
                self.cooldown = time.monotonic() + 15
            print("NFM restart:", state, flush=True)

    def handle(self, connection):
        credentials = connection.getsockopt(socket.SOL_SOCKET, socket.SO_PEERCRED, struct.calcsize("3i"))
        pid, uid, _ = struct.unpack("3i", credentials)
        require(uid == self.uid and pid > 1)
        with connection.makefile("rb") as stream:
            line = stream.readline(180)
        playback = re.fullmatch(rb"playback ([0-9a-f]{32}) ([0-9a-f]{32}) ([0-9a-f]{32})\n", line)
        if playback:
            # Docker mounts are immutable for the lifetime of a container.
            # Revalidate a changed peer, never cache an ACL decision.
            start = Path("/proc/%d/stat" % pid).read_text().rsplit(")", 1)[1].split()[19]
            if not self.playback_peer or self.playback_peer[:2] != (pid, start):
                container = sync.inspect(self.name)
                require(container["State"]["Pid"] == pid)
                self.guard(container)
                self.playback_peer = (pid, start, sync.mounts(container))
            verify_playback(self.playback_peer[2], *(x.decode("ascii") for x in playback.groups()))
            connection.sendall(b"allowed\n")
            return
        operation, ticket, revision = parse(line)
        current = sync.inspect(self.name)
        require(current["State"]["Pid"] == pid)
        self.guard(current)
        if operation.startswith("access-"):
            require(access_ready())
        if operation == "watch-limit":
            require(watch_mode() is not None)
        if self.ticket == ticket:
            require(self.operation == (operation, revision))
            connection.sendall(b"accepted\n")
            return
        if (self.worker and self.worker.is_alive()) or time.monotonic() < self.cooldown:
            connection.sendall(b"busy\n")
            return
        connection.sendall(b"accepted\n")
        self.ticket = ticket
        self.operation = (operation, revision)
        self.worker = threading.Thread(target=self.apply, args=(ticket, revision, operation))
        self.worker.start()

    def serve(self):
        path = CONTROL / "control.sock"
        if path.exists() or path.is_symlink():
            require(stat.S_ISSOCK(path.lstat().st_mode))
            path.unlink()
        with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as listener:
            listener.bind(str(path))
            os.chown(path, self.uid, -1)
            path.chmod(0o600)
            listener.listen(4)
            while True:
                connection, _ = listener.accept()
                with connection:
                    connection.settimeout(3)
                    try:
                        self.handle(connection)
                    except Exception:
                        # Do not log the request, paths, Docker data or credentials.
                        try:
                            connection.sendall(b"unavailable\n")
                        except OSError:
                            pass


def main():
    os.umask(0o077)
    if sys.argv[1:] == ["--check-read"]:
        check_read()
        return
    parser = argparse.ArgumentParser()
    parser.add_argument("--pin", metavar="CONTAINER", help="bind a new installation once")
    parser.add_argument("--allow-watch-limit", action="store_true", help="enable the fixed watch-limit action when pinning")
    parser.add_argument("--allow-watch-access", action="store_true", help="allow approved service-account ACL changes for selected watch directories")
    args = parser.parse_args()
    require(not args.allow_watch_access or args.pin)
    require(not args.allow_watch_limit or args.pin)
    require(os.geteuid() == 0 and CONTROL.resolve() == CONTROL)
    for path in (HOME, CONTROL, Path(__file__), HOME / "apply_storage_watches.py"):
        require(path.stat().st_uid == 0 and not path.stat().st_mode & 0o022)
    if args.pin:
        require(re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9_.-]*", args.pin))
        pinned = deployment(sync.inspect(args.pin))
        require(pinned["container"] == args.pin)
        with PIN.open("x", encoding="utf-8") as output:
            json.dump(pinned, output)
        if args.allow_watch_access:
            marker = CONTROL / "watch-access-v1"
            with marker.open("x", encoding="ascii") as out:
                out.write("available\n")
            marker.chmod(0o644)
        if args.allow_watch_limit and watch_mode() is None:
            write_watch_mode("available")
        return
    require(PIN.is_file() and not PIN.is_symlink() and PIN.stat().st_uid == 0)
    try:
        if watch_mode() == "enabled":
            ensure_watch_limit()
    except (OSError, ValueError):
        print("NFM watch limit unavailable", flush=True)
    Agent(json.loads(PIN.read_text(encoding="utf-8"))).serve()


if __name__ == "__main__":
    main()
