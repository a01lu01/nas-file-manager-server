#!/usr/bin/env python3
"""DSM host helper. Preview by default, --apply to sync binds and restart one NFM service."""

import argparse
import grp
import hashlib
import json
from contextlib import closing
import os
from pathlib import Path
import pwd
import re
import sqlite3
import subprocess
import sys
import tempfile
import time

DOCKER = "/usr/local/bin/docker"
SERVICE = "nfm-server"
PREFIX = "/srv/nfm-watches/"
LAYER = "compose.nfm-watches.json"
EXCLUDED = {"docker", "home", "homes", "nfm-discovery", "global", "printers", "ipc$"}


def require(condition, reason):
    if not condition:
        raise ValueError(reason)


def key(*parts):
    return hashlib.sha256("\0".join(parts).encode()).hexdigest()[:32]


def share_index(source):
    """Same canonical DSM share layout accepted by internal/nas/volume_folders.go."""
    require(source.is_file() and source.stat().st_size <= 2 << 20, "invalid_share_index")
    shares, seen = [], set()
    name, path, enabled = "", "", False
    for line in source.read_text(encoding="utf-8").splitlines() + ["[]"]:
        line = line.strip()
        if not line or line.startswith(("#", ";")):
            continue
        if line.startswith("["):
            match = re.fullmatch(r"/(volume[1-9][0-9]*)/([^/]+)", path)
            if (enabled and match and match[2] == name and name == name.strip()
                    and len(name.encode()) <= 255 and name.lower() not in EXCLUDED
                    and not name.startswith("@") and name not in {".", ".."}
                    and not re.search(r"[%\\\x00-\x1f]", name)):
                require(name.lower() not in seen, "ambiguous_share")
                seen.add(name.lower())
                shares.append((match[1], name))
            name, path, enabled = line[1:-1] if line.endswith("]") else "", "", True
            continue
        attr, _, value = line.partition("=")
        attr, value = attr.strip().lower(), value.strip()
        if attr == "available" and value.lower() not in {"yes", "true", "1"}:
            enabled = False
        if attr == "path":
            if path:
                enabled = False
            if len(value) > 1 and value.startswith('"') and value.endswith('"'):
                value = value[1:-1]
            path = value[:-1] if value.endswith("/") else value
    return shares


def relative(value):
    if value == "":
        return ()
    require(isinstance(value, str) and len(value.encode()) <= 4096 and
            not re.search(r"[\\\x00-\x1f]", value), "invalid_directory")
    parts = tuple(value.split("/"))
    for part in parts:
        require(part.lower() not in {"", ".", "..", "#recycle"} and
                not part.lower().startswith(("@", ".nfm-")), "unsafe_directory")
    return parts


def plan(config, saved, shares, host=Path("/"), *, api_mounts=None):
    policy = config.get("administration", {}).get("storage_watches")
    require(isinstance(policy, dict), "storage_policy_not_enabled")
    watches = saved.get("storage_watches", [])
    require(isinstance(watches, list) and len(watches) <= 128, "invalid_watches")
    base = config.get("volumes", [])
    volumes = {v["label"].lstrip("/"): v["id"] for v in base}
    volumes.update({v["id"]: v["id"] for v in base})
    locations = {(v["id"], loc["root_id"], loc.get("directory", ""))
                 for v in saved.get("volumes", base) for loc in v["locations"]}
    catalog = {}
    for volume, share in shares:
        roots = [r for r in config["roots"] if r.get("smb", {}).get("share", "").lower() == share.lower()]
        if roots:
            root = roots[0]
            if (len(roots) != 1 or root["id"] not in policy.get("roots", []) or
                    root.get("backend") != "nas_smb" or not root.get("read_only") or
                    root["smb"].get("prefix") or root["smb"]["share"] != share):
                continue
            root_id = root["id"]
        else:
            root_id = "dsm-folder-" + key(volume, share)
        catalog[volumes.get(volume, volume), root_id] = volume, share

    scopes, bindings = [], {}
    for watch in watches:
        vol, rid, directory = watch["volume_id"], watch["root_id"], watch["location_directory"]
        require((vol, rid, directory) in locations and (vol, rid) in catalog, "source_not_mapped")
        volume, share = catalog[vol, rid]
        flags = [watch[name] for name in ("jobs", "media", "finalize")]
        require(all(isinstance(value, bool) for value in flags) and any(flags), "invalid_flags")
        parts = relative(directory) + relative(watch["directory"])
        scope = (volume, share.lower()) + tuple(x.lower() for x in parts)
        for prior in scopes:
            require(scope[:len(prior)] != prior and prior[:len(scope)] != scope, "overlapping_watches")
        scopes.append(scope)
        if not watch["media"] and not watch["finalize"]:
            continue
        source = host.joinpath(volume, share, *parts)
        require(source.is_dir() and source.resolve(strict=True) == source, "missing_or_redirected_directory")
        if watch.get("media_directory"):
            child = source.joinpath(*relative(watch["media_directory"]))
            require(watch["media"] and child.is_dir() and child.resolve(strict=True) == child,
                    "missing_or_redirected_directory")
        dest = PREFIX + key(volume, share, "/".join(parts))
        require(dest not in bindings, "duplicate_mount")
        bindings[dest] = (str(source), watch["finalize"])
        # Match the API catalogue identity using the verified source. A child
        # bind or a media-only subfolder never grants its wider parent.
        if api_mounts is not None and not watch["directory"] and (watch["finalize"] or not watch.get("media_directory")):
            resolved = rid
            if directory and not any(r["id"] == rid for r in config["roots"]):
                resolved = "dsm-folder-" + key(rid, directory)
            mid = "api-mount-" + key(vol, resolved, share, directory)
            require(mid not in api_mounts, "duplicate_api_mount")
            api_mounts[mid] = dest
    return bindings


def override(bindings):
    return {"services": {SERVICE: {"volumes": [
        {"type": "bind", "source": src.replace("$", "$$"), "target": target,
         "read_only": not rw, "bind": {"create_host_path": False, "propagation": "rprivate"}}
        for target, (src, rw) in sorted(bindings.items())
    ]}}}


def read_settings(state, idle=False, revision=None, stopped=False):
    require((state / "nfm.db").resolve() == state / "nfm.db", "unexpected_storage")
    # A root reader after clean shutdown must not create root-owned WAL sidecars.
    # Only use immutable mode after stop, and never ignore uncheckpointed pages.
    wal = state / "nfm.db-wal"
    immutable = stopped and not wal.is_symlink() and (not wal.exists() or wal.stat().st_size == 0)
    uri = (state / "nfm.db").as_uri() + "?mode=ro" + ("&immutable=1" if immutable else "")
    with closing(sqlite3.connect(uri, uri=True, timeout=4)) as db:
        db.execute("BEGIN")
        if idle:
            now = int(time.time() * 1000)
            checks = [
                ("jobs", "state IN ('running','stopping','queued')", ()),
                ("media_checks", "state='leased' AND lease_expires_ms>?", (now,)),
                ("gallery_derivatives", "state='leased' AND expires_ms>?", (now,)),
            ] + [(table, "updated_ms>? AND state NOT IN ('succeeded','completed','committed',"
                         "'failed','stopped','cancelled')", (now - 120000,))
                 for table in ("uploads", "protocol_uploads")]
            for table, cond, args in checks:
                require(not db.execute("SELECT 1 FROM " + table + " WHERE " + cond + " LIMIT 1", args).fetchone(),
                        "active_tasks_try_later")
        row = db.execute("SELECT value FROM metadata WHERE key='web_administration_settings'").fetchone()
        raw = (row[0] or "") if row else ""
        if isinstance(raw, bytes):
            raw = raw.decode("utf-8")
        if revision is not None:
            require(hashlib.sha256(raw.encode()).hexdigest() == revision, "settings_changed")
        return json.loads(raw) if raw else {}


def run(*args):
    result = subprocess.run([DOCKER, *args], stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                            timeout=120, text=True)
    require(result.returncode == 0, "docker_command_failed")
    return result.stdout


def inspect(name):
    return json.loads(run("inspect", name))[0]


def mounts(container):
    return {m["Destination"]: (m["Source"], m["RW"]) for m in container["Mounts"] if m["Type"] == "bind"}


def wait_healthy(name, expected, image):
    for _ in range(30):
        current = inspect(name)
        if current["State"].get("Health", {}).get("Status") == "healthy":
            require(current["Image"] == image and mounts(current) == expected, "unexpected_container")
            return
        time.sleep(2)
    raise ValueError("service_not_healthy")


def service_account(container):
    """Resolve the DSM identity. Never grant permissions to an administrator or a numeric alias."""
    host = container["HostConfig"]
    spec = container["Config"]["User"]
    require(not host["Privileged"] and not host.get("GroupAdd") and
            re.fullmatch(r"[1-9][0-9]*:[1-9][0-9]*", spec), "invalid_service_identity")
    uid, gid = map(int, spec.split(":"))
    try:
        entry = pwd.getpwuid(uid)
        name = entry.pw_name
        users = grp.getgrnam("users")
        admins = grp.getgrnam("administrators")
        require(entry.pw_uid == pwd.getpwnam(name).pw_uid == uid and entry.pw_gid == gid == users.gr_gid
                and re.fullmatch(r"[A-Za-z_][A-Za-z0-9._-]*", name)
                and admins.gr_gid != gid and name not in admins.gr_mem
                and set(os.getgrouplist(name, gid)) == {gid}, "invalid_service_identity")
    except (KeyError, OverflowError, OSError):
        raise ValueError("invalid_service_identity") from None
    return name


def probe_access(container, desired):
    """Check root directories only. setup_watch_access also audits the inheritable ACL."""
    pid = int(container["State"]["Pid"])
    status = dict(line.split(":", 1) for line in Path("/proc/{}/status".format(pid)).read_text().splitlines() if ":" in line)
    uid, gid = (int(status[k].split()[1]) for k in ("Uid", "Gid"))
    groups = [int(value) for value in status["Groups"].split()]
    require(uid > 0 and gid > 0 and container["Config"]["User"] == f"{uid}:{gid}" and
            not set(groups).difference({gid}), "unexpected_service")
    result = {"locations": len(desired), "read_denied": 0, "write_denied": 0, "supplementary_groups": len(set(groups) - {gid})}
    for source, rw in desired.values():
        fd = os.open(source, os.O_PATH | os.O_DIRECTORY | os.O_NOFOLLOW)
        try:
            child = os.fork()
            if child == 0:
                try:
                    os.setgroups(groups)
                    os.setgid(gid)
                    os.setuid(uid)
                    read = os.access(".", os.R_OK | os.X_OK, dir_fd=fd)
                    write = os.access(".", os.W_OK | os.X_OK, dir_fd=fd)
                    os._exit(int(not read) + 2 * int(rw and not write))
                except BaseException:
                    os._exit(4)
            _, status_code = os.waitpid(child, 0)
            require(os.WIFEXITED(status_code) and os.WEXITSTATUS(status_code) < 4, "access_check_failed")
            result["read_denied"] += os.WEXITSTATUS(status_code) & 1
            result["write_denied"] += os.WEXITSTATUS(status_code) >> 1
        finally:
            os.close(fd)
    return result


def synchronize(name, apply, *, revision=None, guard=None, progress=None, check_access=False, adjustment=None):
    require(re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9_.-]*", name), "invalid_container_name")
    prior = inspect(name)
    if guard:
        guard(prior)
    labels = prior["Config"]["Labels"]
    require(labels["com.docker.compose.service"] == SERVICE and not prior["HostConfig"]["Privileged"]
            and prior["State"]["Health"]["Status"] == "healthy", "unexpected_service")
    base = Path(labels["com.docker.compose.project.working_dir"])
    require(base.is_absolute() and base.resolve() == base, "invalid_compose_path")
    layers = [Path(p) for p in labels["com.docker.compose.project.config_files"].split(",")]
    require(all(layer.is_file() and layer.resolve() == layer and base in layer.parents
                for layer in layers), "unexpected_compose_file")
    current = mounts(prior)
    state = Path(current["/var/lib/nfm"][0])
    cfg = Path(current.get("/etc/nfm/config.json", (None,))[0] or
               Path(current["/etc/nfm"][0]) / "config.json")
    require(state.resolve() == state and cfg.resolve() == cfg and base in state.parents and
            base in cfg.parents and state.is_dir() and cfg.is_file(), "unexpected_storage")
    index = Path("/etc/samba/smb.share.conf")
    def read_plan(idle, stopped=False):
        config = json.loads(cfg.read_text(encoding="utf-8"))
        identity = config["nas"]["identity_directory"]
        require(current[identity] == ("/etc", False), "unexpected_identity_source")
        saved = read_settings(state, idle, revision, stopped=stopped)
        return saved, plan(config, saved, share_index(index))

    saved, desired = read_plan(apply)
    old = {k: v for k, v in current.items() if k.startswith(PREFIX)}
    expected = {**{k: v for k, v in current.items() if k not in old}, **desired}
    print(json.dumps({"watches": len(saved.get("storage_watches", [])), "local_mounts": len(desired),
                      "writable": sum(rw for _, rw in desired.values()), "mounts_changed": desired != old,
                      "dry_run": not apply}))
    if check_access:
        require(not apply, "dry_run_only")
        service_account(prior)
        print(json.dumps(dict(probe_access(prior, desired), scope="directory_roots_only",
                              file_inheritance_checked=False)))
    if not apply:
        return

    def compose(files):
        args = ["compose", "--project-directory", str(base), "-p", labels["com.docker.compose.project"]]
        for filename in files:
            args.extend(["-f", str(filename)])
        return args

    previous = compose(layers)
    updated = previous
    changed = old != desired
    if adjustment is not None and hasattr(type(adjustment), "prepare"):
        require(apply and guard and revision, "settings_changed")
        adjustment.prepare(prior, desired, saved)
    elif adjustment is not None:
        require(apply and guard and not changed and any(w.get("media") for w in saved.get("storage_watches", [])),
                "settings_changed")
    if changed:
        files = [layer for layer in layers if layer.name != LAYER]
        if desired:
            backups = base / "backups"
            require(backups.is_dir() and backups.resolve() == backups, "missing_backup_directory")
            private = Path(tempfile.mkdtemp(prefix="watch-", dir=str(backups)))
            private.chmod(0o700)
            layer = private / LAYER
            layer.write_text(json.dumps(override(desired)), encoding="utf-8")
            layer.chmod(0o600)
            files.append(layer)
        updated = compose(files)
        def rendered(options):
            return json.loads(run(*options, "config", "--format", "json"))["services"][SERVICE]
        old_config, updated_config = rendered(previous), rendered(updated)
        binds = {v["target"]: (v["source"], not v.get("read_only", False))
                 for v in updated_config.get("volumes", []) if v["type"] == "bind"}
        for model in (old_config, updated_config):
            model["volumes"] = [v for v in model.get("volumes", []) if not v["target"].startswith(PREFIX)]
        require(binds == expected and old_config == updated_config and
                updated_config["user"] == prior["Config"]["User"] and
                updated_config["image"] == prior["Config"]["Image"] and
                json.loads(run("image", "inspect", updated_config["image"]))[0]["Id"] == prior["Image"],
                "unexpected_compose_changes")
    latest = inspect(name)
    if guard:
        guard(latest)
    require(latest["Id"] == prior["Id"] and read_plan(True) == (saved, desired), "settings_changed")
    start = ["up", "-d", "--no-build", "--pull", "never", "--no-deps", SERVICE]
    if progress:
        progress("restarting")
    try:
        run("stop", "-t", "20", name)
        require(read_plan(True, stopped=True) == (saved, desired), "settings_changed_during_restart")
        if adjustment is not None:
            adjustment.apply()
        if changed:
            run(*updated, *start)
        else:
            run("start", name)
        wait_healthy(name, expected, prior["Image"])
        if adjustment is not None and hasattr(type(adjustment), "verify"):
            adjustment.verify(inspect(name))
    except Exception:
        rollback_error = False
        if adjustment is not None:
            try:
                adjustment.rollback()
            except Exception:
                rollback_error = True
        if changed:
            run(*previous, *start)
        else:
            run("start", name)
        wait_healthy(name, current, prior["Image"])
        require(not rollback_error, "watch_rollback_failed")
        if progress:
            progress("restored")
        raise
    print("NFM Server healthy")


if __name__ == "__main__":
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--container", required=True)
    parser.add_argument("--apply", action="store_true")
    parser.add_argument("--check-access", action="store_true", help="dry-run service UID/group checks")
    options = parser.parse_args()
    try:
        synchronize(options.container, options.apply, check_access=options.check_access)
    except (ValueError, OSError, KeyError, TypeError, sqlite3.Error, subprocess.SubprocessError) as err:
        # Never disclose Docker output, configuration or database strings.
        reason = str(err) if type(err) is ValueError and re.fullmatch("[a-z_]+", str(err)) else type(err).__name__
        sys.exit("NFM watch sync stopped: " + reason)
