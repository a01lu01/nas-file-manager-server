#!/usr/bin/env python3
"""Build a static Linux service and a Docker-loadable archive without a daemon."""
import argparse
import datetime
import gzip
import hashlib
import io
import json
import os
import re
from pathlib import Path
import shutil
import struct
import subprocess
import tarfile
import tempfile

ROOT = Path(__file__).resolve().parents[1]
VERSION = "0.3.3"
BUILD_NUMBER = "1"


def command(arguments, cwd=ROOT, env=None):
    return subprocess.check_output(arguments, cwd=cwd, env=env, text=True).strip()


def digest(data):
    return hashlib.sha256(data).hexdigest()


def input_files():
    paths = [ROOT / "go.mod", ROOT / "go.sum"]
    for directory in ["cmd", "internal", "third_party"]:
        paths.extend(path for path in (ROOT / directory).rglob("*")
                     if path.is_file() and not path.name.endswith("_test.go"))
    return {str(path.relative_to(ROOT)): path.read_bytes() for path in sorted(paths)}


def snapshot_digest(files):
    content = "".join(name + "\0" + digest(data) + "\n" for name, data in sorted(files.items()))
    return digest(content.encode())


def source_revision(files, source_hash):
    try:
        output = subprocess.check_output(
            ["git", "ls-tree", "-rz", "HEAD", "--", "cmd", "internal", "third_party", "go.mod", "go.sum"], cwd=ROOT)
        tracked = {}
        for entry in output.split(b"\0"):
            if not entry:
                continue
            metadata, name = entry.split(b"\t", 1)
            name = name.decode()
            if name.endswith("_test.go"):
                continue
            tracked[name] = metadata.split()[2].decode()
        current = {name: hashlib.sha1(b"blob " + str(len(data)).encode() + b"\0" + data).hexdigest()
                   for name, data in files.items()}
        if tracked == current:
            revision = command(["git", "log", "-1", "--format=%H", "--", *sorted(files)])
            epoch = int(command(["git", "show", "-s", "--format=%ct", revision]))
            return revision, epoch
    except (OSError, subprocess.CalledProcessError, ValueError):
        pass
    return "snapshot-" + source_hash[:16], 0


def tar_bytes(entries, epoch):
    result = io.BytesIO()
    with tarfile.open(fileobj=result, mode="w", format=tarfile.PAX_FORMAT) as archive:
        for name, data, mode, uid, gid in entries:
            info = tarfile.TarInfo(name)
            info.mode, info.uid, info.gid, info.mtime = mode, uid, gid, epoch
            if data is None:
                info.type = tarfile.DIRTYPE
                archive.addfile(info)
            else:
                info.size = len(data)
                archive.addfile(info, io.BytesIO(data))
    return result.getvalue()


def json_bytes(value):
    return json.dumps(value, sort_keys=True, separators=(",", ":")).encode()


def licenses(go, source, env):
    text = command([go, "list", "-deps", "-f", "{{with .Module}}{{.Path}}\t{{.Version}}\t{{.Dir}}{{end}}", "./cmd/nfm-server"], cwd=source, env=env)
    contents, modules = {}, []
    for line in sorted(set(text.splitlines())):
        if not line.strip():
            continue
        name, version, directory = line.split("\t", 2)
        if not version:
            continue
        names = []
        for path in sorted(Path(directory).iterdir()):
            if path.is_file() and path.name.upper().startswith(("LICENSE", "COPYING", "NOTICE", "AUTHORS")):
                destination = name.replace("/", "_") + "@" + version + "/" + path.name
                contents[destination] = path.read_bytes()
                names.append(destination)
        # This pinned module ships its Apache-2.0 notices in source headers
        # only. Keep the distinct upstream notices and the full license text
        # from its parent module. Stop on a changed version or unfamiliar header.
        if not names and (name, version) == ("github.com/richardlehane/msoleps", "v1.0.1"):
            headers = set()
            for file in Path(directory).rglob("*.go"):
                if not file.name.endswith("_test.go"):
                    header = file.read_text(encoding="utf-8").split("\n\n", 1)[0]
                    if not header.startswith("// Copyright") or "Apache License, Version 2.0" not in header:
                        raise RuntimeError("Unexpected msoleps notice in " + file.name)
                    headers.add(header)
            license_text = contents["github.com_richardlehane_mscfb@v1.0.4/LICENSE.txt"]
            if headers and b"Version 2.0, January 2004" in license_text:
                destination = name.replace("/", "_") + "@" + version + "/LICENSE.txt"
                contents[destination] = ("\n\n".join(sorted(headers)) + "\n\n").encode() + license_text
                names.append(destination)
        if not names:
            raise RuntimeError("Missing dependency license for " + name)
        modules.append({"module": name, "version": version, "notices": names})
    goroot = Path(command([go, "env", "GOROOT"], cwd=source, env=env))
    contents["Go-LICENSE"] = (goroot / "LICENSE").read_bytes()
    contents["dependencies.json"] = json.dumps(modules, ensure_ascii=False, indent=2).encode() + b"\n"
    return contents


def verify_elf(binary, arch):
    machine = {"amd64": 62, "arm64": 183}[arch]
    if binary[:6] != b"\x7fELF\x02\x01" or struct.unpack_from("<H", binary, 18)[0] != machine:
        raise RuntimeError("Unexpected Linux ELF architecture")
    offset = struct.unpack_from("<Q", binary, 32)[0]
    size, count = struct.unpack_from("<HH", binary, 54)
    for index in range(count):
        if struct.unpack_from("<I", binary, offset + index * size)[0] == 3:
            raise RuntimeError("The service requires a dynamic loader")


def bundle_image_defaults(image_tag):
    """Bind each bundled installation template to the actual built image."""
    templates = {}
    for name in ("compose.yaml", "compose.nas-web.yaml", "compose.ugos.example.yaml", ".env.example"):
        source = (ROOT / name).read_text()
        if name == ".env.example":
            expression = r"^(NFM_IMAGE=)[^\r\n]+"
        else:
            expression = r"^( *image: \$\{NFM_IMAGE:-)[^}\r\n]+(?=\})"
        result, count = re.subn(expression, lambda match: match[1] + image_tag, source, flags=re.MULTILINE)
        if count != 1:
            raise RuntimeError("Unexpected default image template in " + name)
        templates[name] = result.encode()
    return templates


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--arch", choices=["amd64", "arm64"], default="amd64")
    parser.add_argument("--go", default=os.environ.get("GO_BIN", "go"))
    parser.add_argument("--variant", default="build" + BUILD_NUMBER)
    args = parser.parse_args()
    if args.variant and not re.fullmatch(r"[a-z0-9]+(?:-[a-z0-9]+)*", args.variant):
        raise RuntimeError("Invalid artifact variant")
    web_inputs = json.loads((ROOT / "internal/webui/dist/build-sources.json").read_text())["inputs"]
    for name, expected in web_inputs.items():
        if digest((ROOT / "web" / name).read_bytes()) != expected:
            raise RuntimeError("Web assets require rebuilding for " + name)
    vendor = ROOT / "third_party/go-smb2"
    vendor_record = json.loads((vendor / "NFM_SOURCE.json").read_text())
    for name, expected in {**vendor_record["source_files"], **vendor_record["patch_sha256"]}.items():
        if digest((vendor / name).read_bytes()) != expected:
            raise RuntimeError("Vendored SMB source differs from its audited record: " + name)
    files = input_files()
    source_hash = snapshot_digest(files)
    revision, epoch = source_revision(files, source_hash)
    env = {**os.environ, "GOOS": "linux", "GOARCH": args.arch, "GOAMD64": "v1",
           "CGO_ENABLED": "0", "GOTOOLCHAIN": "local", "GOFLAGS": ""}
    go_version = command([args.go, "version"], env=env)
    platform = "linux-" + args.arch
    release_name = VERSION + ("-" + args.variant if args.variant else "")
    destination = ROOT / "output" / "releases" / VERSION
    if args.variant:
        destination = destination / args.variant
    destination = destination / platform
    destination.mkdir(parents=True, exist_ok=True)
    cache = destination / "binary-manifest.json"
    binary_path = destination / "nfm-server"
    cache_key = {"source_sha256": source_hash, "revision": revision,
                 "toolchain": go_version, "target": platform, "cgo": False, "goamd64": "v1"}
    reused = False
    with tempfile.TemporaryDirectory(prefix="nfm-build-") as temporary:
        source = Path(temporary)
        for name, data in files.items():
            target = source / name
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(data)
        command([args.go, "mod", "verify"], cwd=source, env=env)
        if cache.exists() and binary_path.exists():
            record = json.loads(cache.read_text())
            reused = record.get("inputs") == cache_key and record.get("sha256") == digest(binary_path.read_bytes())
        if not reused:
            built = source / "nfm-server"
            flags = (
                "-s -w"
                " -X github.com/a01lu01/nas-file-manager-server/internal/server.BuildRevision=" + revision +
                " -X github.com/a01lu01/nas-file-manager-server/internal/server.BuildNumber=" + BUILD_NUMBER
            )
            subprocess.run([args.go, "build", "-trimpath", "-buildvcs=false", "-ldflags=" + flags,
                            "-o", str(built), "./cmd/nfm-server"], cwd=source, env=env, check=True)
            binary = built.read_bytes()
            verify_elf(binary, args.arch)
            os.replace(built, binary_path)
            cache.write_text(json.dumps({"inputs": cache_key, "sha256": digest(binary)}, indent=2) + "\n")
        binary = binary_path.read_bytes()
        verify_elf(binary, args.arch)
        notices = licenses(args.go, source, env)
    notices["web-THIRD-PARTY-NOTICES.txt"] = (ROOT / "internal/webui/dist/THIRD-PARTY-NOTICES.txt").read_bytes()
    created = datetime.datetime.fromtimestamp(epoch, datetime.timezone.utc).isoformat().replace("+00:00", "Z")
    entries = [("nfm-server", binary, 0o755, 0, 0),
               ("var/lib/nfm/", None, 0o700, 65532, 65532),
               ("etc/nfm/", None, 0o755, 0, 0),
               ("srv/nfm-files/", None, 0o755, 0, 0)]
    for name, data in sorted(notices.items()):
        entries.append(("usr/share/licenses/nfm-server/" + name, data, 0o444, 0, 0))
    layer = tar_bytes(entries, epoch)
    diff_id = digest(layer)
    image = {"created": created, "architecture": args.arch, "os": "linux",
             "config": {"User": "65532:65532", "WorkingDir": "/",
                        "Entrypoint": ["/nfm-server"], "Cmd": ["-config", "/etc/nfm/config.json"],
                        "ExposedPorts": {"8787/tcp": {}},
                        "Healthcheck": {"Test": ["CMD", "/nfm-server", "healthcheck"],
                                        "Interval": 30000000000, "Timeout": 5000000000,
                                        "StartPeriod": 10000000000, "Retries": 3},
                        "Labels": {"org.opencontainers.image.title": "NFM Server",
                                   "org.opencontainers.image.source": "https://github.com/a01lu01/nas-file-manager-server",
                                   "org.opencontainers.image.version": VERSION,
                                   "cc.skyloong.nfm.build": BUILD_NUMBER,
                                   "org.opencontainers.image.revision": revision}},
             "rootfs": {"type": "layers", "diff_ids": ["sha256:" + diff_id]},
             "history": [{"created": created, "created_by": "NFM static service release"}]}
    config_bytes = json_bytes(image)
    config_name = digest(config_bytes) + ".json"
    tag = "nfm-server:" + release_name + "-" + args.arch
    manifest = [{"Config": config_name, "RepoTags": [tag], "Layers": [diff_id + "/layer.tar"]}]
    image_bytes = tar_bytes([(config_name, config_bytes, 0o644, 0, 0),
                             ("manifest.json", json_bytes(manifest), 0o644, 0, 0),
                             (diff_id + "/layer.tar", layer, 0o644, 0, 0)], epoch)
    image_name = "nfm-server-" + release_name + "-" + platform + "-image.tar"
    record = {"version": VERSION, "build": BUILD_NUMBER, "platform": platform, "image_tag": tag, "revision": revision,
              "source_sha256": source_hash, "source_files": {name: digest(data) for name, data in files.items()},
              "toolchain": go_version, "binary_bytes": len(binary), "binary_sha256": digest(binary),
              "image_bytes": len(image_bytes), "image_sha256": digest(image_bytes),
              "container_runtime_validation": "pending", "nas_permission_validation": "pending"}
    bundle_files = {image_name: image_bytes, "artifact.json": json.dumps(record, ensure_ascii=False, indent=2).encode() + b"\n",
                    "compose.api-root.example.yaml": (ROOT / "compose.api-root.example.yaml").read_bytes(),
                    "compose.upload-delegation.example.yaml": (ROOT / "compose.upload-delegation.example.yaml").read_bytes(),
                    "backup_restore.py": (ROOT / "scripts/backup_restore.py").read_bytes(),
                    "backup-and-restore.md": (ROOT / "docs/backup-and-restore.md").read_bytes(),
                    "compact_compose.py": (ROOT / "scripts/compact_compose.py").read_bytes(),
                    "compose-compaction.md": (ROOT / "docs/compose-compaction.md").read_bytes(),
                    "config/config.example.json": (ROOT / "configs/config.example.json").read_bytes(),
                    "config/nas-web.example.json": (ROOT / "configs/nas-web.example.json").read_bytes(),
                    "config/nas-upload-delegation.example.json": (ROOT / "configs/nas-upload-delegation.example.json").read_bytes(),
                    "native-client-and-upload-delegation.md": (ROOT / "docs/native-client-and-upload-delegation.md").read_bytes(),
                    "setup_watch_access.py": (ROOT / "scripts/setup_watch_access.py").read_bytes(),
                    "synology-access.md": (ROOT / "docs/synology-access.md").read_bytes(),
                    "0.3.3-server-handoff.md": (ROOT / "docs/0.3.3-server-handoff.md").read_bytes(),
                    "0.3.2-server-handoff.md": (ROOT / "docs/0.3.2-server-handoff.md").read_bytes(),
                    "0.3.1-server-handoff.md": (ROOT / "docs/0.3.1-server-handoff.md").read_bytes(),
                    "ugos_shares.py": (ROOT / "scripts/ugos_shares.py").read_bytes(),
                    "0.3.0-server-handoff.md": (ROOT / "docs/0.3.0-server-handoff.md").read_bytes(),
                    "0.2.8-smtp.md": (ROOT / "docs/0.2.8-smtp.md").read_bytes(),
                    "config/nas-watch.example.json": (ROOT / "configs/nas-watch.example.json").read_bytes(),
                    "nfm_restart_agent.py": (ROOT / "scripts/nfm_restart_agent.py").read_bytes(),
                    "nfm-server-restart.service": (ROOT / "deploy/nfm-server-restart.service").read_bytes(),
                    "0.2.4-api-center.md": (ROOT / "docs/0.2.4-api-center.md").read_bytes(),
                    "0.2.3-watch-plan.md": (ROOT / "docs/0.2.3-watch-plan.md").read_bytes(),
                    "0.2.2-media.md": (ROOT / "docs/0.2.2-media.md").read_bytes(),
                    "0.2.1-recording-association.md": (ROOT / "docs/0.2.1-recording-association.md").read_bytes(),
                    "storage-watches.md": (ROOT / "docs/storage-watches.md").read_bytes(),
                    "all-in-one.md": (ROOT / "docs/all-in-one.md").read_bytes(),
                    "compose.media-worker.example.yaml": (ROOT / "compose.media-worker.example.yaml").read_bytes(),
                    "deploy/Dockerfile.media-worker-release": (ROOT / "deploy/Dockerfile.media-worker-release").read_bytes(),
                    "deploy/media-worker-managed.json": (ROOT / "deploy/media-worker-managed.json").read_bytes(),
                    "media-center-build6.md": (ROOT / "docs/media-center-build6.md").read_bytes(),
                    "media-worker-node-draft.md": (ROOT / "docs/media-worker-node-draft.md").read_bytes(),
                    "apply_storage_watches.py": (ROOT / "scripts/apply_storage_watches.py").read_bytes(),
                    "file-monitoring.md": (ROOT / "docs/file-monitoring.md").read_bytes(),
                    "video-mapping.md": (ROOT / "docs/video-mapping.md").read_bytes(),
                    "media-verification-api.md": (ROOT / "docs/media-verification-api.md").read_bytes(),
                    "config/file-monitoring.example.json": (ROOT / "configs/file-monitoring.example.json").read_bytes(),
                    "compose.file-monitoring.example.yaml": (ROOT / "compose.file-monitoring.example.yaml").read_bytes(),
                    "upload-events.md": (ROOT / "docs/upload-events.md").read_bytes(),
                    "config/upload-events.example.json": (ROOT / "configs/upload-events.example.json").read_bytes(),
                    "nginx-dsm.nfm-server-dev.conf.example": (ROOT / "deploy/nginx-dsm.nfm-server-dev.conf.example").read_bytes(),
                    "deployment.md": (ROOT / "docs/deployment.md").read_bytes(),
                    "app-next-server-handoff.md": (ROOT / "docs/app-next-server-handoff.md").read_bytes(),
                    "api.md": (ROOT / "docs/api-reference.md").read_bytes(),
                    "oa-integration-0.3.3.md": (ROOT / "docs/oa-integration-0.3.3.md").read_bytes(),
                    "oa-integration-0.3.2.md": (ROOT / "docs/oa-integration-0.3.2.md").read_bytes(),
                    "oa-integration-0.3.1.md": (ROOT / "docs/oa-integration-0.3.1.md").read_bytes(),
                    "oa-integration-0.3.0.md": (ROOT / "docs/oa-integration-0.3.0.md").read_bytes(),
                    "oa-integration-0.2.6.md": (ROOT / "docs/oa-integration-0.2.6.md").read_bytes(),
                    "nas-user-web-preview.md": (ROOT / "docs/nas-user-web-preview.md").read_bytes(),
                    "openapi.json": (ROOT / "internal/server/openapi.json").read_bytes()}
    bundle_files.update(bundle_image_defaults(tag))
    bundle_files.update({"licenses/" + name: data for name, data in notices.items()})
    checksums = "".join(digest(data) + "  " + name + "\n" for name, data in sorted(bundle_files.items()))
    bundle_files["SHA256SUMS"] = checksums.encode()
    distribution = destination / ("nfm-server-" + release_name + "-" + platform + ".tar.gz")
    archive = tar_bytes([(name, data, 0o644, 0, 0) for name, data in sorted(bundle_files.items())], epoch)
    temporary_output = distribution.with_suffix(".tmp")
    with temporary_output.open("wb") as output:
        with gzip.GzipFile(filename="", mode="wb", fileobj=output, mtime=epoch) as compressed:
            compressed.write(archive)
    os.replace(temporary_output, distribution)
    (destination / image_name).write_bytes(image_bytes)
    (destination / "artifact.json").write_text(json.dumps(record, ensure_ascii=False, indent=2) + "\n")
    (destination / (distribution.name + ".sha256")).write_text(digest(distribution.read_bytes()) + "  " + distribution.name + "\n")
    print(json.dumps({"bundle": str(distribution), "image": str(destination / image_name),
                      "binary_reused": reused, "binary_bytes": len(binary), "image_bytes": len(image_bytes),
                      "bundle_bytes": distribution.stat().st_size, "sha256": digest(distribution.read_bytes())}, indent=2))


if __name__ == "__main__":
    main()
