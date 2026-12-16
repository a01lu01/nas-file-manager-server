import contextlib
import io
import json
import os
import sqlite3
from pathlib import Path
import tempfile
import unittest
from types import SimpleNamespace
from unittest.mock import Mock, patch

import setup_watch_access as tool


def sample(entries=()):
    all_entries = ["group:staff:deny:--x----------:----", "user:other:allow:r-x---a-R-c--:fd--", *entries]
    return "Archive: has_ACL\n" + "\n".join(
        f" [{i}] {entry} (level:0)" for i, entry in enumerate(all_entries))


class Permissions(unittest.TestCase):
    def test_jobs_skip_local_permissions_and_scope_read_only(self):
        items = [{"media": False, "finalize": False}, {"media": True, "finalize": False,
                  "media_directory": "课程/本月"}, {"media": True, "finalize": True, "media_directory": "本月"}]
        roots = {"a": ("/volume2/教学", False), "b": ("/volume1/资料", True)}
        granted = tool.permissions(roots, {"storage_watches": items})
        self.assertEqual(granted, {Path("/volume2/教学"): (tool.LIST,),
                                   Path("/volume2/教学/课程"): (tool.ENTER,),
                                   Path("/volume2/教学/课程/本月"): (tool.READ, tool.FILES),
                                   Path("/volume1/资料"): (tool.SUBMIT, tool.FILES)})
        self.assertEqual(tool.SUBMIT, "rwxp-Da-R-c--:-d--")
        for rule in [tool.READ, tool.FILES, tool.LIST, tool.ENTER]:
            self.assertFalse(set("wpdDAWCo").intersection(rule.split(":")[0]))
        self.assertEqual(tool.permissions({}, {"storage_watches": items[:1]}), {})
        for unsafe in ("../员工", "年度/@eaDir", "/etc"):
            items[1]["media_directory"] = unsafe
            with self.assertRaises(ValueError):
                tool.permissions(roots, {"storage_watches": items})

    @patch.object(tool.pwd, "getpwall", return_value=[])
    @patch.object(tool.grp, "getgrgid", return_value=SimpleNamespace(gr_name=tool.GROUP))
    @patch.object(tool.grp, "getgrnam")
    def test_no_staff_or_primary_groups(self, by_name, by_number, accounts):
        entry = SimpleNamespace(gr_mem=[], gr_gid=74300)
        by_name.return_value = entry
        self.assertEqual(tool.dedicated_group(), 74300)
        entry.gr_mem.append("employee")
        self.assertRaises(ValueError, tool.dedicated_group)
        entry.gr_mem.clear()
        accounts.return_value = [SimpleNamespace(pw_gid=74300)]
        self.assertRaises(ValueError, tool.dedicated_group)
        accounts.return_value = []
        by_number.return_value.gr_name = "administrators"
        self.assertRaises(ValueError, tool.dedicated_group)

    def test_prefer_pinned_instance_and_reject_ambiguous(self):
        with tempfile.TemporaryDirectory() as d, patch.object(tool.sync, "run", return_value="alpha\nbeta"):
            path = Path(d).resolve()
            with patch.object(tool, "HOME", path):
                self.assertRaises(ValueError, tool.discover, None)
                self.assertEqual(tool.discover("alpha"), "alpha")
                self.assertRaises(ValueError, tool.discover, "--privileged")
                (path / "deployment.json").write_text('{"container":"beta"}')
                with patch.object(Path, "stat", return_value=SimpleNamespace(st_uid=0,
                                  st_mode=0o100600)), patch.object(Path, "resolve", lambda p: p):
                    self.assertEqual(tool.discover(None), "beta")

    def test_compose_only_allows_target_binds_and_approved_gid(self):
        original = {"image": "nfm:7", "user": "123:100", "volumes": []}
        entry = dict(type="bind", source="/volume1/视频", target=tool.sync.PREFIX+"id", read_only=True)
        new = dict(original, group_add=["73500"], volumes=[entry])
        expected = {entry["target"]: (entry["source"], False)}
        tool.same_service(original, new, expected, ["73500"])
        for modified in [dict(new, privileged=True), dict(new, group_add=["101"]),
                         dict(new, volumes=[dict(entry, read_only=False)]),
                         dict(new, volumes=[entry, entry]), dict(new, user="0")]:
            self.assertRaises(ValueError, tool.same_service, original, modified, expected, ["73500"])


class ApplicationAccess(unittest.TestCase):
    def setUp(self):
        self.root = {"id": "oa", "backend": "delegated_local", "path": "/srv/oa"}
        self.config = {"roots": [self.root, dict(self.root, id="other", path="/srv/second")]}
        self.mounts = {"/srv/oa": ("/volume1/Docs/Intake", True), "/srv/second": ("/volume2/Archive", False)}
        self.base = Path("/volume1/docker/nfm")
        self.grants = {"oa": {"list", "read", "upload", "copy", "delete"}, "other": {"read"}}

    def plan(self, *selected):
        return tool.api_permissions(self.config, self.grants, self.mounts, self.base, selected)

    def test_static_and_managed_only_enabled_application_grants(self):
        def principal(rid, op, **attrs):
            return {**{"kind": "application", "enabled": True,
                       "grants": [{"root_id": rid, "permissions": [op]}]}, **attrs}
        with tempfile.TemporaryDirectory() as tmp:
            state = Path(tmp).resolve()
            self.config["principals"] = [principal("oa", "read"), principal("worker", "upload", kind="worker"),
                                         principal("other", "jobs"), principal("disabled", "upload", enabled=False)]
            entries = [principal("oa", "upload"), principal("later", "upload", enabled=False)]
            with contextlib.closing(sqlite3.connect(state / "nfm.db")) as db:
                db.execute("create table metadata(key text, value text)")
                db.execute("insert into metadata values('managed_applications', ?)",
                           (json.dumps([{"principal": p} for p in entries]),))
                db.commit()
            self.assertEqual(tool.application_grants(self.config, state), {"oa": {"read", "upload"}})

    def test_mount_visibility_does_not_create_acl_needs(self):
        mid = "api-mount-" + "a"*32
        dest = tool.sync.PREFIX + "d"*32
        mount = {dest: ("/volume1/Docs", True)}
        app = {"principal": {"kind": "application", "enabled": True, "grants": []}, "show_mounts": True}
        with tempfile.TemporaryDirectory() as tmp:
            state = Path(tmp).resolve()
            with contextlib.closing(sqlite3.connect(state / "nfm.db")) as db:
                db.execute("create table metadata(key text, value text)")
                db.execute("insert into metadata values('managed_applications', ?)", (json.dumps([app]),))
                db.commit()
                self.assertEqual(tool.application_grants(self.config, state), {})
                app["mount_grants"] = [{"root_id": mid, "permissions": ["upload"]}]
                db.execute("update metadata set value=?", (json.dumps([app]),))
                db.commit()
            needs = tool.application_grants(self.config, state)
            self.assertEqual(needs, {mid: {"upload"}})
            self.assertRaises(ValueError, tool.api_permissions, self.config, needs, mount, self.base, [mid])
            plan = tool.api_permissions(self.config, needs, mount, self.base, [mid], {mid: dest})
            self.assertEqual(plan[mid][2], (tool.SUBMIT, tool.API_FILES))
            self.assertRaises(ValueError, tool.api_permissions, self.config, {mid: {"upload_finalize"}},
                              mount, self.base, [mid], {mid: dest})

    def test_mount_defaults_exceptions_and_read_only(self):
        one, two, three = ["api-mount-" + x*32 for x in "abc"]
        policy = {"permissions": ["list", "read", "upload", "jobs", "move", "copy", "delete", "video_share"],
                  "overrides": [{"root_id": one, "permissions": []}]}
        binds = {one: True, two: True, three: False}
        result = {v["root_id"]: set(v["permissions"]) for v in tool.policy_grants(policy, binds)}
        self.assertEqual(result, {two: set(policy["permissions"]), three: {"list", "read", "video_share"}})
        policy["overrides"] *= 2
        with self.assertRaises(ValueError):
            list(tool.policy_grants(policy, binds))

    def test_named_scope_and_least_privilege(self):
        self.assertEqual(set(self.plan()), {"oa", "other"})
        self.assertEqual(self.plan("oa", "oa"), {
            "oa": ("/srv/oa", Path("/volume1/Docs/Intake"), (tool.SUBMIT, tool.API_FILES))})
        self.assertEqual(self.plan("other")["other"][2], (tool.READ, tool.FILES))
        self.assertEqual(tool.API_FILES, "rw-p--a-R-c--:f-i-")
        for op, rights in [("list", (tool.READ,)), ("read", (tool.READ, tool.FILES)),
                           ("delete", (tool.SUBMIT,)), ("copy", (tool.SUBMIT, tool.FILES))]:
            self.grants["oa"] = {op}
            self.assertEqual(self.plan("oa")["oa"][2], rights)
        self.assertRaises(ValueError, self.plan, "unknown")
        self.grants["oa"] = {"unsupported"}
        self.assertRaises(ValueError, self.plan, "oa")

    def test_never_enable_web_root_or_upgrade_read_only_binding(self):
        self.grants["other"] = {"upload"}
        self.assertRaises(ValueError, self.plan, "other")
        self.root["read_only"] = True
        self.assertRaises(ValueError, self.plan, "oa")
        self.root.update(backend="nas_smb", read_only=False)
        self.assertRaises(ValueError, self.plan, "oa")

    def test_system_deployment_redirect_and_overlapping_bind_rejected(self):
        for source in ["/", "/volume1", "/volume1/docker", "/volume1/docker/nfm/state",
                       "/volume1/homes/users", "/volume1/@appstore", "/volume1/Share/../Other",
                       "/volume1/docker/project/files", "/etc", "/volume1/Docs/.nfm-internal",
                       "/volume1/Docs/#recycle", "/volume2/Archive"]:
            with self.subTest(source=source):
                self.mounts["/srv/oa"] = (source, True)
                self.assertRaises(ValueError, self.plan, "oa")
        self.mounts["/srv/oa"] = ("/volume1/docker/testing/files/intake", True)
        self.assertEqual(len(self.plan("oa")), 1)
        self.mounts["/srv/oa/config"] = ("/etc", False)
        self.assertRaises(ValueError, self.plan, "oa")
        self.root["path"] = "/srv/oa/indirect"
        self.assertRaises(ValueError, self.plan, "oa")

    def test_same_directory_checked_in_container_namespace(self):
        with patch.object(tool, "open_dir", return_value=20), patch.object(tool.os, "close"), \
                patch.object(tool.os, "fstat", return_value=SimpleNamespace(st_ino=100, st_dev=1)), \
                patch.object(Path, "stat", return_value=SimpleNamespace(st_ino=101, st_dev=1)):
            self.assertRaises(ValueError, tool.verify_api_mounts, {"State": {"Pid": 80}}, self.plan("oa"))

    def test_native_inherited_only_acl_and_invalid_flags(self):
        raw = sample().replace("has_ACL", "is_inherit,is_support_ACL ").replace("level:0", "level:3")
        self.assertEqual(len(tool.parse_acl(raw)), 2)
        for invalid in (raw.replace("level:3", "level:0"), raw.replace("is_inherit,", ""),
                        raw.replace("is_support_ACL", "not_has_ACL"), raw + "\nArchive: has_ACL",
                        raw.replace("[1]", "bad"), "Archive: is_inherit,is_support_ACL"):
            self.assertRaises(ValueError, tool.parse_acl, invalid)

    def test_standalone_compose_needs_no_nas_identity_or_watch_policy(self):
        cfg = tool.Setup.__new__(tool.Setup)
        cfg.config = Mock()
        cfg.config.read_bytes.return_value = json.dumps(self.config).encode()
        cfg.current, cfg.watch, cfg.old, cfg.base, cfg.state = {}, {}, self.mounts, self.base, Path("/tmp")
        with patch.object(tool.sync, "read_settings", return_value={}), \
                patch.object(tool, "verify_api_mounts"), \
                patch.object(tool, "application_grants", return_value=self.grants):
            cfg.api_ids, cfg.audit = (), True
            self.assertEqual(set(cfg.load(False)[3]), {"oa", "other"})
            cfg.audit = False
            self.assertEqual(cfg.load(False)[3], {})
            cfg.api_ids = ("oa",)
            cfg.watch = {tool.sync.PREFIX + "test": ("/volume1/Video", False)}
            snapshot = cfg.load(True)
            self.assertEqual(snapshot[1], cfg.watch)
            self.assertEqual(set(snapshot[3]), {"oa"})
            cfg.audit = True
            self.assertRaises(ValueError, cfg.apply)

    def test_api_acl_only_checks_access_and_rolls_back_without_restart(self):
        cfg = tool.Setup.__new__(tool.Setup)
        cfg.current, cfg.api_ids, cfg.changed, cfg.pin = {}, ("oa",), False, True
        cfg.verify, cfg.verify_access = Mock(), Mock()
        t = Mock()
        t.open.return_value = contextlib.nullcontext(31)
        cfg.targets = [t]
        with patch.object(tool, "acl"), patch.object(tool, "command") as cmd, \
                patch.object(tool.sync, "run") as docker:
            cfg.switch([], None)
            t.apply.assert_called_once()
            t.undo.assert_not_called()
            cfg.verify_access.assert_called_once_with(cfg.current)
            cfg.verify_access.side_effect = ValueError("denied")
            self.assertRaises(ValueError, cfg.switch, [], None)
            t.undo.assert_called_once()
            cmd.assert_not_called()
            docker.assert_not_called()


class TargetTest(unittest.TestCase):
    def setUp(self):
        tmp = tempfile.TemporaryDirectory()
        self.addCleanup(tmp.cleanup)
        self.path = Path(tmp.name).resolve() / "校区 A"
        self.path.mkdir()
        self.entries = []
        self.ops = []
        def acl(fd, op="-get", *args):
            self.assertEqual(os.fstat(fd).st_ino, self.path.stat().st_ino)
            if op == "-add":
                self.entries.append(args[0])
                self.ops.append(op)
            if op == "-del":
                self.entries.pop(int(args[0]) - 2)
                self.ops.append(op)
            return sample(self.entries)
        fake = patch.object(tool, "acl", side_effect=acl)
        self.mock = fake.start()
        self.addCleanup(fake.stop)

    def target(self, kind=tool.SUBMIT):
        return tool.Target(self.path, (kind, tool.FILES))

    def test_preserve_existing_aces_rerun_and_rollback(self):
        t = self.target()
        t.apply()
        self.assertEqual(self.ops, ["-add", "-add"])
        self.target().apply()
        self.target(tool.READ).apply()
        self.assertEqual(self.ops, ["-add", "-add"])
        self.assertEqual(tool.others(sample(self.entries)), tool.others(sample()))
        t.undo()
        self.assertEqual(self.entries, [])

    def test_read_rule_does_not_grant_writes_and_api_writes_cover_reads(self):
        self.entries.extend([tool.ace(tool.SUBMIT), tool.ace(tool.FILES)])
        target = tool.Target(self.path, (tool.SUBMIT, tool.API_FILES))
        self.assertEqual(target.missing, [tool.ace(tool.API_FILES)])
        target.apply()
        self.assertFalse(tool.Target(self.path, (tool.SUBMIT, tool.API_FILES)).missing)
        self.assertFalse(self.target(tool.READ).missing)
        target.undo()
        self.assertEqual(self.entries, [tool.ace(tool.SUBMIT), tool.ace(tool.FILES)])

    def test_never_override_deny_or_concurrent_edits(self):
        self.entries.append("group:nfm-service:deny:r------------:fd--")
        self.assertRaises(ValueError, self.target)
        self.entries.clear()
        t = self.target()
        self.entries.append("group:unrelated:allow:r-----a-R-c--:fd--")
        self.assertRaises(ValueError, t.apply)
        self.assertFalse(self.ops)

    def test_allow_reorder_only_at_same_level(self):
        a = "group:a:allow:r-x----------:----"
        b = "group:b:allow:r-x----------:----"
        d = "group:c:deny:r-x----------:----"
        key = lambda *e: tool.ordered_acl(sample(e))
        self.assertEqual(key(a, b), key(b, a))
        self.assertNotEqual(key(a, d, b), key(b, d, a))
        self.assertNotEqual(key(a, a, b), key(a, b))
        self.assertNotEqual(key(a), tool.ordered_acl(sample([a]).replace("(level:0)", "(level:1)")))

    def test_mask_never_grants_jobs_only_or_extra_scopes(self):
        items = [{"media": False, "finalize": False}, {"media": True, "finalize": False},
                 {"media": False, "finalize": True}]
        settings = {"storage_watches": items}
        src = {"r": ("a", False), "w": ("b", True)}
        self.assertEqual(tool.restart.selected_access(2, src, settings)[0], {"r": src["r"]})
        for mask in (0, 1, 9, 128):
            self.assertRaises(ValueError, tool.restart.selected_access, mask, src, settings)

    def test_directory_replaced_after_prompt(self):
        t = self.target()
        moved = self.path.rename(self.path.parent / "old")
        self.path.mkdir()
        self.assertRaises(ValueError, t.apply)
        link = self.path.parent / "alias"
        link.symlink_to(moved)
        self.assertRaises(OSError, tool.Target, link, (tool.READ, tool.FILES))
        self.assertFalse(self.ops)

    def test_second_acl_write_fails_keep_first_reversible(self):
        t = self.target()
        before = self.mock.side_effect
        def interrupted(fd, op="-get", *args):
            if op == "-add" and self.entries:
                raise OSError("test error")
            return before(fd, op, *args)
        self.mock.side_effect = interrupted
        self.assertRaises(OSError, t.apply)
        t.undo()
        self.assertEqual(self.ops, ["-add", "-del"])
        self.assertEqual(self.entries, [])


class Installer(unittest.TestCase):
    def test_preview_cancel_idempotence(self):
        cfg = SimpleNamespace(name="nfm", targets=[SimpleNamespace(path=Path("/volume2/b"), mode="只读",
                              missing=False, extra=False)], gid=12500, changed=True, apply=Mock(),
                              watch={}, desired={"a": ("/volume2/b", False)}, current={})
        confirm = Mock(return_value=False)
        with contextlib.redirect_stdout(io.StringIO()), patch.object(tool, "coverage"), \
                patch.object(tool.sync, "probe_access", return_value=dict(locations=1, read_denied=0, write_denied=0)):
            tool.run(cfg, True, confirm)
            confirm.assert_not_called()
            tool.run(cfg, False, confirm)
            cfg.changed = False
            cfg.watch = cfg.desired
            tool.run(cfg, False, confirm)
            confirm.assert_called_once()
            cfg.apply.assert_not_called()

    def test_recreate_failure_rolls_back_and_restarts_agent(self):
        with tempfile.TemporaryDirectory() as d, patch.object(tool, "command", return_value=""), \
                patch.object(tool.sync, "run"), patch.object(tool.sync, "read_settings", return_value={}), \
                patch.object(tool, "dedicated_group", return_value=12500):
            cfg = tool.Setup.__new__(tool.Setup)
            cfg.name = "nfm"
            cfg.base = Path(d).resolve()
            cfg.state = cfg.base / "state"
            cfg.state.mkdir()
            (cfg.state / "nfm.db").write_bytes(b"test")
            cfg.config = cfg.base / "config.json"
            cfg.config.write_bytes(b"{}")
            cfg.gid = 12500
            cfg.snapshot = ({}, {}, b"{}")
            cfg.saved = cfg.old = cfg.expected = cfg.old_model = {}
            cfg.pin = cfg.base / "deployment.json"
            cfg.previous = b"prior"
            cfg.groups = []
            cfg.layers = ["original"]
            cfg.present = False
            cfg.model = Mock(return_value={"group_add": ["12500"]})
            cfg.verify = Mock()
            cfg.targets = [Mock()]
            cfg.targets[0].open.return_value = contextlib.nullcontext(51)
            cfg.start = Mock(side_effect=[RuntimeError("unhealthy"), {}])
            cfg.activate_agent = Mock()
            self.assertRaises(RuntimeError, cfg.switch, ["new"], cfg.base)
            cfg.targets[0].undo.assert_called_once()
            self.assertEqual(cfg.start.call_count, 2)
            cfg.start.assert_called_with(["original"], {}, [])
            cfg.activate_agent.assert_called_once_with(b"prior")

    def test_check_before_creating_group(self):
        cfg = tool.Setup.__new__(tool.Setup)
        cfg.verify = Mock(side_effect=ValueError("active_tasks_try_later"))
        with patch.object(tool, "command") as cmd:
            self.assertRaises(ValueError, cfg.apply)
            cmd.assert_not_called()

    def test_new_install_after_confirmation_creates_empty_group_and_restarts_once(self):
        with tempfile.TemporaryDirectory() as d, contextlib.ExitStack() as stack:
            cfg = tool.Setup.__new__(tool.Setup)
            cfg.name = "nfm"
            cfg.base = Path(d).resolve()
            cfg.state = cfg.base / "state"
            cfg.state.mkdir()
            (cfg.state / "nfm.db").write_bytes(b"db")
            cfg.config = cfg.base / "config.json"
            cfg.config.write_bytes(b"{}")
            cfg.gid = cfg.pin = None
            cfg.present = False
            cfg.groups = []
            cfg.layers = [cfg.base / "compose.yaml"]
            cfg.saved = {}
            cfg.snapshot = ({}, {}, b"{}")
            cfg.watch = {}
            cfg.desired = cfg.expected = {tool.sync.PREFIX+"abc": ("/volume1/课件", False)}
            cfg.old_model = {"image": "nfm:7"}
            cfg.changed = True
            cfg.verify = Mock()
            cfg.model = Mock(return_value={**cfg.old_model, "group_add": ["77701"],
                                           "volumes": tool.sync.override(cfg.desired)["services"][tool.sync.SERVICE]["volumes"]})
            cfg.start = Mock(return_value={})
            cfg.targets = [Mock(path=Path("/volume1/课件"), original=sample(), missing=[tool.ace(tool.READ)])]
            cfg.targets[0].open.return_value = contextlib.nullcontext(51)
            cmd = stack.enter_context(patch.object(tool, "command", return_value=""))
            stack.enter_context(patch.object(tool, "dedicated_group", return_value=77701))
            docker = stack.enter_context(patch.object(tool.sync, "run"))
            stack.enter_context(patch.object(tool.sync, "read_settings", return_value={}))
            stack.enter_context(patch.object(tool.sync, "probe_access", return_value={"read_denied": 0, "write_denied": 0}))
            # Model a root-owned backup directory on non-root development machines.
            real_stat = Path.stat
            def root_stat(p, *a, **kw):
                s = real_stat(p, *a, **kw)
                if "backups" in p.parts:
                    return SimpleNamespace(st_uid=0, st_mode=s.st_mode)
                return s
            stack.enter_context(patch.object(Path, "stat", root_stat))
            cfg.apply()
            cmd.assert_any_call(tool.GROUP_TOOL, "--add", "nfm-service")
            cfg.targets[0].apply.assert_called_once()
            cfg.targets[0].undo.assert_not_called()
            cfg.start.assert_called_once()
            layers, mounts, gids = cfg.start.call_args.args
            self.assertEqual(layers[-1].name, tool.sync.LAYER)
            self.assertEqual(json.loads(layers[-2].read_bytes())["services"]["nfm-server"]["group_add"], ["77701"])
            self.assertEqual(gids, ["77701"])
            self.assertEqual(mounts, cfg.desired)
            docker.assert_called_once_with("stop", "-t", "20", "nfm")

    def test_coverage_counts_dont_claim_kernel_room(self):
        out = io.StringIO()
        p = Mock()
        p.open.return_value = io.StringIO("other\ninotify wd:1\ninotify wd:2\n")
        with patch.object(Path, "read_text", return_value="2"), patch.object(Path, "glob", return_value=[p]), \
                contextlib.redirect_stdout(out):
            tool.coverage({"State": {"Pid": 7}})
        self.assertIn("监听额度已满", out.getvalue())
