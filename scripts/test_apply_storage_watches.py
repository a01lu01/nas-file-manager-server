import json
from contextlib import closing
from pathlib import Path
import sqlite3
import tempfile
import unittest
from unittest.mock import patch, Mock

import apply_storage_watches as sync


class StorageWatchTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.base = Path(temp.name).resolve()
        self.source = self.base / "volume1/教学部/培训课/冬季 A"
        self.source.mkdir(parents=True)
        self.index = self.base / "smb.share.conf"
        self.index.write_text("""[教学部]
path = "/volume1/教学部/"
[资料]
path=/volume2/资料
[旁路]
path=/volume1/secret
[停用]
available = no
path=/volume1/停用
[docker]
path=/volume1/docker
[homes]
path=/volume1/homes
""", encoding="utf-8")
        self.shares = sync.share_index(self.index)
        self.config = {"administration": {"storage_watches": {"roots": ["teaching"]}},
                       "roots": [{"id": "teaching", "backend": "nas_smb", "read_only": True,
                                  "smb": {"share": "教学部"}}],
                       "nas": {"identity_directory": "/run/nas-identity"}}
        self.loc = {"root_id": "teaching", "directory": "培训课", "path": "别名"}
        self.w = {"volume_id": "volume1", "root_id": "teaching", "location_directory": "培训课",
                  "directory": "冬季 A", "jobs": True, "media": True, "finalize": False}
        self.saved = {"volumes": [{"id": "volume1", "locations": [self.loc]}], "storage_watches": [self.w]}

    def bindings(self):
        return sync.plan(self.config, self.saved, self.shares, self.base)

    def test_api_mounts_are_exact_and_independent_of_labels(self):
        matches = {}
        sync.plan(self.config, self.saved, self.shares, self.base, api_mounts=matches)
        self.assertEqual(matches, {})
        self.w.update(directory="", media_directory="冬季 A")
        sync.plan(self.config, self.saved, self.shares, self.base, api_mounts=matches)
        self.assertEqual(matches, {})
        self.w.update(finalize=True)
        self.loc["path"] = "New label"
        sync.plan(self.config, self.saved, self.shares, self.base, api_mounts=matches)
        self.assertEqual(matches, {"api-mount-" + sync.key("volume1", "teaching", "教学部", "培训课"):
                                  sync.PREFIX + sync.key("volume1", "教学部", "培训课")})

    def test_real_source_not_label_or_job_only(self):
        self.assertEqual(self.shares, [("volume1", "教学部"), ("volume2", "资料")])
        dest = "/srv/nfm-watches/888c15d30a5e50609cc15dfa5cd4b283"
        self.assertEqual(self.bindings(), {dest: (str(self.source), False)})
        self.loc["path"] = "/volume1/fake"
        self.w.update(finalize=True, media=False)
        self.assertEqual(self.bindings(), {dest: (str(self.source), True)})
        bind = sync.override(self.bindings())["services"]["nfm-server"]["volumes"][0]
        self.assertFalse(bind["read_only"])
        self.assertFalse(bind["bind"]["create_host_path"])
        self.w["finalize"] = False
        self.assertEqual(self.bindings(), {})
        self.saved["storage_watches"] = []
        self.assertEqual(self.bindings(), {})

    def test_media_subfolder_does_not_change_finalize_scope(self):
        self.w["finalize"] = True
        original = self.bindings()
        self.w["media_directory"] = "course"
        with self.assertRaises(ValueError):
            self.bindings()
        (self.source / "course").mkdir()
        self.assertEqual(original, self.bindings())
        self.w["media_directory"] = "../"
        with self.assertRaises(ValueError):
            self.bindings()

    def test_dynamic_share_and_exact_directory(self):
        root = self.base / "volume2/资料"
        root.mkdir(parents=True)
        rid = "dsm-folder-" + sync.key("volume2", "资料")
        self.saved["volumes"] = [{"id": "volume2", "locations": [{"root_id": rid, "path": "foo"}]}]
        self.w.update(volume_id="volume2", root_id=rid, location_directory="", directory="")
        self.assertEqual(list(self.bindings().values()), [(str(root), False)])
        self.config["roots"].append({"id": "scoped", "smb": {"share": "资料", "prefix": "one"}})
        self.assertRaises(ValueError, self.bindings)

    def test_reject_redirects_unmounted_overlapping_and_absent_paths(self):
        (self.source.parent / "link").symlink_to(self.source)
        for path in ["../other", "no-such-dir", "/tmp", ".nfm-internal", "link", "folder//path", "@eaDir", "#recycle"]:
            with self.subTest(path=path):
                self.w["directory"] = path
                self.assertRaises(ValueError, self.bindings)
        self.w["directory"] = "冬季 A"
        self.saved["storage_watches"].append(dict(self.w, directory=""))
        self.assertRaises(ValueError, self.bindings)
        self.saved["storage_watches"].pop()
        self.loc["directory"] = ""
        self.assertRaises(ValueError, self.bindings)

    def test_idle_check_blocks_active_work(self):
        with closing(sqlite3.connect(self.base / "nfm.db")) as db:
            db.executescript("""CREATE TABLE metadata(key, value);
            CREATE TABLE jobs(state);
            INSERT INTO jobs VALUES ('running');""")
        self.assertEqual(sync.read_settings(self.base), {})
        with self.assertRaisesRegex(ValueError, "active_tasks"):
            sync.read_settings(self.base, True)

    def test_watch_quota_only_during_idle_restart_and_rollback(self):
        conf = self.base / "cfg"
        state = self.base / "state"
        conf.mkdir()
        state.mkdir()
        (conf / "config.json").write_text(json.dumps(self.config))
        layer = self.base / "base.yaml"
        layer.touch()
        prior = {"Id": "ctr", "Image": "sha", "HostConfig": {"Privileged": False},
                 "State": {"Health": {"Status": "healthy"}},
                 "Config": {"Labels": {"com.docker.compose.service": "nfm-server",
                     "com.docker.compose.project": "test", "com.docker.compose.project.working_dir": str(self.base),
                     "com.docker.compose.project.config_files": str(layer)}}}
        self.saved["storage_watches"][0]["media"] = True
        mounts = {"/etc/nfm": (str(conf), False), "/var/lib/nfm": (str(state), True),
                  "/run/nas-identity": ("/etc", False), **self.bindings()}
        events = []
        quota = Mock()
        quota.apply.side_effect = lambda: events.append("raise")
        quota.rollback.side_effect = lambda: events.append("undo")
        with patch.object(sync, "read_settings", return_value=self.saved) as read, \
             patch.object(sync, "inspect", return_value=prior), patch.object(sync, "mounts", return_value=mounts), \
             patch.object(sync, "run", side_effect=lambda *a: events.append(a[0])), \
             patch.object(sync, "share_index", return_value=self.shares), patch.object(sync, "plan", return_value=self.bindings()), \
             patch.object(sync, "wait_healthy", side_effect=[ValueError("unhealthy"), None, None]):
            def run():
                sync.synchronize("nfm", True, guard=Mock(), adjustment=quota)
            read.side_effect = ValueError("active_tasks_try_later")
            self.assertRaises(ValueError, run)
            self.assertEqual(events, [])
            read.side_effect = None
            self.assertRaisesRegex(ValueError, "unhealthy", run)
            self.assertEqual(events, ["stop", "raise", "start", "undo", "start"])
            events.clear()
            run()
            self.assertEqual(events, ["stop", "raise", "start"])

    def test_restart_retains_previous_compose_layers_and_rolls_back_on_failure(self):
        conf = self.base / "cfg"
        state = self.base / "state"
        for directory in (conf, state, self.base / "backups"):
            directory.mkdir()
        (conf / "config.json").write_text(json.dumps(self.config))
        base_layer = self.base / "base.yaml"
        base_layer.touch()
        prior = {"Id": "ctr", "Image": "sha", "HostConfig": {"Privileged": False},
                 "State": {"Health": {"Status": "healthy"}},
                 "Config": {"User": "100:100", "Image": "server", "Labels": {
                     "com.docker.compose.project": "test", "com.docker.compose.service": "nfm-server",
                     "com.docker.compose.project.working_dir": str(self.base),
                     "com.docker.compose.project.config_files": str(base_layer)}},
                 "Mounts": [{"Type": "bind", "Destination": dst, "Source": str(src), "RW": rw} for dst, src, rw in
                            [("/etc/nfm", conf, False), ("/var/lib/nfm", state, True),
                             ("/run/nas-identity", "/etc", False)]]}
        calls = []
        def run(*args):
            calls.append(args)
            if "config" in args:
                binds = [{"source": src, "target": dst, "type": "bind", "read_only": not rw}
                         for dst, (src, rw) in sync.mounts(prior).items()]
                if args[-4].endswith(".json"):
                    binds += json.loads(Path(args[-4]).read_text())["services"]["nfm-server"]["volumes"]
                return json.dumps({"services": {"nfm-server": {"image": "server", "user": "100:100", "volumes": binds}}})
            if args[0] == "image":
                return '[{"Id":"sha"}]'
        with patch.object(sync, "read_settings", return_value=self.saved), \
             patch.object(sync, "inspect", return_value=prior), patch.object(sync, "run", side_effect=run), \
             patch.object(sync, "wait_healthy", side_effect=[ValueError("test_failed"), None]), \
             patch.object(sync, "share_index", return_value=self.shares), \
             patch.object(sync, "plan", return_value=self.bindings()):
            sync.synchronize("nfm", False)
            self.assertEqual(calls, [])
            with self.assertRaisesRegex(ValueError, "test_failed"):
                sync.synchronize("nfm", True)
        start = [args for args in calls if "up" in args]
        self.assertEqual(len(start), 2)
        self.assertEqual(start[0].count("-f"), 2)
        self.assertEqual(start[1].count("-f"), 1)
        self.assertIn(str(base_layer), start[1])


if __name__ == "__main__":
    unittest.main()
