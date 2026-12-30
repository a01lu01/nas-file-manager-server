#!/usr/bin/env python3
"""Check a 0.3.2 to 0.3.3 upgrade and cold restore on a disposable localhost root."""
import argparse
import json
import os
import socket
import sqlite3
import subprocess
import tempfile
import time
import urllib.request
from contextlib import contextmanager, closing
from pathlib import Path

from backup_restore import create_backup, restore_backup, verify_backup


def check(condition, message):
    if not condition:
        raise RuntimeError(message)


def check_db(path, expected):
    with closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True)) as db:
        check(db.execute("PRAGMA user_version").fetchone()[0] == expected, "schema mismatch")
        check(db.execute("PRAGMA integrity_check").fetchone()[0] == "ok", "database integrity error")


@contextmanager
def service(binary, cfg, key, version):
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    base = "http://" + json.loads(cfg.read_text())["listen_address"]

    def call(method, path, data=None, **headers):
        if isinstance(data, dict):
            data = json.dumps(data).encode()
            headers["Content-Type"] = "application/json"
        elif isinstance(data, bytes):
            headers["Content-Type"] = "application/octet-stream"
        headers["Authorization"] = "Bearer " + key
        req = urllib.request.Request(base + "/api/v1/" + path, data=data, method=method, headers=headers)
        with opener.open(req, timeout=10) as response:
            return json.load(response)

    proc = subprocess.Popen([binary, "-config", str(cfg)], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    try:
        for _ in range(100):
            check(proc.poll() is None, "service exited during startup")
            try:
                with opener.open(base + "/readyz", timeout=1) as response:
                    if response.status == 200:
                        break
            except OSError:
                time.sleep(0.05)
        else:
            raise RuntimeError("readiness timeout")
        caps = call("GET", "capabilities")
        check((caps["version"], str(caps["build"])) == version, "wrong binary")
        check(caps["instance_id"], "missing instance identity")
        yield call, caps["instance_id"]
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=10)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()
    check(proc.returncode == 0, "unclean shutdown")


def exercise(old, new, root):
    credentials = json.loads(subprocess.check_output([old, "keygen", "smoke"], text=True))
    key = credentials["api_key"]
    files, db, cfg = root / "files", root / "state/nfm.db", root / "config.json"
    files.mkdir()
    with socket.socket() as reserve:
        reserve.bind(("127.0.0.1", 0))
        port = reserve.getsockname()[1]
    config = {"listen_address": "127.0.0.1:" + str(port), "data_directory": str(db.parent),
              "roots": [{"id": "test", "path": str(files), "backend": "delegated_local", "read_only": False}],
              "principals": [{"id": "smoke", "kind": "application", "enabled": True,
                              "key_sha256": credentials["key_sha256"],
                              "grants": [{"root_id": "test", "permissions": ["list", "read", "upload"]}]}]}
    cfg.write_text(json.dumps(config))
    entry = {"root_id": "test", "path": "report.txt", "size_bytes": 6}
    headers = {"Idempotency-Key": "upgrade-032-upload"}
    with service(old, cfg, key, ("0.3.2", "1")) as (call, instance):
        upload = "uploads/" + call("POST", "uploads", entry, **headers)["id"]
        call("PUT", upload + "/content?offset=0", b"abc")
        check(call("GET", upload)["received_bytes"] == 3, "old upload offset")
    check_db(db, 24)
    backup, restored = root / "backup", root / "restored"
    create_backup(backup, db_path=db, config_path=cfg, stopped=True)
    verify_backup(backup)
    # Old upload sessions bind to the original mount, parent and temporary file.
    # Exercise both versions before committing any new business writes.
    with service(new, cfg, key, ("0.3.3", "1")) as (call, new_instance):
        check(instance == new_instance, "instance identity changed")
        check(upload == "uploads/" + call("POST", "uploads", entry, **headers)["id"], "upload replay")
        check(call("GET", upload)["received_bytes"] == 3, "new upload offset")
    check_db(db, 28)
    restore_backup(backup, restored)
    restored_db, restored_cfg = restored / "state/nfm.db", restored / "config/config.json"
    check_db(restored_db, 24)
    config = json.loads(restored_cfg.read_text())
    config["data_directory"] = str(restored_db.parent)
    restored_cfg.write_text(json.dumps(config))
    with service(old, restored_cfg, key, ("0.3.2", "1")) as (call, recovered):
        check(instance == recovered, "restored identity")
        check(call("GET", upload)["received_bytes"] == 3, "restored upload offset")
    check_db(restored_db, 24)
    with service(new, cfg, key, ("0.3.3", "1")) as (call, reopened):
        check(instance == reopened, "reopened identity")
        call("PUT", upload + "/content?offset=3", b"def")
        call("POST", upload + "/complete")
        check((files / "report.txt").read_bytes() == b"abcdef", "resumed contents")
        for endpoint in ("files?root=test", "files/search?root=test&q=report&type=file"):
            result = call("GET", endpoint)
            check([item["name"] for item in result["items"]] == ["report.txt"], "listing mismatch")
    check_db(db, 28)
    print("PASS 0.3.2+1 -> 0.3.3+1 -> cold restore 0.3.2+1 -> reopen 0.3.3+1 | 24/28/24/28 | key, identity, resume, search, integrity")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("old", type=Path)
    parser.add_argument("new", type=Path)
    args = parser.parse_args()
    os.umask(0o077)
    with tempfile.TemporaryDirectory(prefix="nfm-upgrade-032-") as directory:
        exercise(args.old.resolve(), args.new.resolve(), Path(directory).resolve())
