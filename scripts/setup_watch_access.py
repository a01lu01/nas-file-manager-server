#!/usr/bin/env python3
"""Interactive DSM host setup. Only the host administrator can grant access."""

import argparse
import collections
import contextlib
import fcntl
import json
import os
from pathlib import Path
import re
import shutil
import sqlite3
import subprocess
import sys
import tempfile
import time

sys.path.insert(0, str(Path(__file__).resolve().parent))
import apply_storage_watches as sync
import nfm_restart_agent as restart

HOME = Path("/usr/local/etc/nfm-restart")
UNIT = "nfm-server-restart.service"
CTL = "/usr/bin/systemctl"
ACL = "/usr/syno/bin/synoacltool"
SHARES = Path("/etc/samba/smb.share.conf")
# DSM ACL order is rwxpdDaARWcCo. D permits deleting children, c reads ACLs.
# The bind mode and application grants still control individual operations.
ACCESS = "rwxp-Da-R-c--:fd--"
# For media-only subtrees the parents must not grant siblings inherited access.
LIST = "r-x---a-R-c--:----"
ENTER = "--x----------:----"


def check(ok, message):
    if not ok:
        raise ValueError(message)


def command(*args, fds=()):
    # Never echo command output on failure. Compose may render environment secrets.
    result = subprocess.run(args, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                            pass_fds=fds, timeout=120)
    check(not result.returncode, "执行失败 " + Path(args[0]).name + " " + str(args[1]))
    return result.stdout.decode().strip()


def discover(name):
    if not name:
        names = sync.run("ps", "--filter", "label=com.docker.compose.service=" + sync.SERVICE,
                         "--format", "{{.Names}}").splitlines()
        binding = HOME / "deployment.json"
        if len(names) > 1 and binding.is_file() and binding.resolve() == binding and binding.stat().st_uid == 0:
            pinned = json.loads(binding.read_text()).get("container")
            if pinned in names:
                names = [pinned]
        check(len(names) == 1, "需要一个正在运行的 NFM Server。多个实例请用 --container 指定容器名。")
        name = names[0]
    check(re.fullmatch(r"[A-Za-z0-9][A-Za-z0-9_.-]*", name), "容器名无效。")
    return name


def permissions(bindings, settings):
    """Use verified real paths from sync.plan. Never treat a display alias as a path."""
    watches = [w for w in settings.get("storage_watches", []) if w["media"] or w["finalize"]]
    check(len(bindings) == len(watches), "监听目录数量发生变化。")
    grants = {}
    for (source, writable), watch in zip(bindings.values(), watches):
        root = Path(source)
        check(writable == watch["finalize"], "目录读写模式发生变化。")
        if writable:
            grants[root] = ACCESS
            continue
        # A media-only subtree needs no access to sibling files. Server also
        # probes R_OK|X_OK on the root of the bind at startup.
        for index, part in enumerate(sync.relative(watch.get("media_directory", ""))):
            grants[root] = LIST if not index else ENTER
            root = root / part
        grants[root] = ACCESS
    return grants


def merge_permissions(grants, probes, api, mounts):
    # An API root can be the very same directory as a watch. Plan one mutation per path.
    for dest, path, rights in api.values():
        check(grants.setdefault(path, rights) == rights, "监听和 API 的授权范围不一致。")
        probes[dest] = mounts[dest]


def policy_grants(policy, resolved):
    """Expand only verified whole-location binds; [] replaces all rights."""
    def rights(items):
        check(isinstance(items, list) and len(items) == len(set(items)) and set(items) <=
              {"list", "read", "upload", "copy", "delete", "move", "jobs", "video_share"}
              and (not set(items) & {"copy", "delete", "move"} or "jobs" in items)
              and ("video_share" not in items or {"read", "list"} <= set(items)), "请检查挂载操作及依赖权限。")
        return set(items)
    defaults = rights(policy["permissions"])
    overrides = {}
    check(isinstance(policy["overrides"], list), "目录例外缺失。")
    for grant in policy["overrides"]:
        rid = grant["root_id"]
        check(re.fullmatch(r"api-mount-[0-9a-f]{32}", rid) and rid not in overrides, "目录例外重复或无效。")
        overrides[rid] = rights(grant["permissions"])
    for rid, rw in resolved.items():
        allowed = overrides.get(rid, defaults)
        if not rw:
            allowed = allowed & {"read", "list", "video_share"}
        if allowed:
            yield {"root_id": rid, "permissions": sorted(allowed)}


def application_grants(config, state, resolve=None):
    """Combine active file needs per root. Never export identities or key hashes."""
    path = state / "nfm.db"
    check(path.resolve(strict=True) == path and path.is_file(), "状态库路径无效。")
    with contextlib.closing(sqlite3.connect(path.as_uri() + "?mode=ro", uri=True, timeout=4)) as db:
        row = db.execute("SELECT value FROM metadata WHERE key='managed_applications'").fetchone()
        registry = json.loads(row[0]) if row and row[0] else []
    principals = list(config.get("principals") or [])
    for app in (registry or []):
        p = app["principal"]
        dynamic = app.get("mount_grants") or []
        for grant in dynamic:
            check(re.fullmatch(r"api-mount-[0-9a-f]{32}", grant["root_id"])
                  and set(grant["permissions"]) <= {"list", "read", "upload"}, "应用挂载授权不完整。")
        if app.get("mount_policy") is not None and p.get("enabled") is True:
            check(not dynamic and resolve is not None, "请先核对应用挂载策略和实际绑定。")
            dynamic = list(policy_grants(app["mount_policy"], resolve()))
        principals.append(dict(p, grants=(p.get("grants") or []) + dynamic))
    used = {}
    for p in principals:
        if p.get("kind") != "application" or p.get("enabled") is not True:
            continue
        for grant in p.get("grants") or []:
            operations = set(grant["permissions"]) - {"jobs"}
            if operations:
                used.setdefault(grant["root_id"], set()).update(operations)
    return used


def api_access_plan(config, state, mounts, base, selected, saved):
    resolved = {}
    def resolve():
        if not resolved:
            expected = sync.plan(config, saved, sync.share_index(SHARES), api_mounts=resolved)
            check({k: v for k, v in mounts.items() if k.startswith(sync.PREFIX)} == expected,
                  "请先同步已保存的监听绑定，重新核对 API 目录。")
        return {rid: mounts[dest][1] for rid, dest in resolved.items()}
    grants = application_grants(config, state, resolve)
    if any(rid.startswith("api-mount-") for rid in (selected or grants)):
        resolve()
    return api_permissions(config, grants, mounts, base, selected, resolved)


def api_permissions(config, grants, mounts, base, selected, resolved=None):
    """Accept exact dedicated binds or a verified whole-location watch."""
    roots = {r["id"]: r for r in config["roots"] if r.get("backend") == "delegated_local"}
    for rid, dest in (resolved or {}).items():
        check(rid not in roots and dest in mounts and dest.startswith(sync.PREFIX), "挂载标识或绑定异常。")
        roots[rid] = {"path": dest}
    result = {}
    for rid in sorted(set(selected) or grants.keys()):
        check(re.fullmatch(r"[A-Za-z0-9_-]{1,64}", rid) and rid in grants and rid in roots,
              "请选择已启用应用实际授权的本地文件根 ID。")
        root, needs = roots[rid], grants[rid]
        dest = root["path"]
        mapped = rid in (resolved or {})
        check(dest in mounts and dest.startswith("/srv/") and dest.startswith(sync.PREFIX) == mapped
              and not any(Path(dest) in Path(d).parents for d in mounts),
              rid + " 需要与授权位置范围相同的独立绑定。")
        check(not mapped or needs <= {"list", "read", "upload", "copy", "move", "delete", "video_share"}, "挂载含不支持的操作。")
        source, rw = mounts[dest]
        path = Path(source)
        check(path.is_absolute() and len(path.parts) >= 3 and re.fullmatch(r"volume[1-9]\d*", path.parts[1])
              and not any(part in (".", "..") or part.startswith(("@", "#", ".")) for part in path.parts[2:])
              and not re.search(r"[\x00-\x1f\\]", source), rid + " 不是可授权的 NAS 数据目录。")
        share = path.parts[2].lower()
        # Some installations use a dedicated data subdirectory of docker/<project>.
        # Never target Docker itself, a deployment tree, or its config/state.
        check(share not in sync.EXCLUDED or (share == "docker" and len(path.parts) >= 6 and path.parts[4] == "files"),
              rid + " 不能授权整个 Docker 共享或系统目录。")
        check(path != base and path not in base.parents and base not in path.parents,
              rid + " 文件根应与部署目录分开。")
        for other, (src, _) in mounts.items():
            if other != dest:
                check(path != Path(src) and path not in Path(src).parents and
                      (Path(src) not in path.parents or other.startswith(sync.PREFIX)),
                      rid + " 与其他服务挂载重叠，请核对。")
        check(needs <= {"read", "list", "upload", "delete", "copy", "move", "video_share",
                        "upload_finalize", "upload_cleanup"}, rid + " 存在需要人工核对的权限。")
        write = bool(needs & {"upload", "delete", "copy", "move", "upload_finalize", "upload_cleanup"})
        check(not write or (rw and not root.get("read_only")),
              rid + " 的应用写权限与只读根或只读绑定冲突，请先核对配置。")
        result[rid] = (dest, path, ACCESS)
    return result


def verify_api_mounts(container, plan):
    if not plan:
        return
    proc = Path("/proc") / str(int(container["State"]["Pid"])) / "root"
    for rid, (dest, path, _) in plan.items():
        fd = open_dir(path)
        try:
            check(os.path.samestat(os.fstat(fd), (proc / dest.lstrip("/")).stat()),
                  rid + " 运行实例与宿主目录已不一致，请核对绑定。")
        finally:
            os.close(fd)


def open_dir(path):
    """Pin each component without following links, including during rollback."""
    check(path.is_absolute() and ".." not in path.parts, "目录无效。")
    flags = os.O_DIRECTORY | os.O_NOFOLLOW | os.O_RDONLY
    fd = os.open("/", flags)
    try:
        for part in path.parts[1:]:
            child = os.open(part, flags, dir_fd=fd)
            os.close(fd)
            fd = child
        return fd
    except BaseException:
        os.close(fd)
        raise


def identity(fd):
    info = os.fstat(fd)
    return info.st_dev, info.st_ino


def parse_acl(raw):
    flags = re.findall(r"^Archive:[ \t]*([^\r\n]*)", raw, re.MULTILINE)
    check(len(flags) == 1, "无法确认 DSM ACL 标志。")
    mode = {flag.strip() for flag in flags[0].split(",")}
    entries = []
    for line in raw.splitlines():
        m = re.fullmatch(r"\s*\[(\d+)\]\s+(.+?)\s*", line)
        if m:
            entries.append((int(m[1]), m[2]))
    check(entries and len(entries) == raw.count(":deny:") + raw.count(":allow:"),
          "无法完整读取原权限，已停止。")
    # A child with only inherited ACEs has no has_ACL flag until the first
    # explicit ACE is added. Do not infer ACL support from POSIX mode bits.
    inherited_only = (mode == {"is_inherit", "is_support_ACL"} and
                      all(re.search(r" \(level:[1-9]\d*\)$", entry) for _, entry in entries))
    check("has_ACL" in mode or inherited_only, "目录未启用可核验的 DSM ACL，未切换权限模式。")
    return entries


def ordered_acl(raw, additions=()):
    """DSM can reorder adjacent allows of the same inheritance level only."""
    pending = collections.Counter(additions)
    groups = []
    for _, entry in parse_acl(raw):
        name, _, depth = entry.partition(" (level:")
        if pending[name] and depth.strip() == "0)":
            pending[name] -= 1
            continue
        if ":allow:" not in name or not depth:
            groups.append((entry, None))
        elif groups and groups[-1][0] == depth and groups[-1][1] is not None:
            groups[-1][1][entry] += 1
        else:
            groups.append((depth, collections.Counter([entry])))
    check(not any(pending.values()), "未能核对新增权限的继承层级。")
    header = [line.strip() for line in raw.splitlines() if line.strip().startswith(("Owner:", "Group:"))]
    return header, groups


def account_entry(raw, account):
    """Only a single local allow may be upgraded. Never edit inherited or unknown entries."""
    rows = parse_acl(raw)
    check(not any(re.match(r"group:(?:nfm-service|65589):", e, re.I) for _, e in rows),
          "发现旧服务组条目，请先核对并移除旧权限。")
    prefix = "user:" + account + ":"
    matches = [(i, e) for i, e in rows if e.casefold().startswith(prefix.casefold())]
    check(len(matches) <= 1, "同一服务账号已有多条规则，请先核对。")
    if not matches:
        return None, None
    index, entry = matches[0]
    check(entry.startswith(prefix + "allow:") and entry.endswith(" (level:0)"),
          "服务账号权限包含拒绝或继承规则，请先核对。")
    return index, entry.split(" (level:", 1)[0]


def manual_read_write(prior, required):
    # DSM's shared-folder Read/Write preset may include delete-self and
    # attribute writes. Report that difference without narrowing or re-granting it.
    bits, flags = prior.rsplit(":", 2)[-2:]
    preset = "rwxpdDaARWc--"
    return (required == ACCESS and flags == "fd--" and len(bits) == len(preset)
            and all(actual == want or (want == "-" and actual == extra)
                    for actual, want, extra in zip(bits, ACCESS, preset)))


def compatible(prior, required):
    # Only widen a subset of the new rights, never delete custom or more powerful grants.
    bits, flags = prior.rsplit(":", 2)[-2:]
    return (required == ACCESS and flags in {"fd--", "-d--", "f-i-", "----"}
            and len(bits) == 13 and all(c in ("-", expected) for c, expected in zip(bits, ACCESS)))


def acl(fd, op="-get", *extra):
    return command(ACL, op, "/proc/self/fd/" + str(fd), *extra, fds=(fd,))


class Target:
    def __init__(self, path, rights, account):
        self.path, self.account = path, account
        self.required = "user:" + account + ":allow:" + rights
        with self.open() as fd:
            self.inode = identity(fd)
            self.original = acl(fd)
        try:
            _, self.prior = account_entry(self.original, account)
            check(self.prior in (None, self.required) or compatible(self.prior, rights)
                  or manual_read_write(self.prior, rights),
                  "无法安全替换现有服务账号权限，请手动核对。")
        except ValueError as err:
            raise ValueError(str(path) + " · " + str(err)) from None
        self.manual = bool(self.prior and self.prior != self.required and manual_read_write(self.prior, rights))
        self.missing = not self.manual and self.prior != self.required
        self.applied = False
        self.mode = {ACCESS: "读写并删除子项，文件和目录继承", LIST: "仅列当前目录", ENTER: "仅穿越"}[rights]

    @property
    def action(self):
        if self.manual:
            return "DSM 手动读写，权限多于模板，保留原配置"
        return ("待原位升级" if self.prior else "待添加") if self.missing else "已存在"

    @contextlib.contextmanager
    def open(self):
        fd = open_dir(self.path)
        try:
            if hasattr(self, "inode"):
                check(identity(fd) == self.inode, "目录在确认后已被替换。")
            yield fd
        finally:
            os.close(fd)

    def verify(self, raw):
        index, current = account_entry(raw, self.account)
        expected = self.required if self.applied else self.prior
        check(current == expected and
              (ordered_acl(raw) == ordered_acl(self.original) if not self.applied else
               ordered_acl(raw, [expected]) == ordered_acl(self.original, [self.prior] if self.prior else [])),
              "ACL 与预期不符，停止修改 " + str(self.path))
        return index

    def apply(self):
        with self.open() as fd:
            index = self.verify(acl(fd))
            if not self.missing or self.applied:
                return
            try:
                if self.prior:
                    acl(fd, "-replace", str(index), self.required)
                else:
                    acl(fd, "-add", self.required)
            finally:
                # A failed tool can still have changed the ACL. Arm undo before reading it.
                self.applied = True
                raw = acl(fd)
                if account_entry(raw, self.account)[1] == self.prior:
                    self.applied = False
                self.verify(raw)
            check(self.applied, "服务账号授权未生效。")

    def undo(self):
        if not self.applied:
            return
        with self.open() as fd:
            index = self.verify(acl(fd))
            if self.prior:
                acl(fd, "-replace", str(index), self.prior)
            else:
                acl(fd, "-del", str(index))
            self.applied = False
            self.verify(acl(fd))


def private_file(path, data):
    with path.open("xb") as f:
        os.fchmod(f.fileno(), 0o600)
        f.write(data)
        f.flush()
        os.fsync(f.fileno())
    check(path.stat().st_uid == 0 and not path.stat().st_mode & 0o077, "备份文件权限异常。")


def same_service(before, after, expected):
    """Only the planned watch binds may differ."""
    def parts(model):
        rest = dict(model)
        check(not rest.get("group_add"), "请先移除旧的容器附加组。")
        volumes = rest.pop("volumes", [])
        rest["volumes"] = [v for v in volumes if not v["target"].startswith(sync.PREFIX)]
        return rest, volumes
    original, _ = parts(before)
    proposed, mounts = parts(after)
    actual = {v["target"]: (v["source"], not v.get("read_only", False))
              for v in mounts if v["type"] == "bind"}
    check(original == proposed and actual == expected
          and len({v["target"] for v in mounts}) == len(mounts), "Compose 还有其他变动，已停止。")


def verified_account(container):
    check(container["State"].get("Health", {}).get("Status") == "healthy", "需要健康的 NFM 容器。")
    return sync.service_account(container)


class Setup:
    def __init__(self, name, api_ids=(), audit=False):
        self.api_ids = tuple(api_ids)
        self.audit = audit
        self.name = name
        c = self.current = sync.inspect(name)
        labels = c["Config"]["Labels"]
        self.account = verified_account(c)
        self.user = c["Config"]["User"]
        self.base = Path(labels["com.docker.compose.project.working_dir"])
        self.project = labels["com.docker.compose.project"]
        self.layers = [Path(p) for p in labels["com.docker.compose.project.config_files"].split(",")]
        self.old = sync.mounts(c)
        self.watch = {k: v for k, v in self.old.items() if k.startswith(sync.PREFIX)}
        self.state = Path(self.old["/var/lib/nfm"][0])
        self.config = Path(self.old["/etc/nfm"][0]) / "config.json"
        check(labels["com.docker.compose.service"] == sync.SERVICE
              and c["Name"].lstrip("/") == name and self.base.is_absolute() and self.base.resolve() == self.base
              and not self.old["/etc/nfm"][1] and self.config.is_file() and self.state.is_dir()
              and all(self.base in p.parents and p.resolve(strict=True) == p for p in
                      [self.config, self.state, *self.layers]), "无法确认 Compose 部署路径。")
        self.pin = HOME / "deployment.json" if restart.MOUNT in self.old else None
        self.previous = None
        if self.pin:
            # The release directory can differ from the installed host agent directory.
            restart.CONTROL = HOME / "control"
            check(self.pin.resolve() == self.pin and self.pin.stat().st_uid == 0
                  and command(CTL, "is-active", UNIT) == "active", "请先检查 NFM 重启辅助程序。")
            self.previous = self.pin.read_bytes()
            restart.Agent(json.loads(self.previous)).guard(c)
        elif (HOME / "deployment.json").exists():
            check(json.loads((HOME / "deployment.json").read_text())["container"] != name,
                  "重启绑定与容器不符。")
        self.snapshot = self.load(False)
        self.saved, self.desired = self.snapshot[:2]
        self.expected = {**{k: v for k, v in self.old.items() if k not in self.watch}, **self.desired}
        self.api = self.snapshot[3]
        grants = {} if self.api_ids else permissions(self.desired, self.saved)
        self.probes = {} if self.api_ids else dict(self.desired)
        merge_permissions(grants, self.probes, self.api, self.old)
        self.targets = [Target(p, r, self.account) for p, r in grants.items()]
        self.changed = self.watch != self.desired
        self.old_model = self.model(self.layers)
        check(self.old_model["user"] == self.user
              and self.old_model["image"] == c["Config"]["Image"]
              and json.loads(sync.run("image", "inspect", c["Config"]["Image"]))[0]["Id"] == c["Image"],
              "镜像或容器用户已变更。")
        same_service(self.old_model, self.old_model, self.old)

    def load(self, idle):
        raw = self.config.read_bytes()
        cfg = json.loads(raw)
        admin = cfg.get("administration") or {}
        check(self.account.casefold() not in {u.casefold() for u in (admin.get("users") or [])},
              "服务账号不能作为 NFM 网页管理员。")
        saved = sync.read_settings(self.state, idle)
        desired = self.watch
        if not self.api_ids:
            if isinstance(admin.get("storage_watches"), dict):
                check(self.old.get(cfg["nas"]["identity_directory"]) == ("/etc", False),
                      "未找到 DSM 只读身份映射。")
                desired = sync.plan(cfg, saved, sync.share_index(SHARES))
            else:
                check(not self.watch and not saved.get("storage_watches"), "请先核对监听目录策略。")
        api = {}
        if self.api_ids or self.audit:
            api = api_access_plan(cfg, self.state, self.old, self.base, self.api_ids, saved)
            verify_api_mounts(self.current, api)
        return saved, desired, raw, api

    def verify(self):
        current = sync.inspect(self.name)
        check(current["Id"] == self.current["Id"] and current["State"]["Pid"] == self.current["State"]["Pid"]
              and sync.mounts(current) == self.old and self.snapshot == self.load(True)
              and self.model(self.layers) == self.old_model and verified_account(current) == self.account,
              "部署、服务账号或监听目录已变更，请重试。")
        if self.pin:
            check(self.previous == self.pin.read_bytes(), "重启绑定已变更。")
            restart.Agent(json.loads(self.previous)).guard(current)

    def compose(self, layers):
        opts = ["compose", "--project-directory", str(self.base), "-p", self.project]
        for layer in layers:
            opts.extend(["-f", str(layer)])
        return opts

    def model(self, layers):
        return json.loads(sync.run(*self.compose(layers), "config", "--format", "json"))["services"][sync.SERVICE]

    def prepare(self, backup):
        layers = [p for p in self.layers if p.name != sync.LAYER]
        if self.desired:
            if self.watch == self.desired and self.layers[-1].name == sync.LAYER:
                layers.append(self.layers[-1])
            else:
                path = backup / sync.LAYER
                private_file(path, json.dumps(sync.override(self.desired)).encode())
                layers.append(path)
        check(layers, "缺少基础 Compose 配置。")
        same_service(self.old_model, self.model(layers), self.expected)
        return layers

    def start(self, layers, mounts):
        if self.changed:
            sync.run(*self.compose(layers), "up", "-d", "--no-deps", "--no-build", "--pull", "never", sync.SERVICE)
        else:
            sync.run("start", self.name)
        sync.wait_healthy(self.name, mounts, self.current["Image"])
        c = sync.inspect(self.name)
        check(verified_account(c) == self.account and c["Config"]["User"] == self.user
              and c["HostConfig"]["RestartPolicy"] == self.current["HostConfig"]["RestartPolicy"],
              "服务账号或重启策略不一致。")
        return c

    def activate_agent(self, data):
        if self.pin:
            if self.pin.read_bytes() != data:
                tmp = self.pin.with_name("deployment-" + os.urandom(8).hex() + ".tmp")
                private_file(tmp, data)
                os.replace(tmp, self.pin)
            restart.Agent(json.loads(data)).guard(sync.inspect(self.name))
            command(CTL, "start", UNIT)
            for _ in range(15):
                time.sleep(0.4)
                if (HOME / "control/control.sock").is_socket() and command(CTL, "is-active", UNIT) == "active":
                    return
            raise ValueError("重启辅助程序未就绪。")

    def apply(self):
        check(not getattr(self, "audit", False), "只读核对不能应用授权。")
        self.verify()
        parent = self.base / "backups"
        check(not parent.is_symlink(), "备份目录无效。")
        parent.mkdir(mode=0o700, exist_ok=True)
        backup = Path(tempfile.mkdtemp(prefix="watch-access-", dir=str(parent)))
        backup.chmod(0o700)
        check(backup.resolve() == backup and backup.stat().st_uid == 0
              and not backup.stat().st_mode & 0o077, "请检查本机备份目录。")
        print("变更记录", backup, flush=True)
        record = {"layers": [str(p) for p in self.layers], "account": self.account,
                  "acl": {str(t.path): t.original for t in self.targets},
                  "apply": {str(t.path): t.required for t in self.targets if t.missing}}
        private_file(backup / "before.json", json.dumps(record, ensure_ascii=False).encode())
        if self.pin:
            private_file(backup / "before-binding.json", self.previous)
        layers = self.prepare(backup)
        self.verify()
        self.switch(layers, backup)

    def switch(self, layers, backup):
        stopped = False
        pinned = False
        acl_only = bool(getattr(self, "api_ids", ())) and not self.changed
        try:
            if self.pin and not acl_only:
                command(CTL, "stop", UNIT)
            self.verify()
            for t in self.targets:
                t.apply()
            self.verify()
            for t in self.targets:
                with t.open() as fd:
                    t.verify(acl(fd))
            if acl_only:
                self.verify_access(self.current)
                return
            stopped = True
            sync.run("stop", "-t", "20", self.name)
            # Check the final idle state on a private copy. A root SQLite reader
            # must not create WAL sidecars in a stopped service's data directory.
            for part in ("nfm.db", "nfm.db-wal"):
                source = self.state / part
                if source.exists():
                    check(source.resolve() == source and source.is_file(), "状态文件异常。")
                    with source.open("rb") as src, (backup / part).open("xb") as dest:
                        os.fchmod(dest.fileno(), 0o600)
                        shutil.copyfileobj(src, dest)
            check(sync.read_settings(backup, True) == self.saved and sync.service_account(self.current) == self.account and
                  self.config.read_bytes() == self.snapshot[2], "停机前监听配置发生变化。")
            if getattr(self, "api_ids", ()):
                cfg = json.loads(self.snapshot[2])
                check(api_access_plan(cfg, backup, self.old, self.base, self.api_ids, self.saved)
                      == self.api, "停机前应用授权已变更。")
            same_service(self.old_model, self.model(layers), self.expected)
            c = self.start(layers, self.expected)
            for t in self.targets:
                with t.open() as fd:
                    t.verify(acl(fd))
            self.verify_access(c)
            if self.pin:
                pinned = True
                self.activate_agent(json.dumps(restart.deployment(c)).encode())
        except BaseException:
            failures = []
            def attempt(label, operation):
                try:
                    operation()
                except BaseException:
                    failures.append(label)
            if pinned:
                attempt("暂停辅助程序", lambda: command(CTL, "stop", UNIT))
            for t in reversed(self.targets):
                attempt(str(t.path), t.undo)
            if stopped:
                attempt("容器", lambda: self.start(self.layers, self.old))
            if self.pin and not acl_only:
                attempt("重启绑定", lambda: self.activate_agent(self.previous))
            if failures:
                raise ValueError("回退未完成，请根据变更记录核对 " + "、".join(failures)) from None
            print("已撤回本次授权并保留原部署。备份予以保留。")
            raise

    def verify_access(self, container):
        verify_api_mounts(container, getattr(self, "api", {}))
        result = sync.probe_access(container, getattr(self, "probes", self.desired))
        check(not result["read_denied"] and not result["write_denied"], "授权后仍有根目录无法访问。")


def coverage(container):
    try:
        pid = int(container["State"]["Pid"])
        limit = restart.kernel_limit()
        total = 0
        for entry in Path("/proc/{}/fdinfo".format(pid)).glob("[0-9]*"):
            try:
                with entry.open() as f:
                    total += sum(line.startswith("inotify wd:") for line in f)
            except FileNotFoundError:
                continue
        print("媒体监听参考 · 进程监听数", total, "· 系统每用户上限", limit)
        if total >= limit:
            print("监听额度已满，请核对设置中的覆盖范围。")
        if limit < restart.WATCH_LIMIT:
            print("低于推荐系统额度", restart.WATCH_LIMIT, "。支持额度调整时，可在设置 → 监听目录确认提升并重启。")
            print("也可由主机管理员提高 fs.inotify.max_user_watches 并重启 NFM，或缩小媒体监听子目录。")
    except (OSError, ValueError, KeyError):
        print("请在设置中查看媒体监听覆盖情况。")


def run(setup, check_only, confirm):
    probes = getattr(setup, "probes", setup.desired)
    api_ids = getattr(setup, "api_ids", ())
    if not setup.targets:
        print("本次没有需要本地授权的目录。仅递归任务按登录账号权限执行。")
        if not check_only:
            print("核对独立 API 目录请使用 --check，授权请指定 --api-root 根ID。")
        if setup.watch:
            print("存在旧挂载，请在设置页应用更改。旧 ACL 需在 DSM 核对。")
            if check_only:
                raise ValueError("仍有旧挂载待同步。")
        return
    print("NFM 容器", setup.name, "· 服务账号", setup.account)
    pending = setup.changed
    for t in setup.targets:
        print("  ", str(t.path), "·", t.mode, "·", t.action)
        pending = pending or bool(t.missing)
    if getattr(setup, "api", None):
        print("API 根按启用应用的文件权限合并核对。不会增改密钥、应用授权或监听范围。")
        for rid, (_, path, _) in setup.api.items():
            print("  API", rid, "·", str(path))
        if check_only:
            print("如需授权，请另行指定 --api-root 根ID。")
    if not api_ids:
        coverage(setup.current)
    if setup.watch != setup.desired:
        print("按已保存的监听范围同步本地绑定。")
        for source, _ in sorted(set(setup.watch.values()) - set(setup.desired.values())):
            print("  将移除旧绑定或切换读写模式", source, "· 原 ACL 保留")
    live = {k: v for k, v in probes.items() if not k.startswith(sync.PREFIX) or setup.watch.get(k, (None,))[0] == v[0]}
    if live:
        access = sync.probe_access(setup.current, live)
        print("现有根目录访问检查，共", access["locations"], "处，读取被拒", access["read_denied"],
              "处，写入被拒", access["write_denied"], "处。")
        if access["read_denied"] or access["write_denied"]:
            for target, (source, writable) in live.items():
                denied = sync.probe_access(setup.current, {target: (source, writable)})
                if denied["read_denied"] or denied["write_denied"]:
                    print("  ", source, "·", "读取或遍历被拒" if denied["read_denied"] else "写入被拒")
        if not pending:
            check(not access["read_denied"] and not access["write_denied"],
                  "授权已存在但访问仍受限，请检查 DSM 拒绝规则及子目录继承。")
            print("已核对目录访问及授权规则。子目录继承与分片续写仍需实测。无需修改或重启。")
            return
    print("应用后服务账号对选定目录及继承的文件有读写、遍历和删除子项权限，包含已有文件。")
    print("只读挂载仍限制容器写入。保留员工权限和子目录独立 ACL。")
    if check_only:
        raise ValueError("检查发现待同步的挂载或待补的继承权限，未修改。")
    print("仅补充 API 目录 ACL，无需重启。" if api_ids and not setup.changed else "生效期间 NFM 短暂停机。")
    if not confirm():
        print("已取消，未修改。")
        return
    with open(os.open("/run/nfm-watch-access.lock", os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600), "r+b") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        setup.apply()
    print("已验证服务身份和", len(probes), "个根目录的访问权限。")
    if api_ids:
        print("请用新幂等键测试登记、续写、提交和回读。")
    else:
        coverage(sync.inspect(setup.name))
        print("请在设置页查看实际监听覆盖率。部分覆盖还需检查子目录权限及监听上限。")


def main():
    parser = argparse.ArgumentParser(description="群晖 NFM 监听和 API 目录授权助手")
    parser.add_argument("--container", help="多个 NFM 实例时指定容器名")
    parser.add_argument("--check", action="store_true", help="仅检查权限，不修改或重启")
    parser.add_argument("--api-root", action="append", default=[], metavar="ID",
                        help="只处理指定的已授权 API 文件根，可重复指定。未指定时 --check 核对监听和所有已授权 API 文件根")
    args = parser.parse_args()
    check(os.geteuid() == 0, "请使用 sudo /usr/bin/python3 -I -B 运行。")
    check(all(Path(tool).is_file() for tool in (sync.DOCKER, ACL)), "需要 DSM 和 Container Manager。")
    os.umask(0o077)
    run(Setup(discover(args.container), args.api_root, args.check), args.check,
        lambda: sys.stdin.isatty() and input("确认以上目录并应用？ [y/N] ").strip().lower() in ("y", "yes"))


if __name__ == "__main__":
    try:
        main()
    except (KeyboardInterrupt, EOFError):
        sys.exit("已中止。")
    except (OSError, KeyError, TypeError, ValueError, sqlite3.Error, subprocess.SubprocessError) as exc:
        reason = str(exc) if type(exc) is ValueError else type(exc).__name__
        if reason == "invalid_service_identity":
            reason = "请用仅属 users 的非管理员专用账号部署，使用数字 UID:GID 并移除额外组。"
        if reason == "active_tasks_try_later":
            reason = "当前有任务或上传进行中，请在空闲时重试。"
        sys.exit("NFM 授权未完成 · " + reason)
