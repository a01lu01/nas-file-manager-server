"""Check the offline, opt-in Worker overlay without a daemon or NAS access."""
import json
import os
from pathlib import Path
import shutil
import subprocess
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[1]
COMPOSE = os.environ.get("NFM_COMPOSE_BIN")
OVERLAY = "compose.media-worker.example.yaml"
BASES = ("compose.yaml", "compose.nas-web.yaml", "compose.ugos.example.yaml")


@unittest.skipUnless(COMPOSE, "requires standalone Docker Compose for offline config checks")
class WorkerOverlayTest(unittest.TestCase):
    def setUp(self):
        directory = tempfile.TemporaryDirectory(prefix="nfm-worker-kit-")
        self.addCleanup(directory.cleanup)
        self.path = Path(directory.name).resolve()
        # No source tree, .env or local credentials in the offline fixture.
        for name in (*BASES, OVERLAY, "deploy/media-worker-managed.json"):
            target = self.path / name
            target.parent.mkdir(exist_ok=True)
            shutil.copyfile(ROOT / name, target)
        self.env = {
            "PATH": os.environ["PATH"], "HOME": str(self.path),
            "NFM_UID": "10244", "NFM_GID": "100", "NFM_FILES_DIR": "/test/files",
            "NFM_UGOS_INDEX": "/test/index",
        }
        self.worker = {
            "NFM_WORKER_HTTPS_URL": "https://nas.example.test/nfm/",
            "NFM_WORKER_HDD": "/test/local-worker",
            "NFM_WORKER_KEY_FILE": "/test/private/node.key",
        }

    def model(self, base, env=None, *, enable=False, missing=None):
        args = [COMPOSE, "-p", "nfm-offline", "-f", base]
        if env is not None:
            args.extend(["-f", OVERLAY])
        if enable:
            args.extend(["--profile", "media-worker"])
        proc = subprocess.run([*args, "config", "--format", "json"], cwd=self.path,
                              env={**self.env, **(env or {})}, text=True,
                              capture_output=True, timeout=20)
        if missing:
            self.assertNotEqual(proc.returncode, 0)
            self.assertIn(missing, proc.stderr)
            return
        self.assertEqual(proc.returncode, 0, proc.stderr)
        return json.loads(proc.stdout)["services"]

    def test_all_server_profiles_keep_their_original_mounts_and_limits(self):
        for base in BASES:
            with self.subTest(base=base):
                alone = self.model(base)
                self.assertEqual(list(alone), ["nfm-server"])
                self.assertEqual(alone, self.model(base, self.worker))
                together = self.model(base, self.worker, enable=True)
                self.assertEqual(set(together), {"nfm-server", "nfm-media-worker"})
                self.assertEqual(together["nfm-server"], alone["nfm-server"])
                node = together["nfm-media-worker"]
                self.assertNotIn("build", node)
                self.assertEqual(node["image"], "nfm-media-worker:local")
                self.assertEqual(node["pull_policy"], "never")
                self.assertFalse(node.get("privileged"))
                self.assertTrue(node["read_only"])
                self.assertEqual(node["cap_drop"], ["ALL"])
                self.assertFalse(node.get("ports"))
                self.assertEqual(node["user"], "10001:10001")
                self.assertEqual(float(node["cpus"]), 2)
                self.assertEqual(int(node["mem_limit"]), 2 * 1024**3)
                mounts = {item["target"]: item for item in node["volumes"]}
                self.assertEqual(set(mounts), {"/work", "/run/secrets/nfm-node", "/etc/nfm-media/config.json"})
                for target, source in [
                    ("/work", self.worker["NFM_WORKER_HDD"]),
                    ("/run/secrets/nfm-node", self.worker["NFM_WORKER_KEY_FILE"]),
                    ("/etc/nfm-media/config.json", str(self.path / "deploy/media-worker-managed.json")),
                ]:
                    self.assertEqual(mounts[target]["source"], source)
                    self.assertEqual(mounts[target].get("read_only", False), target != "/work")
                    self.assertFalse(mounts[target].get("bind", {}).get("create_host_path"))
                self.assertEqual(node["environment"]["NFM_API_KEY_FILE"], "/run/secrets/nfm-node")
                self.assertNotIn("NFM_API_KEY", node["environment"])

    def test_operator_can_pin_worker_independently_and_lower_limits(self):
        options = dict(self.worker, NFM_WORKER_IMAGE="nfm-media-worker:tested-release",
                       NFM_WORKER_UID="10344", NFM_WORKER_GID="200",
                       NFM_WORKER_CPUS="1.5", NFM_WORKER_MEMORY="1g")
        node = self.model(BASES[0], options, enable=True)["nfm-media-worker"]
        self.assertEqual(node["image"], options["NFM_WORKER_IMAGE"])
        self.assertEqual(node["user"], "10344:200")
        self.assertEqual(float(node["cpus"]), 1.5)
        self.assertEqual(int(node["mem_limit"]), 1024**3)

    def test_worker_requires_explicit_url_and_paths(self):
        for key in self.worker:
            with self.subTest(key=key):
                self.model(BASES[0], {**self.worker, key: ""}, enable=True, missing=key)
