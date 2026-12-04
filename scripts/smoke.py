#!/usr/bin/env python3
"""Exercise the built executable through its normal CLI and HTTP entry points."""
import argparse
import hashlib
import json
from pathlib import Path
import socket
import subprocess
import tempfile
import time
import urllib.request


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("binary", type=Path)
    args = parser.parse_args()
    binary = str(args.binary.resolve())
    credentials = json.loads(subprocess.check_output([binary, "keygen", "smoke"], text=True))
    if hashlib.sha256(credentials["api_key"].encode()).hexdigest() != credentials["key_sha256"]:
        raise RuntimeError("Key generation mismatch")
    opener = urllib.request.build_opener(urllib.request.ProxyHandler({}))
    with tempfile.TemporaryDirectory(prefix="nfm-smoke-") as temporary:
        directory = Path(temporary)
        files = directory / "files"
        files.mkdir()
        (files / "测试.txt").write_text("0123456789")
        with socket.socket() as reserve:
            reserve.bind(("127.0.0.1", 0))
            port = reserve.getsockname()[1]
        config = {"listen_address": "127.0.0.1:" + str(port), "data_directory": str(directory / "state"),
                  "roots": [{"id": "test", "path": str(files), "backend": "delegated_local", "read_only": False}],
                  "principals": [{"id": "smoke", "kind": "application", "enabled": True,
                                  "key_sha256": credentials["key_sha256"],
                                  "grants": [{"root_id": "test", "permissions": ["list", "read", "copy", "delete", "jobs", "upload"]}]}]}
        config_path = directory / "config.json"
        config_path.write_text(json.dumps(config))
        subprocess.run([binary, "-config", str(config_path), "-check-config"], check=True, capture_output=True)
        with (directory / "service.log").open("w+") as log:
            process = subprocess.Popen([binary, "-config", str(config_path)], stdout=log, stderr=log)
            try:
                base = "http://127.0.0.1:" + str(port)
                for attempt in range(100):
                    try:
                        with opener.open(base + "/readyz", timeout=1) as response:
                            if response.status == 200:
                                break
                    except OSError:
                        time.sleep(0.05)
                else:
                    raise RuntimeError("Service did not become ready")
                subprocess.run([binary, "healthcheck", base + "/readyz"], check=True, capture_output=True)

                def request(method, endpoint, data=None, headers=None):
                    body = json.dumps(data).encode() if data is not None else None
                    all_headers = {"Authorization": "Bearer " + credentials["api_key"], **(headers or {})}
                    call = urllib.request.Request(base + endpoint, data=body, method=method, headers=all_headers)
                    with opener.open(call, timeout=10) as response:
                        return json.load(response)

                capabilities = request("GET", "/api/v1/capabilities")
                if capabilities["nas_user_authentication"] is not False:
                    raise RuntimeError("Unexpected identity model")
                listing = request("GET", "/api/v1/files?root=test")
                if listing["items"][0]["name"] != "测试.txt":
                    raise RuntimeError("Unicode listing mismatch")
                source = request("GET", "/api/v1/files/stat?root=test&path=%E6%B5%8B%E8%AF%95.txt")
                job = request("POST", "/api/v1/file-copies", {"root_id": "test", "source_path": "测试.txt",
                              "source_version": source["version"], "target_name": "copy.txt"}, {"Idempotency-Key": "smoke-copy-123"})
                for attempt in range(100):
                    result = request("GET", "/api/v1/jobs/" + job["id"])
                    if result["state"] == "succeeded":
                        break
                    if result["state"] in ["failed", "partial", "needs_verification", "stopped"]:
                        raise RuntimeError("Copy job failed")
                    time.sleep(0.05)
                else:
                    raise RuntimeError("Copy job did not finish")
                if (files / "copy.txt").read_text() != "0123456789":
                    raise RuntimeError("Copied data mismatch")
                print(json.dumps({"status": "passed", "version": capabilities["version"],
                                  "checks": ["keygen", "check-config", "startup", "readiness", "healthcheck", "unicode-listing", "durable-copy"]}))
            finally:
                process.terminate()
                try:
                    process.wait(timeout=10)
                except subprocess.TimeoutExpired:
                    process.kill()
                    process.wait(timeout=5)
            if process.returncode != 0:
                raise RuntimeError("Service did not shut down cleanly")


if __name__ == "__main__":
    main()
