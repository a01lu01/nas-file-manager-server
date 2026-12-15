#!/usr/bin/env python3
"""Interactive DSM host setup. Only the host administrator can grant access."""

import argparse
import collections
import contextlib
import fcntl
import grp
import json
import os
from pathlib import Path
import pwd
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
GROUP = "nfm-service"
GROUP_TOOL = "/usr/syno/sbin/synogroup"
ACL = "/usr/syno/bin/synoacltool"
SHARES = Path("/etc/samba/smb.share.conf")
PREFIX = "group:" + GROUP + ":"
# DSM ACL order is rwxpdDaARWcCo. Delete child is a directory right.
# No write to existing file data, delete-self, permission edits or ownership changes.
LIST = "r-x---a-R-c--:----"
ENTER = "--x----------:----"
READ = "r-x---a-R-c--:-d--"
SUBMIT = "rwxp-Da-R-c--:-d--"
FILES = "r-----a-R-c--:f-i-"


def check(ok, message):
    if not ok:
        raise ValueError(message)


def command(*args, fds=()):
    # Never echo command output on failure. Compose may render environment secrets.
    result = subprocess.run(args, stdin=subprocess.DEVNULL, stdout=subprocess.PIPE, stderr=subprocess.PIPE,
                            pass_fds=fds, timeout=120)
    check(not result.returncode, "执行失败 " + Path(args[0]).name + " " + str(args[1]))
    return result.stdout.decode().strip()


def dedicated_group():
    try:
        entry = grp.getgrnam(GROUP)
    except KeyError:
        return None
    check(entry.gr_gid > 0 and grp.getgrgid(entry.gr_gid).gr_name == GROUP
          and not entry.gr_mem and not any(p.pw_gid == entry.gr_gid for p in pwd.getpwall()),
          "同名组不是空的专用组，请先在 DSM 检查。")
    return entry.gr_gid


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
            grants[root] = (SUBMIT, FILES)
            continue
        # A media-only subtree needs no access to sibling files. Server also
        # probes R_OK|X_OK on the root of the bind at startup.
        for index, part in enumerate(sync.relative(watch.get("media_directory", ""))):
            grants[root] = (LIST if not index else ENTER,)
            root = root / part
        grants[root] = (READ, FILES)
    return grants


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
    check("has_ACL" in raw, "目录未启用 DSM ACL，未切换权限模式。")
    entries = []
    for line in raw.splitlines():
        m = re.fullmatch(r"\s*\[(\d+)\]\s+(.+?)\s*", line)
        if m:
            entries.append((int(m[1]), m[2]))
    check(entries and len(entries) == raw.count(":deny:") + raw.count(":allow:"),
          "无法完整读取原权限，已停止。")
    return entries


def others(raw):
    return [ace for _, ace in parse_acl(raw) if not ace.startswith(PREFIX)]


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


def ours(raw):
    return [(n, ace.split(" (level:", 1)[0].strip())
            for n, ace in parse_acl(raw) if ace.startswith(PREFIX)]


def ace(rights):
    return PREFIX + "allow:" + rights


def acl(fd, op="-get", *extra):
    return command(ACL, op, "/proc/self/fd/" + str(fd), *extra, fds=(fd,))


class Target:
    def __init__(self, path, rights):
        self.path = path
        with self.open() as fd:
            self.inode = identity(fd)
            self.original = acl(fd)
        self.required = [ace(r) for r in rights]
        existing = [e for _, e in ours(self.original)]
        # Never replace, weaken or remove a manually defined entry.
        check(all(e.startswith(PREFIX + "allow:") for e in existing),
              "专用组有明确拒绝条目，请手动核对 " + str(path))
        self.extra = set(existing).difference(self.required)
        # Do not create a duplicate read rule when narrowing a former writable bind.
        covers = set(existing)
        if ace(SUBMIT) in existing:
            covers.add(ace(READ))
        self.missing = [e for e in self.required if e not in covers]
        self.added = []
        self.mode = {SUBMIT: "读取和上传代收尾", READ: "只读监听", LIST: "仅列当前目录", ENTER: "仅穿越"}[rights[0]]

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
        prior = [e for _, e in ours(self.original)]
        check(ordered_acl(raw, self.added) == ordered_acl(self.original) and
              collections.Counter(e for _, e in ours(raw)) == collections.Counter(prior + self.added),
              "ACL 与预期不符，停止修改 " + str(self.path))

    def apply(self):
        with self.open() as fd:
            self.verify(acl(fd))
            for entry in self.missing:
                try:
                    acl(fd, "-add", entry)
                finally:
                    raw = acl(fd)
                    if any(e == entry for _, e in ours(raw)):
                        self.added.append(entry)
                self.verify(raw)
                check(entry in self.added, "专用组授权未生效。")

    def undo(self):
        if not self.added:
            return
        with self.open() as fd:
            while self.added:
                raw = acl(fd)
                self.verify(raw)
                index, = [i for i, e in parse_acl(raw) if e == self.added[-1] + " (level:0)"]
                acl(fd, "-del", str(index))
                self.added.pop()
                self.verify(acl(fd))


def private_file(path, data):
    with path.open("xb") as f:
        os.fchmod(f.fileno(), 0o600)
        f.write(data)
        f.flush()
        os.fsync(f.fileno())
    check(path.stat().st_uid == 0 and not path.stat().st_mode & 0o077, "备份文件权限异常。")


def same_service(before, after, expected, groups):
    """Only the dedicated supplemental GID and the planned binds may differ."""
    def parts(model):
        rest = dict(model)
        volumes = rest.pop("volumes", [])
        added = [str(x) for x in rest.pop("group_add", []) or []]
        rest["volumes"] = [v for v in volumes if not v["target"].startswith(sync.PREFIX)]
        return rest, volumes, added
    original, _, _ = parts(before)
    proposed, mounts, added = parts(after)
    actual = {v["target"]: (v["source"], not v.get("read_only", False))
              for v in mounts if v["type"] == "bind"}
    check(original == proposed and actual == expected and added == groups
          and len({v["target"] for v in mounts}) == len(mounts), "Compose 还有其他变动，已停止。")


def verified_user(container):
    user = container["Config"]["User"]
    check(re.fullmatch(r"[1-9][0-9]*(:[1-9][0-9]*)?", user)
          and not container["HostConfig"]["Privileged"]
          and container["State"].get("Health", {}).get("Status") == "healthy",
          "需要健康、非特权、数字非 root 用户的 NFM 容器。")
    return user

class Setup:
    def __init__(self, name):
        self.name = name
        c = self.current = sync.inspect(name)
        labels = c["Config"]["Labels"]
        self.user = verified_user(c)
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
        self.gid = dedicated_group()
        self.groups = list(c["HostConfig"].get("GroupAdd") or [])
        self.targets = [Target(p, r) for p, r in permissions(self.desired, self.saved).items()]
        self.present = self.gid is not None and str(self.gid) in self.groups
        if self.gid is None:
            check(not any(ours(t.original) for t in self.targets),
                  "存在无法确认归属的旧权限，请管理员核对。")
        self.changed = not self.present or self.watch != self.desired
        self.old_model = self.model(self.layers)
        check(self.old_model["user"] == self.user
              and self.old_model["image"] == c["Config"]["Image"]
              and json.loads(sync.run("image", "inspect", c["Config"]["Image"]))[0]["Id"] == c["Image"],
              "镜像或容器用户已变更。")
        same_service(self.old_model, self.old_model, self.old, self.groups)

    def load(self, idle):
        raw = self.config.read_bytes()
        cfg = json.loads(raw)
        check(self.old.get(cfg["nas"]["identity_directory"]) == ("/etc", False),
              "未找到 DSM 只读身份映射。")
        saved = sync.read_settings(self.state, idle)
        check(isinstance((cfg.get("administration") or {}).get("storage_watches"), dict),
              "请先启用监听目录策略，参见发行包中的 storage-watches.md。")
        return saved, sync.plan(cfg, saved, sync.share_index(SHARES)), raw

    def verify(self):
        current = sync.inspect(self.name)
        check(current["Id"] == self.current["Id"] and self.snapshot == self.load(True)
              and self.model(self.layers) == self.old_model and dedicated_group() == self.gid,
              "部署、组或监听目录已变更，请重试。")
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
        if not self.present:
            path = backup / "compose.nfm-access.json"
            private_file(path, json.dumps({"services": {sync.SERVICE: {"group_add": [str(self.gid)]}}}).encode())
            layers.append(path)
        if self.desired:
            if self.watch == self.desired and self.layers[-1].name == sync.LAYER:
                layers.append(self.layers[-1])
            else:
                path = backup / sync.LAYER
                private_file(path, json.dumps(sync.override(self.desired)).encode())
                layers.append(path)
        check(layers, "缺少基础 Compose 配置。")
        same_service(self.old_model, self.model(layers), self.expected, self.final_groups())
        return layers

    def final_groups(self):
        return self.groups + ([] if self.present else [str(self.gid)])

    def start(self, layers, mounts, groups):
        if self.changed:
            sync.run(*self.compose(layers), "up", "-d", "--no-deps", "--no-build", "--pull", "never", sync.SERVICE)
        else:
            sync.run("start", self.name)
        sync.wait_healthy(self.name, mounts, self.current["Image"])
        c = sync.inspect(self.name)
        check(verified_user(c) == self.user and (c["HostConfig"].get("GroupAdd") or []) == groups
              and c["HostConfig"]["RestartPolicy"] == self.current["HostConfig"]["RestartPolicy"],
              "用户、服务组或重启策略不一致。")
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
        self.verify()
        parent = self.base / "backups"
        check(not parent.is_symlink(), "备份目录无效。")
        parent.mkdir(mode=0o700, exist_ok=True)
        backup = Path(tempfile.mkdtemp(prefix="watch-access-", dir=str(parent)))
        backup.chmod(0o700)
        check(backup.resolve() == backup and backup.stat().st_uid == 0
              and not backup.stat().st_mode & 0o077, "请检查本机备份目录。")
        print("变更记录", backup, flush=True)
        record = {"layers": [str(p) for p in self.layers], "groups": self.groups,
                  "acl": {str(t.path): t.original for t in self.targets},
                  "add": {str(t.path): t.missing for t in self.targets if t.missing}}
        private_file(backup / "before.json", json.dumps(record, ensure_ascii=False).encode())
        if self.pin:
            private_file(backup / "before-binding.json", self.previous)
        if self.gid is None:
            command(GROUP_TOOL, "--add", GROUP)
            self.gid = dedicated_group()
            check(self.gid is not None, "专用组创建失败。")
        layers = self.prepare(backup)
        self.verify()
        self.switch(layers, backup)

    def switch(self, layers, backup):
        stopped = False
        pinned = False
        try:
            if self.pin:
                command(CTL, "stop", UNIT)
            self.verify()
            for t in self.targets:
                t.apply()
            self.verify()
            for t in self.targets:
                with t.open() as fd:
                    t.verify(acl(fd))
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
            check(sync.read_settings(backup, True) == self.saved and dedicated_group() == self.gid and
                  self.config.read_bytes() == self.snapshot[2], "停机前监听配置发生变化。")
            same_service(self.old_model, self.model(layers), self.expected, self.final_groups())
            c = self.start(layers, self.expected, self.final_groups())
            for t in self.targets:
                with t.open() as fd:
                    t.verify(acl(fd))
            result = sync.probe_access(c, self.desired)
            check(not result["read_denied"] and not result["write_denied"], "授权后仍有根目录无法访问。")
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
                attempt("容器", lambda: self.start(self.layers, self.old, self.groups))
            if self.pin:
                attempt("重启绑定", lambda: self.activate_agent(self.previous))
            if failures:
                raise ValueError("回退未完成，请根据变更记录核对 " + "、".join(failures)) from None
            print("已撤回本次授权并保留原部署。新建的空组及备份予以保留。")
            raise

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
    if not setup.targets:
        print("当前没有需要本地授权的监听目录。仅启用递归任务无需设置权限。")
        if setup.watch:
            print("存在旧挂载，请在设置页应用更改。旧 ACL 需在 DSM 核对。")
        return
    print("NFM 容器", setup.name, "· 专用组", GROUP, setup.gid if setup.gid else "将新建空组")
    pending = setup.changed
    for t in setup.targets:
        print("  ", str(t.path), "·", t.mode, "·", "待添加" if t.missing else "已存在")
        if t.extra:
            print("    该组已有额外权限，工具不会移除。请在 DSM 核对。")
        pending = pending or bool(t.missing)
    coverage(setup.current)
    if setup.watch != setup.desired:
        print("按已保存的监听范围同步本地绑定。")
        for source, _ in sorted(set(setup.watch.values()) - set(setup.desired.values())):
            print("  将移除旧绑定或切换读写模式", source, "· 原 ACL 保留")
    else:
        access = sync.probe_access(setup.current, setup.desired)
        print("现有根目录访问检查，共", access["locations"], "处，读取被拒", access["read_denied"],
              "处，写入被拒", access["write_denied"], "处。")
        if not pending:
            check(not access["read_denied"] and not access["write_denied"],
                  "授权已存在但访问仍受限，请检查 DSM 拒绝规则及子目录继承。")
            print("无需修改或重启。")
            return
    print("这些授权可继承到所列范围的子目录和文件。")
    if any(writable for _, writable in setup.desired.values()):
        print("代收尾需要创建和删除子项权限，也可能影响普通子项。")
    print("保留现有 ACL 和员工组，不强制重写子目录。生效期间 NFM 短暂停机。")
    if check_only:
        print("仅预览，未修改。")
        return
    if not confirm():
        print("已取消，未修改。")
        return
    with open(os.open("/run/nfm-watch-access.lock", os.O_RDWR | os.O_CREAT | os.O_NOFOLLOW, 0o600), "r+b") as lock:
        fcntl.flock(lock, fcntl.LOCK_EX | fcntl.LOCK_NB)
        setup.apply()
    coverage(sync.inspect(setup.name))
    print("已验证服务身份和", len(setup.desired), "个根目录的访问权限。")
    print("请在设置页查看实际监听覆盖率。部分覆盖还需检查子目录权限及监听上限。")


def main():
    parser = argparse.ArgumentParser(description="群晖 NFM 监听目录授权助手")
    parser.add_argument("--container", help="多个 NFM 实例时指定容器名")
    parser.add_argument("--check", action="store_true", help="仅检查权限，不修改或重启")
    args = parser.parse_args()
    check(os.geteuid() == 0, "请使用 sudo /usr/bin/python3 -I -B 运行。")
    check(all(Path(tool).is_file() for tool in (sync.DOCKER, GROUP_TOOL, ACL)), "需要 DSM 和 Container Manager。")
    os.umask(0o077)
    run(Setup(discover(args.container)), args.check,
        lambda: sys.stdin.isatty() and input("确认以上目录并应用？ [y/N] ").strip().lower() in ("y", "yes"))


if __name__ == "__main__":
    try:
        main()
    except (KeyboardInterrupt, EOFError):
        sys.exit("已中止。")
    except (OSError, KeyError, TypeError, ValueError, sqlite3.Error, subprocess.SubprocessError) as exc:
        reason = str(exc) if type(exc) is ValueError else type(exc).__name__
        if reason == "active_tasks_try_later":
            reason = "当前有任务或上传进行中，请在空闲时重试。"
        sys.exit("NFM 授权未完成 · " + reason)
