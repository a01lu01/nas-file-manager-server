"""scripts/backup_restore.py 的单元测试。

覆盖：
1. 正常热备（含 WAL 模式活跃事务）与 --verify 全量校验通过；
2. 停机冷备（--stopped）模式备份与校验；
3. 通过 --container（mock docker inspect）自动发现路径、Compose 叠加层及敏感环境变量脱敏；
4. 文件篡改检出、缺失文件检出与未登记额外文件检出；
5. 损坏 SQLite 数据库检出（即便同步重写 SHA256SUMS，PRAGMA integrity_check 仍能拦截）；
6. 明文口令目录/文件（/run/nfm-secrets、secrets/、*.secret 等）排除与拦截校验。
"""

from contextlib import closing
import hashlib
import json
from pathlib import Path
import sqlite3
import tempfile
import unittest
from unittest.mock import patch

import backup_restore as br


def _origin(scheme, host_port, path=""):
    return f"{scheme}://{host_port}{path}"


class BackupRestoreTest(unittest.TestCase):
    def setUp(self):
        temp = tempfile.TemporaryDirectory()
        self.addCleanup(temp.cleanup)
        self.base = Path(temp.name).resolve()

        self.state_dir = self.base / "state"
        self.config_dir = self.base / "config"
        self.project_dir = self.base / "project"
        for directory in (self.state_dir, self.config_dir, self.project_dir):
            directory.mkdir(parents=True)

        self.db_path = self.state_dir / "nfm.db"
        with closing(sqlite3.connect(self.db_path)) as conn:
            conn.execute("PRAGMA journal_mode=WAL")
            conn.executescript(
                """
                CREATE TABLE metadata (key TEXT PRIMARY KEY, value TEXT);
                INSERT INTO metadata VALUES ('schema_version', '0.2.6');
                INSERT INTO metadata VALUES ('site', 'ds920-prod');
                """
            )
            conn.commit()

        self.config_path = self.config_dir / "config.json"
        self.config_path.write_text(
            json.dumps(
                {
                    "public_url": _origin("https", "nas.example.local:5301", "/nfm-dev"),
                    "trusted_origins": [_origin("http", "192.0.2.10:5302")],
                },
                indent=2,
            ),
            encoding="utf-8",
        )

        self.deployment_path = self.project_dir / "deployment.json"
        self.deployment_path.write_text(
            json.dumps({"version": "0.2.6", "service": "nfm-server"}, indent=2),
            encoding="utf-8",
        )

        self.compose_base = self.project_dir / "compose.base.yaml"
        self.compose_base.write_text("services:\n  nfm-server:\n    image: nfm-server:0.2.6\n", encoding="utf-8")
        self.compose_override = self.project_dir / "compose.override.json"
        self.compose_override.write_text(json.dumps({"services": {"nfm-server": {"user": "1471:100"}}}), encoding="utf-8")

    def test_cold_backup_restores_verified_media_and_instance_state(self):
        source = self.state_dir / "media-outputs"
        source.mkdir()
        task, attempt = "a" * 32, "b" * 32
        clip = b"private test output"
        filename = f"{task}-{attempt}.mp4"
        (source / filename).write_bytes(clip)
        (source / "leftover.mp4").write_bytes(b"unreferenced")
        with closing(sqlite3.connect(self.db_path)) as db:
            db.execute("CREATE TABLE media_outputs (task_id, attempt_id, size_bytes, committed_offset, sha256, state)")
            db.execute("INSERT INTO media_outputs VALUES (?, ?, ?, ?, ?, 'verified')",
                       (task, attempt, len(clip), len(clip), hashlib.sha256(clip).hexdigest()))
            db.execute("INSERT INTO metadata VALUES ('instance_id', 'fixture-instance')")
            db.execute("INSERT INTO metadata VALUES ('video_share_key', 'fixture-share-signing-key')")
            db.commit()
        bundle = self.base / "backup"
        with self.assertRaisesRegex(ValueError, "media_outputs_require_stopped"):
            br.create_backup(bundle, db_path=self.db_path, config_path=self.config_path, media_outputs=source)
        backup = br.create_backup(bundle, db_path=self.db_path, config_path=self.config_path,
                                  stopped=True, media_outputs=source)
        self.assertEqual(backup["media_output_files"], 1)
        br.verify_backup(bundle)
        staged = self.base / "new-nas"
        receipt = br.restore_backup(bundle, staged)
        self.assertTrue(receipt["verify_media_output_identities"])
        with closing(sqlite3.connect(staged / "state/nfm.db")) as db:
            self.assertEqual(dict(db.execute("SELECT key,value FROM metadata"))["instance_id"], "fixture-instance")
            self.assertEqual(dict(db.execute("SELECT key,value FROM metadata"))["video_share_key"], "fixture-share-signing-key")
        self.assertEqual((staged / "state/media-outputs" / filename).read_bytes(), clip)
        self.assertFalse((staged / "state/media-outputs/leftover.mp4").exists())
        with self.assertRaisesRegex(ValueError, "restore_target_exists"):
            br.restore_backup(bundle, staged)
        (bundle / "media-outputs" / filename).write_bytes(b"changed output")
        rejected = self.base / "reject"
        with self.assertRaisesRegex(ValueError, "hash_mismatch"):
            br.restore_backup(bundle, rejected)
        self.assertFalse(rejected.exists())

    def test_online_wal_backup_and_verify_succeeds(self):
        # 模拟 WAL 模式下尚未自动 checkpoint 的并发写入事务
        writer = sqlite3.connect(self.db_path)
        self.addCleanup(writer.close)
        writer.execute("PRAGMA journal_mode=WAL")
        writer.execute("INSERT INTO metadata VALUES ('live_tx', 'committed-in-wal')")
        writer.commit()

        out_dir = self.base / "backup-hot"
        summary = br.create_backup(
            out_dir,
            db_path=self.db_path,
            config_path=self.config_path,
            deployment_path=self.deployment_path,
            compose_files=[self.compose_base, self.compose_override],
            project_dir=self.project_dir,
            project_name="nfm-prod",
        )
        self.assertTrue(summary["ok"])
        self.assertEqual(summary["mode"], "hot_online")
        self.assertEqual(summary["compose_layers"], 2)

        # 验证备份出的 nfm.db 包含 WAL 中已提交的记录
        with closing(sqlite3.connect(out_dir / "nfm.db")) as backed:
            row = backed.execute("SELECT value FROM metadata WHERE key='live_tx'").fetchone()
            self.assertEqual(row, ("committed-in-wal",))

        # 验证 SHA256SUMS 与 --verify 全部通过
        self.assertTrue((out_dir / "SHA256SUMS").is_file())
        verified = br.verify_backup(out_dir)
        self.assertTrue(verified["ok"])
        self.assertEqual(verified["sqlite_integrity"], "ok")
        self.assertTrue(verified["secrets_excluded"])

    def test_cold_stopped_backup_and_verify_succeeds(self):
        # 先将 WAL 刷盘并切回 DELETE 模式，模拟干净停机
        with closing(sqlite3.connect(self.db_path)) as conn:
            conn.execute("PRAGMA wal_checkpoint(TRUNCATE)")
            conn.execute("PRAGMA journal_mode=DELETE")

        out_dir = self.base / "backup-cold"
        summary = br.create_backup(
            out_dir,
            db_path=self.db_path,
            config_path=self.config_path,
            compose_files=[self.compose_base],
            stopped=True,
        )
        self.assertEqual(summary["mode"], "cold_stopped")
        verified = br.verify_backup(out_dir)
        self.assertTrue(verified["ok"])

    def test_discover_from_container_inspect_and_redact_env(self):
        fake_inspect = {
            "Id": "abc123",
            "Name": "/nfm-server",
            "Config": {
                "Image": "nfm-server:0.2.6",
                "Env": [
                    "TZ=Asia/Shanghai",
                    "NFM_SESSION_SECRET=super-secret-value",
                    "DSM_ADMIN_PASSWORD=plain-password",
                ],
                "Labels": {
                    "com.docker.compose.project": "nfm-prod",
                    "com.docker.compose.project.working_dir": str(self.project_dir),
                    "com.docker.compose.project.config_files": f"{self.compose_base},{self.compose_override}",
                },
            },
            "Mounts": [
                {"Type": "bind", "Source": str(self.state_dir), "Destination": "/var/lib/nfm", "RW": True},
                {"Type": "bind", "Source": str(self.config_dir), "Destination": "/etc/nfm", "RW": False},
                {"Type": "bind", "Source": "/volume1/nfm-secrets", "Destination": "/run/nfm-secrets", "RW": False},
            ],
        }

        out_dir = self.base / "backup-from-container"
        with patch.object(br, "run_docker_inspect", return_value=fake_inspect):
            summary = br.create_backup(out_dir, container_name="nfm-server")
        self.assertTrue(summary["ok"])
        self.assertEqual(summary["compose_layers"], 2)

        saved_inspect = json.loads((out_dir / "container-inspect.json").read_text(encoding="utf-8"))
        env_list = saved_inspect["Config"]["Env"]
        self.assertIn("TZ=Asia/Shanghai", env_list)
        self.assertIn("NFM_SESSION_SECRET=<REDACTED>", env_list)
        self.assertIn("DSM_ADMIN_PASSWORD=<REDACTED>", env_list)
        self.assertNotIn("super-secret-value", json.dumps(saved_inspect))
        self.assertNotIn("plain-password", json.dumps(saved_inspect))

        verified = br.verify_backup(out_dir)
        self.assertTrue(verified["ok"])

    def test_verify_detects_tampered_missing_and_unexpected_files(self):
        out_dir = self.base / "backup-tamper"
        br.create_backup(
            out_dir,
            db_path=self.db_path,
            config_path=self.config_path,
            compose_files=[self.compose_base],
        )

        # 1. 篡改文件内容
        cfg = out_dir / "config.json"
        original_cfg = cfg.read_text(encoding="utf-8")
        cfg.write_text(original_cfg + "\n ", encoding="utf-8")
        with self.assertRaisesRegex(ValueError, r"^hash_mismatch:config\.json$"):
            br.verify_backup(out_dir)
        cfg.write_text(original_cfg, encoding="utf-8")

        # 2. 塞入未登记额外文件
        extra = out_dir / "stray.txt"
        extra.write_text("unexpected", encoding="utf-8")
        with self.assertRaisesRegex(ValueError, r"^unexpected_file:stray\.txt$"):
            br.verify_backup(out_dir)
        extra.unlink()

        # 3. 删除已登记文件
        manifest = out_dir / "backup-manifest.json"
        manifest_backup = manifest.read_text(encoding="utf-8")
        manifest.unlink()
        with self.assertRaisesRegex(ValueError, r"^missing_file:backup-manifest\.json$"):
            br.verify_backup(out_dir)
        manifest.write_text(manifest_backup, encoding="utf-8")

        self.assertTrue(br.verify_backup(out_dir)["ok"])

    def test_verify_detects_corrupted_sqlite_even_when_checksum_updated(self):
        out_dir = self.base / "backup-corrupt-db"
        br.create_backup(
            out_dir,
            db_path=self.db_path,
            config_path=self.config_path,
            compose_files=[self.compose_base],
        )

        # 破坏备份包中的 nfm.db 并重新生成 SHA256SUMS，验证 PRAGMA integrity_check 仍能拦截
        (out_dir / "nfm.db").write_bytes(b"not-a-valid-sqlite-database-file" * 64)
        br.write_sha256sums(out_dir)

        with self.assertRaisesRegex(ValueError, r"^sqlite_integrity_failed$"):
            br.verify_backup(out_dir)

    def test_secret_paths_are_rejected_during_backup_and_verify(self):
        secrets_dir = self.project_dir / "secrets"
        secrets_dir.mkdir()
        secret_file = secrets_dir / "dsm-admin.txt"
        secret_file.write_text("top-secret-password", encoding="utf-8")

        self.assertTrue(br.is_secret_path("/run/nfm-secrets/dsm_admin_password"))
        self.assertTrue(br.is_secret_path(secret_file))
        self.assertTrue(br.is_secret_path(self.project_dir / "app.secret"))
        self.assertFalse(br.is_secret_path(self.config_path))
        self.assertFalse(br.is_secret_path(self.compose_base))

        # 1. 备份阶段拦截 secrets/ 下的源文件及位于 secrets/ 内的输出目录
        out_rejected = self.base / "backup-secret-rejected"
        with self.assertRaisesRegex(ValueError, r"^secret_path_excluded$"):
            br.create_backup(
                out_rejected,
                db_path=self.db_path,
                config_path=self.config_path,
                compose_files=[self.compose_base, secret_file],
            )
        with self.assertRaisesRegex(ValueError, r"^secret_path_excluded$"):
            br.create_backup(
                secrets_dir / "backup-out",
                db_path=self.db_path,
                config_path=self.config_path,
                compose_files=[self.compose_base],
            )

        # 2. 校验阶段拦截备份目录中被误放的口令目录或口令文件（普通含 secret 字样目录名不应误拦截）
        out_valid = self.base / "backup-verify-secret"
        br.create_backup(
            out_valid,
            db_path=self.db_path,
            config_path=self.config_path,
            compose_files=[self.compose_base],
        )
        leaked_dir = out_valid / "secrets"
        leaked_dir.mkdir()
        (leaked_dir / "dsm_password").write_text("leaked", encoding="utf-8")
        br.write_sha256sums(out_valid)

        with self.assertRaisesRegex(ValueError, r"^secret_file_detected:secrets/dsm_password$"):
            br.verify_backup(out_valid)


if __name__ == "__main__":
    unittest.main()
