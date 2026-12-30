#!/usr/bin/env python3
"""NFM Server 宿主机一致性备份与校验脚本。

功能边界：
1. 使用 Python 标准库 sqlite3.Connection.backup() 对 nfm.db 执行在线/冷备一致性快照；
2. 同步备份 config.json、deployment.json（如存在）、container-inspect.json（如提供或从 Docker 采集）
   以及 Compose 叠加层清单（compose-layers.json 与非口令叠加层副本）；
3. 生成标准格式 SHA256SUMS 校验清单与 backup-manifest.json；
4. 严格排除 /run/nfm-secrets、secrets/ 等明文口令目录与敏感密钥文件；
5. 提供 --verify 模式，核对全部文件 SHA-256、目录完整性、口令隔离与 SQLite PRAGMA integrity_check。
"""

import argparse
from contextlib import closing
from datetime import datetime, timezone
import hashlib
import json
import os
from pathlib import Path
import re
import shutil
import socket
import sqlite3
import subprocess
import sys


SCRIPT_VERSION = "0.2.7"
MEDIA_OUTPUT_NAME = re.compile(r"[0-9a-f]{32}-[0-9a-f]{32}\.mp4")
DOCKER = "/usr/local/bin/docker"

# 严格禁止进入备份包的目录名与绝对路径前缀（防止明文口令外泄）
EXCLUDED_SECRET_DIR_NAMES = {"secrets", ".secrets", "nfm-secrets"}
EXCLUDED_SECRET_PREFIXES = ("/run/nfm-secrets",)
EXCLUDED_SECRET_SUFFIXES = (".secret", ".key", ".pem", ".p12", ".pfx", ".env")
EXCLUDED_SECRET_NAME_RE = re.compile(
    r"(^|\.|_|-)(secret|secrets|password|passwd|credential|credentials|token|apikey|api_key|private)(\.|_|-|$)",
    re.IGNORECASE,
)
SENSITIVE_ENV_KEY_RE = re.compile(
    r"(PASS|SECRET|TOKEN|KEY|CREDENTIAL|AUTH|COOKIE)",
    re.IGNORECASE,
)

# 备份包内合法的顶层固定文件名（不受通用敏感词正则误伤）
ALLOWED_STANDARD_FILES = {
    "nfm.db",
    "config.json",
    "deployment.json",
    "container-inspect.json",
    "compose-layers.json",
    "backup-manifest.json",
    "SHA256SUMS",
}


def require(condition, reason):
    """校验前置条件，不满足时抛出带机器可读错误码的 ValueError。"""
    if not condition:
        raise ValueError(reason)


def is_secret_dir(path):
    """判断目录路径是否位于明文口令目录（如 /run/nfm-secrets、secrets/）内。"""
    raw = str(path)
    normalized = raw.replace("\\", "/")
    for prefix in EXCLUDED_SECRET_PREFIXES:
        if normalized == prefix or normalized.startswith(prefix + "/"):
            return True

    for part in Path(raw).parts:
        if part.lower() in EXCLUDED_SECRET_DIR_NAMES:
            return True
    return False


def is_secret_path(path):
    """判断路径是否命中明文口令目录或敏感密钥文件规则。"""
    if is_secret_dir(path):
        return True

    name = Path(str(path)).name
    lower_name = name.lower()
    if name in ALLOWED_STANDARD_FILES:
        return False
    if lower_name.startswith(".env") or lower_name.endswith(EXCLUDED_SECRET_SUFFIXES):
        return True
    if EXCLUDED_SECRET_NAME_RE.search(lower_name):
        return True
    return False


def sha256_file(path):
    """流式计算单个文件的 SHA-256 十六进制摘要。"""
    digest = hashlib.sha256()
    with Path(path).open("rb") as handle:
        while True:
            chunk = handle.read(1 << 20)
            if not chunk:
                break
            digest.update(chunk)
    return digest.hexdigest()


def run_docker_inspect(container_name, docker_bin=DOCKER):
    """调用 docker inspect 获取目标容器完整 JSON 描述。"""
    require(
        re.fullmatch(r"[a-zA-Z0-9][a-zA-Z0-9_.-]*", container_name or ""),
        "invalid_container_name",
    )
    result = subprocess.run(
        [docker_bin, "inspect", container_name],
        stdout=subprocess.PIPE,
        stderr=subprocess.PIPE,
        timeout=60,
        text=True,
    )
    require(result.returncode == 0, "docker_inspect_failed")
    parsed = json.loads(result.stdout)
    require(isinstance(parsed, list) and len(parsed) == 1 and isinstance(parsed[0], dict), "invalid_docker_inspect")
    return parsed[0]


def sanitize_container_inspect(data):
    """深拷贝并对容器 inspect 数据中的敏感环境变量值进行脱敏处理。"""
    cloned = json.loads(json.dumps(data))
    config = cloned.get("Config")
    if isinstance(config, dict) and isinstance(config.get("Env"), list):
        sanitized_env = []
        for entry in config["Env"]:
            if isinstance(entry, str) and "=" in entry:
                key, _value = entry.split("=", 1)
                if SENSITIVE_ENV_KEY_RE.search(key):
                    sanitized_env.append(f"{key}=<REDACTED>")
                    continue
            sanitized_env.append(entry)
        config["Env"] = sanitized_env
    return cloned


def discover_from_inspect(container_data):
    """从 docker inspect JSON 中提取数据库、配置文件、部署清单与 Compose 叠加层路径。"""
    mounts = {}
    for mount in container_data.get("Mounts", []) or []:
        if isinstance(mount, dict) and mount.get("Type") == "bind":
            dest = mount.get("Destination")
            src = mount.get("Source")
            if isinstance(dest, str) and isinstance(src, str):
                mounts[dest] = Path(src)

    db_path = None
    if "/var/lib/nfm/nfm.db" in mounts:
        db_path = mounts["/var/lib/nfm/nfm.db"]
    elif "/var/lib/nfm" in mounts:
        db_path = mounts["/var/lib/nfm"] / "nfm.db"

    config_path = None
    if "/etc/nfm/config.json" in mounts:
        config_path = mounts["/etc/nfm/config.json"]
    elif "/etc/nfm" in mounts:
        config_path = mounts["/etc/nfm"] / "config.json"

    labels = (container_data.get("Config") or {}).get("Labels") or {}
    project_dir_raw = labels.get("com.docker.compose.project.working_dir")
    project_dir = Path(project_dir_raw) if isinstance(project_dir_raw, str) and project_dir_raw else None
    project_name = labels.get("com.docker.compose.project") or ""

    compose_files = []
    config_files_raw = labels.get("com.docker.compose.project.config_files") or ""
    if isinstance(config_files_raw, str) and config_files_raw.strip():
        for raw_item in config_files_raw.split(","):
            item = raw_item.strip()
            if item:
                compose_files.append(Path(item))

    deployment_path = None
    candidates = []
    if config_path is not None:
        candidates.append(config_path.parent / "deployment.json")
    if project_dir is not None:
        candidates.append(project_dir / "deployment.json")
    for candidate in candidates:
        if candidate.is_file() and not is_secret_path(candidate):
            deployment_path = candidate
            break

    return {
        "db_path": db_path,
        "config_path": config_path,
        "deployment_path": deployment_path,
        "project_dir": project_dir,
        "project_name": project_name,
        "compose_files": compose_files,
    }


def backup_sqlite_db(src_db, dst_db, *, stopped=False):
    """使用 sqlite3 在线 .backup() 生成一致性数据库快照并立即校验完整性。"""
    src = Path(src_db)
    dst = Path(dst_db)
    require(src.is_file() and not src.is_symlink(), "invalid_source_db")
    require(not is_secret_path(src), "secret_path_excluded")
    if dst.exists():
        dst.unlink()

    wal_path = Path(str(src) + "-wal")
    # 停机冷备且不存在非空 WAL 时启用 immutable=1，避免只读打开时生成新的 sidecar 文件
    immutable = (
        stopped
        and not wal_path.is_symlink()
        and (not wal_path.exists() or wal_path.stat().st_size == 0)
    )
    src_uri = src.resolve().as_uri() + "?mode=ro" + ("&immutable=1" if immutable else "")

    with closing(sqlite3.connect(src_uri, uri=True, timeout=30)) as source_conn:
        with closing(sqlite3.connect(str(dst), timeout=30)) as target_conn:
            source_conn.backup(target_conn)
            target_conn.commit()
            # The copied database must open without untracked WAL sidecars.
            mode = target_conn.execute("PRAGMA journal_mode=DELETE").fetchone()
            require(mode == ("delete",), "backup_journal_mode_failed")

    dst.chmod(0o600)
    verify_sqlite_integrity(dst)


def verify_sqlite_integrity(db_path):
    """对 SQLite 数据库执行只读 PRAGMA integrity_check。"""
    target = Path(db_path)
    require(target.is_file() and not target.is_symlink(), "missing_sqlite_db")
    uri = target.resolve().as_uri() + "?mode=ro&immutable=1"
    try:
        with closing(sqlite3.connect(uri, uri=True, timeout=15)) as conn:
            rows = conn.execute("PRAGMA integrity_check").fetchall()
    except sqlite3.DatabaseError as exc:
        raise ValueError("sqlite_integrity_failed") from exc

    require(len(rows) == 1 and rows[0][0] == "ok", "sqlite_integrity_failed")
    return "ok"


def copy_checked_file(src_path, dst_path):
    """校验非口令普通文件并复制到目标位置，设置 0o600 权限。"""
    src = Path(src_path)
    dst = Path(dst_path)
    require(not is_secret_path(src), "secret_path_excluded")
    require(src.is_file() and not src.is_symlink(), "missing_source_file")
    dst.parent.mkdir(parents=True, exist_ok=True)
    shutil.copy2(src, dst)
    dst.chmod(0o600)


def write_json_file(dst_path, payload):
    """以稳定排序与缩进写入 UTF-8 JSON 文件。"""
    dst = Path(dst_path)
    dst.parent.mkdir(parents=True, exist_ok=True)
    dst.write_text(json.dumps(payload, ensure_ascii=False, indent=2, sort_keys=True) + "\n", encoding="utf-8")
    dst.chmod(0o600)


def build_compose_manifest(compose_files, output_dir, *, project_dir=None, project_name=""):
    """收集 Compose 叠加层清单并复制非口令叠加层文件副本。"""
    layers_dir = Path(output_dir) / "compose-layers"
    entries = []
    skipped_secrets = []

    for index, raw_path in enumerate(compose_files, start=1):
        layer_path = Path(raw_path)
        if is_secret_path(layer_path):
            skipped_secrets.append(str(layer_path))
            raise ValueError("secret_path_excluded")
        require(layer_path.is_file() and not layer_path.is_symlink(), "missing_compose_layer")

        safe_name = re.sub(r"[^A-Za-z0-9._-]", "_", layer_path.name)
        archived_rel = f"compose-layers/{index:02d}-{safe_name}"
        archived_abs = Path(output_dir) / archived_rel
        layers_dir.mkdir(parents=True, exist_ok=True)
        copy_checked_file(layer_path, archived_abs)

        rel_to_project = None
        if project_dir is not None:
            try:
                rel_to_project = str(layer_path.resolve().relative_to(Path(project_dir).resolve()))
            except ValueError:
                rel_to_project = None

        entries.append(
            {
                "order": index,
                "source_path": str(layer_path),
                "project_relative_path": rel_to_project,
                "archived_path": archived_rel,
                "size_bytes": archived_abs.stat().st_size,
                "sha256": sha256_file(archived_abs),
            }
        )

    return {
        "project_name": project_name,
        "project_dir": str(project_dir) if project_dir is not None else None,
        "layer_count": len(entries),
        "layers": entries,
        "skipped_secrets": skipped_secrets,
    }


def collect_relative_files(backup_dir):
    """递归收集备份目录内所有普通文件（排除 SHA256SUMS 自身），拒绝符号链接。"""
    root = Path(backup_dir)
    files = []
    for current_root, dir_names, file_names in os.walk(root, followlinks=False):
        dir_names.sort()
        file_names.sort()
        current_path = Path(current_root)
        for name in dir_names:
            candidate_dir = current_path / name
            require(not candidate_dir.is_symlink(), "symlink_not_allowed")
        for name in file_names:
            candidate = current_path / name
            require(not candidate.is_symlink(), "symlink_not_allowed")
            require(candidate.is_file(), "nonregular_backup_file")
            rel = candidate.relative_to(root).as_posix()
            if rel == "SHA256SUMS":
                continue
            files.append(rel)
    files.sort()
    return files


def write_sha256sums(backup_dir):
    """生成标准 sha256sum 兼容格式的 SHA256SUMS 清单。"""
    root = Path(backup_dir)
    rel_files = collect_relative_files(root)
    lines = [f"{sha256_file(root / rel)}  {rel}" for rel in rel_files]
    sums_path = root / "SHA256SUMS"
    sums_path.write_text("\n".join(lines) + ("\n" if lines else ""), encoding="utf-8")
    sums_path.chmod(0o600)
    return len(lines)


def backup_media_outputs(db_path, source, destination):
    """Copy outputs referenced by the stopped database snapshot."""
    source = Path(source)
    require(source.is_dir() and not source.is_symlink(), "invalid_media_outputs_dir")
    require(not is_secret_dir(source), "secret_path_excluded")
    destination.mkdir(mode=0o700)
    with closing(sqlite3.connect(Path(db_path).resolve().as_uri() + "?mode=ro&immutable=1", uri=True)) as db:
        if not db.execute("SELECT 1 FROM sqlite_master WHERE type='table' AND name='media_outputs'").fetchone():
            return 0
        recorded = db.execute(
            "SELECT task_id,attempt_id,size_bytes,committed_offset,sha256,state FROM media_outputs"
        ).fetchall()

    copied = 0
    for task, attempt, size, offset, digest, state in recorded:
        name = f"{task}-{attempt}.mp4"
        require(MEDIA_OUTPUT_NAME.fullmatch(name), "invalid_media_output_name")
        item = source / name
        if state == "receiving" and offset == 0 and not item.exists():
            continue
        target = destination / name
        copy_checked_file(item, target)
        actual = target.stat().st_size
        require(offset <= actual <= size, "media_output_size_mismatch")
        if state in {"ready", "verified"}:
            require(actual == size and sha256_file(target) == digest, "media_output_checksum_mismatch")
        copied += 1
    return copied


def create_backup(
    output_dir,
    *,
    db_path=None,
    config_path=None,
    deployment_path=None,
    container_name=None,
    container_inspect_path=None,
    compose_files=None,
    project_dir=None,
    project_name="",
    stopped=False,
    media_outputs=None,
    docker_bin=DOCKER,
):
    """执行宿主机一致性备份并产出 SHA256SUMS 清单。"""
    out = Path(output_dir)
    require(not is_secret_dir(out), "secret_path_excluded")
    require(not out.is_symlink() and (not out.exists() or (out.is_dir() and not any(out.iterdir()))),
            "output_dir_not_empty")
    require(media_outputs is None or stopped, "media_outputs_require_stopped")

    inspect_raw = None
    if container_name:
        inspect_raw = run_docker_inspect(container_name, docker_bin=docker_bin)
    elif container_inspect_path:
        inspect_src = Path(container_inspect_path)
        require(not is_secret_path(inspect_src), "secret_path_excluded")
        require(inspect_src.is_file() and not inspect_src.is_symlink(), "missing_container_inspect")
        parsed = json.loads(inspect_src.read_text(encoding="utf-8"))
        if isinstance(parsed, list) and len(parsed) == 1 and isinstance(parsed[0], dict):
            inspect_raw = parsed[0]
        elif isinstance(parsed, dict):
            inspect_raw = parsed
        else:
            raise ValueError("invalid_container_inspect")

    if media_outputs is not None and inspect_raw is not None:
        require(inspect_raw.get("State", {}).get("Running") is False, "media_outputs_require_stopped")
    discovered = discover_from_inspect(inspect_raw) if inspect_raw is not None else {}

    resolved_db = Path(db_path) if db_path else discovered.get("db_path")
    resolved_config = Path(config_path) if config_path else discovered.get("config_path")
    resolved_deployment = Path(deployment_path) if deployment_path else discovered.get("deployment_path")
    resolved_project_dir = Path(project_dir) if project_dir else discovered.get("project_dir")
    resolved_project_name = project_name or discovered.get("project_name") or ""
    resolved_compose = list(compose_files) if compose_files else list(discovered.get("compose_files") or [])

    require(resolved_db is not None, "missing_source_db")
    require(resolved_config is not None, "missing_source_config")
    require(not is_secret_path(resolved_db), "secret_path_excluded")
    require(not is_secret_path(resolved_config), "secret_path_excluded")
    if resolved_deployment is not None:
        require(not is_secret_path(resolved_deployment), "secret_path_excluded")
    for layer in resolved_compose:
        require(not is_secret_path(layer), "secret_path_excluded")

    out.mkdir(parents=True, exist_ok=True)
    out.chmod(0o700)

    # 1. SQLite 在线一致性快照
    backup_sqlite_db(resolved_db, out / "nfm.db", stopped=stopped)
    media_count = backup_media_outputs(out / "nfm.db", media_outputs, out / "media-outputs") if media_outputs is not None else 0

    # 2. 配置文件与部署清单
    copy_checked_file(resolved_config, out / "config.json")
    # 校验 config.json 可解析，避免备份损坏配置却未察觉
    json.loads((out / "config.json").read_text(encoding="utf-8"))

    deployment_included = False
    if resolved_deployment is not None:
        copy_checked_file(resolved_deployment, out / "deployment.json")
        json.loads((out / "deployment.json").read_text(encoding="utf-8"))
        deployment_included = True

    # 3. 容器 inspect（已脱敏敏感环境变量）
    inspect_included = False
    if inspect_raw is not None:
        write_json_file(out / "container-inspect.json", sanitize_container_inspect(inspect_raw))
        inspect_included = True

    # 4. Compose 叠加层清单与副本
    compose_manifest = build_compose_manifest(
        resolved_compose,
        out,
        project_dir=resolved_project_dir,
        project_name=resolved_project_name,
    )
    write_json_file(out / "compose-layers.json", compose_manifest)

    # 5. 备份元数据清单
    manifest = {
        "schema_version": 1,
        "script_version": SCRIPT_VERSION,
        "created_at_utc": datetime.now(timezone.utc).strftime("%Y-%m-%dT%H:%M:%SZ"),
        "hostname": socket.gethostname(),
        "mode": "cold_stopped" if stopped else "hot_online",
        "sqlite_integrity": "ok",
        "items": {
            "nfm.db": {"included": True, "source": str(resolved_db)},
            "config.json": {"included": True, "source": str(resolved_config)},
            "deployment.json": {
                "included": deployment_included,
                "source": str(resolved_deployment) if deployment_included else None,
            },
            "container-inspect.json": {
                "included": inspect_included,
                "container_name": container_name or None,
            },
            "compose-layers.json": {
                "included": True,
                "layer_count": compose_manifest["layer_count"],
            },
            "media-outputs": {"included": media_outputs is not None, "files": media_count},
        },
        "excluded_secret_policy": {
            "excluded_prefixes": list(EXCLUDED_SECRET_PREFIXES),
            "excluded_dir_names": sorted(EXCLUDED_SECRET_DIR_NAMES),
            "excluded_suffixes": list(EXCLUDED_SECRET_SUFFIXES),
        },
    }
    write_json_file(out / "backup-manifest.json", manifest)

    # 6. 生成 SHA256SUMS（覆盖备份包内全部文件）
    checksum_count = write_sha256sums(out)

    return {
        "ok": True,
        "output_dir": str(out),
        "mode": manifest["mode"],
        "checksum_files": checksum_count,
        "compose_layers": compose_manifest["layer_count"],
        "media_output_files": media_count,
        "sqlite_integrity": "ok",
    }


def parse_sha256sums(sums_path):
    """解析 SHA256SUMS 文件并校验路径安全性。"""
    target = Path(sums_path)
    require(target.is_file() and not target.is_symlink(), "missing_sha256sums")
    entries = {}
    for raw_line in target.read_text(encoding="utf-8").splitlines():
        line = raw_line.strip()
        if not line:
            continue
        match = re.fullmatch(r"([0-9a-f]{64})  (.+)", line)
        require(match is not None, "invalid_sha256sums_format")
        digest, rel_path = match.group(1), match.group(2)
        rel = Path(rel_path)
        require(
            not rel.is_absolute()
            and ".." not in rel.parts
            and "\\" not in rel_path
            and rel_path not in entries,
            "invalid_sha256sums_path",
        )
        entries[rel_path] = digest
    require(len(entries) > 0, "empty_sha256sums")
    return entries


def verify_backup(backup_dir):
    """校验备份包：口令隔离、SHA256SUMS 全量核对、JSON 合法性与 SQLite PRAGMA integrity_check。"""
    root = Path(backup_dir)
    require(root.is_dir() and not root.is_symlink(), "missing_backup_dir")

    # 1. 扫描目录结构，严禁存在任何明文口令文件/目录或符号链接
    actual_files = collect_relative_files(root)
    for rel in actual_files:
        if is_secret_path(rel):
            raise ValueError(f"secret_file_detected:{rel}")

    # 2. 解析并核对 SHA256SUMS（缺失、额外文件、哈希不匹配均报错）
    expected = parse_sha256sums(root / "SHA256SUMS")
    expected_set = set(expected.keys())
    actual_set = set(actual_files)

    missing = sorted(expected_set - actual_set)
    if missing:
        raise ValueError(f"missing_file:{missing[0]}")

    unexpected = sorted(actual_set - expected_set)
    if unexpected:
        raise ValueError(f"unexpected_file:{unexpected[0]}")

    for rel, expected_digest in sorted(expected.items()):
        actual_digest = sha256_file(root / rel)
        if actual_digest != expected_digest:
            raise ValueError(f"hash_mismatch:{rel}")

    # 3. 核对必需文件存在且 JSON 可解析
    for required_file in ("nfm.db", "config.json", "compose-layers.json", "backup-manifest.json"):
        require(required_file in expected_set, f"missing_required_item:{required_file}")

    for json_file in ("config.json", "deployment.json", "container-inspect.json", "compose-layers.json", "backup-manifest.json"):
        candidate = root / json_file
        if candidate.exists():
            try:
                json.loads(candidate.read_text(encoding="utf-8"))
            except json.JSONDecodeError as exc:
                raise ValueError(f"invalid_json:{json_file}") from exc

    # 4. 核对 SQLite 数据库完整性
    integrity = verify_sqlite_integrity(root / "nfm.db")

    return {
        "ok": True,
        "backup_dir": str(root),
        "verified_files": len(expected),
        "sqlite_integrity": integrity,
        "secrets_excluded": True,
    }


def restore_backup(backup_dir, output_dir):
    """Stage checked state and configuration in a newly created directory."""
    source, out = Path(backup_dir), Path(output_dir)
    verify_backup(source)
    require(not is_secret_dir(out), "secret_path_excluded")
    require(not out.exists() and not out.is_symlink(), "restore_target_exists")
    expected = parse_sha256sums(source / "SHA256SUMS")
    files = {"nfm.db": "state/nfm.db", "config.json": "config/config.json"}
    if "deployment.json" in expected:
        files["deployment.json"] = "deployment.json"
    output_prefix = "media-outputs/"
    output_names = [name for name in expected if name.startswith(output_prefix)]
    for name in output_names:
        require(MEDIA_OUTPUT_NAME.fullmatch(name[len(output_prefix):]), "invalid_media_output_name")
        files[name] = "state/" + name

    out.mkdir(mode=0o700)
    try:
        (out / "state").mkdir(mode=0o700)
        (out / "config").mkdir(mode=0o700)
        if output_names:
            (out / "state/media-outputs").mkdir(mode=0o700)
        for name, location in files.items():
            target = out / location
            copy_checked_file(source / name, target)
            require(sha256_file(target) == expected[name], "restore_readback_mismatch")
        verify_sqlite_integrity(out / "state/nfm.db")
    except BaseException:
        shutil.rmtree(out)
        raise
    return {"ok": True, "output_dir": str(out), "restored_files": len(files),
            "media_output_files": len(output_names), "verify_media_output_identities": bool(output_names)}


def build_parser():
    """构建命令行参数解析器。"""
    parser = argparse.ArgumentParser(description=__doc__)
    action = parser.add_mutually_exclusive_group()
    action.add_argument(
        "--verify",
        metavar="BACKUP_DIR",
        help="校验已有备份目录的 SHA256SUMS、口令隔离与 SQLite PRAGMA integrity_check",
    )
    action.add_argument("--restore-from", metavar="BACKUP_DIR", help="校验后将状态和配置还原到全新输出目录")
    parser.add_argument("--media-outputs", metavar="DIR", help="停机备份时纳入状态卷的 media-outputs 目录")
    parser.add_argument(
        "--output-dir",
        metavar="DIR",
        help="备份输出目录（必须不存在或为空目录）",
    )
    parser.add_argument(
        "--container",
        help="目标 NFM Server 容器名（自动采集 docker inspect、挂载路径与 Compose 叠加层）",
    )
    parser.add_argument(
        "--container-inspect",
        metavar="FILE",
        help="已导出的 container-inspect.json 路径（不调用 docker 时使用）",
    )
    parser.add_argument("--db", metavar="FILE", help="nfm.db 源路径（可覆盖容器自动发现值）")
    parser.add_argument("--config", metavar="FILE", help="config.json 源路径（可覆盖容器自动发现值）")
    parser.add_argument("--deployment", metavar="FILE", help="deployment.json 源路径（可选）")
    parser.add_argument(
        "--compose-file",
        action="append",
        default=[],
        metavar="FILE",
        help="Compose 叠加层文件路径，可重复传入多个（按顺序记录并归档）",
    )
    parser.add_argument("--project-dir", metavar="DIR", help="Compose 项目根目录（可选）")
    parser.add_argument("--project-name", default="", help="Compose 项目名（可选）")
    parser.add_argument(
        "--stopped",
        action="store_true",
        help="声明容器已停止（无非空 WAL 时启用 immutable 只读打开，避免生成 sidecar 文件）",
    )
    return parser


def main(argv=None):
    os.umask(0o077)
    parser = build_parser()
    args = parser.parse_args(argv)

    try:
        if args.verify:
            result = verify_backup(args.verify)
        elif args.restore_from:
            require(bool(args.output_dir), "missing_output_dir")
            result = restore_backup(args.restore_from, args.output_dir)
        else:
            require(bool(args.output_dir), "missing_output_dir")
            result = create_backup(
                args.output_dir,
                db_path=args.db,
                config_path=args.config,
                deployment_path=args.deployment,
                container_name=args.container,
                container_inspect_path=args.container_inspect,
                compose_files=args.compose_file or None,
                project_dir=args.project_dir,
                project_name=args.project_name,
                stopped=args.stopped,
                media_outputs=args.media_outputs,
            )
    except (ValueError, OSError, KeyError, TypeError, json.JSONDecodeError, sqlite3.Error, subprocess.SubprocessError) as err:
        detail = str(err) if isinstance(err, ValueError) else type(err).__name__
        print(json.dumps({"ok": False, "error": detail}, ensure_ascii=False), file=sys.stderr)
        return 1

    print(json.dumps(result, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
