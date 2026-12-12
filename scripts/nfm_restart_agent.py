#!/usr/bin/env python3
"""Host-only, single-service restart control. Run as root with Python -I -B."""
import argparse
import hashlib
import json
import os
from pathlib import Path
import re
import socket
import stat
import struct
import sys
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
    require(re.fullmatch(r"[1-9][0-9]*(:[0-9]+)?", user))
    base = Path(labels["com.docker.compose.project.working_dir"])
    require(base.is_absolute() and base.resolve() == base)
    binds = sync.mounts(container)
    require(binds.get(MOUNT) == (str(CONTROL), False))
    cfg = Path(binds["/etc/nfm"][0]) / "config.json"
    require(base in cfg.parents and not binds["/etc/nfm"][1])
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
        **({"service_groups": sorted(container["HostConfig"]["GroupAdd"])} if container["HostConfig"].get("GroupAdd") else {}),
        "project": labels["com.docker.compose.project"], "working_dir": str(base),
        "image": container["Image"], "config": digest(cfg), "layers": manifest,
        "environment": digest(env) if env.exists() else "",
        "mounts": {k: list(v) for k, v in binds.items() if k not in old},
    }


def parse(line):
    found = re.fullmatch(rb"restart ([a-f0-9]{64}) ([a-f0-9]{64})\n", line)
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


class Agent:
    def __init__(self, pinned):
        self.pinned = pinned
        self.name = pinned["container"]
        self.uid = int(pinned["user"].split(":")[0])
        self.worker = None
        self.ticket = ""
        self.cooldown = 0.0

    def guard(self, inspected):
        require(deployment(inspected) == self.pinned)

    def apply(self, ticket, revision):
        state = "checking"

        def report(value):
            nonlocal state
            state = value
            record(ticket, revision, value)

        try:
            report("checking")
            time.sleep(0.8)  # Let the app flush the HTTP acceptance before a fast stop.
            sync.synchronize(self.name, True, revision=revision, guard=self.guard, progress=report)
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
            ticket, revision = parse(stream.readline(140))
        current = sync.inspect(self.name)
        require(current["State"]["Pid"] == pid)
        self.guard(current)
        if self.ticket == ticket:
            connection.sendall(b"accepted\n")
            return
        if (self.worker and self.worker.is_alive()) or time.monotonic() < self.cooldown:
            connection.sendall(b"busy\n")
            return
        connection.sendall(b"accepted\n")
        self.ticket = ticket
        self.worker = threading.Thread(target=self.apply, args=(ticket, revision))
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
    parser = argparse.ArgumentParser()
    parser.add_argument("--pin", metavar="CONTAINER", help="bind a new installation once")
    args = parser.parse_args()
    require(os.geteuid() == 0 and CONTROL.resolve() == CONTROL)
    for path in (HOME, CONTROL, Path(__file__), HOME / "apply_storage_watches.py"):
        require(path.stat().st_uid == 0 and not path.stat().st_mode & 0o022)
    if args.pin:
        require(re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9_.-]*", args.pin))
        pinned = deployment(sync.inspect(args.pin))
        require(pinned["container"] == args.pin)
        with PIN.open("x", encoding="utf-8") as output:
            json.dump(pinned, output)
        return
    require(PIN.is_file() and not PIN.is_symlink() and PIN.stat().st_uid == 0)
    Agent(json.loads(PIN.read_text(encoding="utf-8"))).serve()


if __name__ == "__main__":
    main()
