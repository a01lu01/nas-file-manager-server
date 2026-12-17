import hashlib
import io
import json
from pathlib import Path
import sqlite3
from contextlib import closing
import struct
import tempfile
import unittest
from unittest.mock import patch, Mock

import nfm_restart_agent as host


TICKET = "a" * 64
REVISION = "b" * 64
REQUEST = ("restart " + TICKET + " " + REVISION + "\n").encode()


def peer(pid=501, uid=1039, line=REQUEST):
    client = Mock()
    client.getsockopt.return_value = struct.pack("3i", pid, uid, 100)
    client.makefile.return_value = io.BytesIO(line)
    return client


class PlaybackTest(unittest.TestCase):
    def test_root_scope_and_media_subdirectory(self):
        key = host.sync.key("volume1", "Training", "raw")
        binds = {host.sync.PREFIX + key: ("/volume1/Training/raw", False)}
        watch = dict(root_id="training", directory="raw", location_directory="",
                     media=True, media_directory="class")
        saved = dict(storage_watches=[watch])
        valid = "class/lesson/one.mp4"
        target, share = host.playback_scope(binds, key, saved, "watch-" + key, valid)
        self.assertEqual(str(target), "/volume1/Training/raw/" + valid)
        self.assertEqual(share, "Training")
        for name in ("classes/private.mp4", "class/../one.mp4", "/etc/passwd", "class/out.mp4.uploading",
                     "class/@eaDir/one.mp4", "class/file.pdf"):
            with self.assertRaises(ValueError):
                host.playback_scope(binds, key, saved, "watch-" + key, name)
        watch["media"] = False
        with self.assertRaises(ValueError):
            host.playback_scope(binds, key, saved, "watch-" + key, valid)

    def test_disabled_and_recycled_account(self):
        uid = 1200
        owner = "nas-1200-" + hashlib.sha256(b"alice").hexdigest()[:16]
        user = Mock(pw_uid=uid, pw_name="alice")
        permissions = " ACL .....[yes]\n WinShare ...[yes]\n Skip smb perm.[yes]"
        with patch.object(host.pwd, "getpwuid", return_value=user), patch.object(host, "nas_info") as info:
            info.side_effect = ["Expired : [false]", permissions]
            self.assertEqual(host.allowed_account(owner, "Training"), uid)
            for answers in (["Expired : [true]"], ["Expired : [false]", "ACL ....[no]"]):
                info.side_effect = answers
                with self.assertRaises(ValueError):
                    host.allowed_account(owner, "Training")
            user.pw_name = "bob"
            with self.assertRaises(ValueError):
                host.allowed_account(owner, "Training")

    def test_playback_requires_active_share_and_current_publication(self):
        with tempfile.TemporaryDirectory() as temp:
            folder = Path(temp).resolve()
            with closing(sqlite3.connect(folder / "nfm.db")) as db:
                db.executescript("""
                CREATE TABLE monitor_candidates(record_json);
                CREATE INDEX monitor_media_ready ON monitor_candidates(json_extract(record_json,'$.MediaReady'));
                CREATE TABLE video_shares(id,owner,video_id,root_id,revoked_ms,expires_ms);
                CREATE TABLE videos(id,current_asset_id,published_asset_id);
                CREATE TABLE video_publications(id,video_id,root_id,source_asset_id);
                CREATE TABLE video_assets(id,root_id,path,identity,read_identity,size_bytes,modified_ms);
                INSERT INTO video_shares VALUES('s','owner','v','root',0,9999999999999);
                INSERT INTO videos VALUES('v','a','p');
                INSERT INTO video_publications VALUES('p','v','root','a');
                INSERT INTO video_assets VALUES('a','root','lesson.mov','local','remote',1,2);
                """)
                self.assertEqual(host.playback_record(folder, "s", "p")[2], "lesson.mov")
                with self.assertRaises(ValueError):
                    host.playback_record(folder, "s", "old")
                db.execute("UPDATE video_shares SET revoked_ms=1")
                db.commit()
                with self.assertRaises(ValueError):
                    host.playback_record(folder, "s", "p")


    def test_playback_refuses_view_substitution(self):
        with tempfile.TemporaryDirectory() as temp:
            folder = Path(temp).resolve()
            with closing(sqlite3.connect(folder / "nfm.db")) as db:
                db.executescript("""
                CREATE TABLE videos(id,current_asset_id,published_asset_id);
                CREATE TABLE video_publications(id,video_id,root_id,source_asset_id);
                CREATE TABLE video_assets(id,root_id,path,identity,read_identity,size_bytes,modified_ms);
                CREATE VIEW video_shares AS SELECT 's' AS id;
                """)
                with self.assertRaises(ValueError):
                    host.playback_record(folder, "s", "p")


class AgentTest(unittest.TestCase):
    def setUp(self):
        self.folder = tempfile.TemporaryDirectory()
        self.addCleanup(self.folder.cleanup)
        self.base = Path(self.folder.name).resolve()
        self.ctrl = self.base / "control"
        self.ctrl.mkdir()
        self.enable(patch.object(host, "CONTROL", self.ctrl))
        self.enable(patch.object(host.socket, "SO_PEERCRED", 17, create=True))
        self.manifest = self.base / "compose.yaml"
        self.manifest.write_text("services: {}")
        (self.base / "config.json").write_text("{}")
        self.current = {
            "State": {"Pid": 501}, "Name": "/nfm-test", "Image": "sha256:demo",
            "Config": {"User": "1039:100", "Labels": {
                "com.docker.compose.service": "nfm-server",
                "com.docker.compose.project": "project",
                "com.docker.compose.project.working_dir": str(self.base),
                "com.docker.compose.project.config_files": str(self.manifest)}},
            "HostConfig": {"Privileged": False},
            "Mounts": [{"Destination": dst, "Source": str(src), "RW": False, "Type": "bind"}
                       for dst, src in [(host.MOUNT, self.ctrl), ("/etc/nfm", self.base)]]}
        self.enable(patch.object(host.sync, "inspect", return_value=self.current))
        self.account = self.enable(patch.object(host.sync, "service_account", return_value="nfm-svc"))
        self.agent = host.Agent(host.deployment(self.current))

    def enable(self, hook):
        self.addCleanup(hook.stop)
        return hook.start()

    def test_renamed_service_account_or_web_administrator_is_rejected(self):
        self.assertEqual(self.agent.pinned["service_account"], "nfm-svc")
        self.account.return_value = "replacement"
        self.assertRaises(ValueError, self.agent.guard, self.current)
        self.account.return_value = "nfm-svc"
        (self.base / "config.json").write_text('{"administration":{"users":["NFM-SVC"]}}')
        self.assertRaises(ValueError, host.deployment, self.current)

    def test_access_adjustment_uses_only_selected_service_account(self):
        import setup_watch_access as access
        scope = {"storage_watches": [{"media": True, "finalize": False}]}
        path = self.base / "watch"
        path.mkdir()
        chosen = {"dest": (str(path), False)}
        adjustment = host.AccessAdjustment(1, TICKET)
        target = Mock(path=path, missing=True, required="user:nfm-svc:allow:" + access.ACCESS,
                      original="before", inode=(3, 4))
        with patch.object(host, "HOME", self.base), patch.object(host, "access_ready", return_value=True), \
                patch.object(host, "digest", return_value="pin"), patch.object(access, "private_file"), \
                patch.object(access, "Target", return_value=target) as cls, \
                patch.object(host.Path, "stat", return_value=Mock(st_dev=1, st_uid=0, st_mode=0o700)), \
                patch.object(host.Path, "resolve", lambda p, **kw: p):
            adjustment.prepare(self.current, chosen, scope)
            cls.assert_called_once_with(path, access.ACCESS, "nfm-svc")
            self.account.return_value = "replacement"
            self.assertRaises(ValueError, adjustment.apply)
            target.apply.assert_not_called()
            self.account.return_value = "nfm-svc"
            adjustment.apply()
            target.apply.assert_called_once()
            adjustment.rollback()
            target.undo.assert_called_once()

    def test_only_exact_protocol_and_process_are_accepted(self):
        for line in [b"restart\n", REQUEST[:-1], REQUEST.replace(b"restart", b"stop"),
                     REQUEST[:-1] + b" container\n", b"restart /volume1 X\n"]:
            with self.assertRaises(ValueError):
                self.agent.handle(peer(line=line))
        for client in (peer(uid=0), peer(pid=500), peer(uid=1000)):
            with self.assertRaises(ValueError):
                self.agent.handle(client)
        self.assertIsNone(self.agent.worker)

    def test_other_image_or_changed_compose_source_fails_before_queueing(self):
        self.current["Image"] = "other"
        self.assertRaises(ValueError, self.agent.handle, peer())
        self.current["Image"] = "sha256:demo"
        self.manifest.write_text("changed")
        self.assertRaises(ValueError, self.agent.handle, peer())
        self.assertIsNone(self.agent.worker)

    def test_duplicate_and_concurrent_submissions(self):
        with patch.object(host.threading, "Thread") as thread:
            client = peer()
            self.agent.handle(client)
            client.sendall.assert_called_once_with(b"accepted\n")
            replay = peer()
            self.agent.handle(replay)
            replay.sendall.assert_called_once_with(b"accepted\n")
            another = peer(line=REQUEST.replace(b"a" * 64, b"c" * 64))
            self.agent.handle(another)
            another.sendall.assert_called_once_with(b"busy\n")
            thread.assert_called_once()
            thread.return_value.start.assert_called_once()

    def test_receipt_has_only_safe_fields_and_restored_is_preserved(self):
        def restore(*args, progress, **kwargs):
            progress("restarting")
            progress("restored")
            raise RuntimeError("internal information")

        def check(result):
            receipt = json.loads((self.ctrl / "receipt.json").read_text())
            self.assertEqual(set(receipt), {"ticket", "revision", "updated", "state"})
            self.assertEqual(receipt["state"], result)

        with patch.object(host.time, "sleep"), patch.object(host.sync, "synchronize") as call:
            self.agent.apply(TICKET, REVISION)
            check("ready")
            self.assertEqual(call.call_args.args, ("nfm-test", True))
            self.assertEqual(call.call_args.kwargs["revision"], REVISION)
            for code, result in [("active_tasks_try_later", "active_transfer"),
                                 ("source_not_mapped", "invalid_directory"),
                                 ("settings_changed", "revision_changed"),
                                 ("private failure details", "failed")]:
                call.side_effect = ValueError(code)
                self.agent.apply(TICKET, REVISION)
                check(result)
            call.side_effect = restore
            self.agent.apply(TICKET, REVISION)
            check("restored")

    def test_watch_limit_requires_explicit_host_support_and_fixed_verb(self):
        action = REQUEST.replace(b"restart ", b"watch-limit ")
        self.assertRaises(ValueError, self.agent.handle, peer(line=action))
        host.write_watch_mode("available")
        for verb in (b"watch-limit 65536", b"watch-limit /tmp/input", b"sysctl"):
            self.assertRaises(ValueError, self.agent.handle, peer(line=REQUEST.replace(b"restart", verb)))
        with patch.object(host.threading, "Thread") as thread:
            self.agent.handle(peer(line=action))
            self.assertEqual(thread.call_args.kwargs["args"], (TICKET, REVISION, "watch-limit"))
            self.assertRaises(ValueError, self.agent.handle, peer())
        self.assertEqual(host.watch_mode(), "available")

    def test_quota_is_raise_only_and_rolls_back_only_its_own_write(self):
        path = self.base / "quota"
        self.enable(patch.object(host, "KERNEL_LIMIT", path))
        path.write_text("8192")
        host.write_watch_mode("available")
        change = host.WatchAdjustment()
        change.apply()
        self.assertEqual((host.watch_mode(), host.kernel_limit()), ("enabled", 131072))
        change.rollback()
        self.assertEqual((host.watch_mode(), host.kernel_limit()), ("available", 8192))
        change.apply()
        path.write_text("262144")
        change.rollback()
        self.assertEqual(host.kernel_limit(), 262144)
        change.apply()
        self.assertEqual(host.kernel_limit(), 262144)
        path.write_text("8192")
        host.ensure_watch_limit()
        self.assertEqual(host.kernel_limit(), 131072)

    def test_revision_uses_exact_saved_bytes(self):
        raw = '{"storage_watches": []}'
        db = sqlite3.connect(self.base / "nfm.db")
        db.execute("CREATE TABLE metadata(key, value)")
        db.execute("INSERT INTO metadata VALUES ('web_administration_settings', ?)", (raw,))
        db.commit()
        db.close()
        expected = hashlib.sha256(raw.encode()).hexdigest()
        self.assertEqual(host.sync.read_settings(self.base, revision=expected), json.loads(raw))
        with self.assertRaisesRegex(ValueError, "settings_changed"):
            host.sync.read_settings(self.base, revision="f" * 64)


if __name__ == "__main__":
    unittest.main()
