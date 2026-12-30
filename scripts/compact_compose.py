#!/usr/bin/env python3
"""Preview a semantically equivalent NFM Compose stack in a new directory."""

import argparse
from copy import deepcopy
import json
import os
from pathlib import Path
import subprocess
import sys
from tempfile import TemporaryDirectory

from apply_storage_watches import LAYER, PREFIX, SERVICE, override
from backup_restore import SENSITIVE_ENV_KEY_RE, require, write_json_file


LAYER_NAMES = ("compose.base.json", "compose.host.json", "compose.mounts.json")
HOST_FIELDS = ("image", "user", "group_add", "container_name", "ports", "environment", "env_file")


def compose_model(command, project_dir, project_name, layers):
    arguments = [*command, "--project-directory", str(project_dir)]
    if project_name:
        arguments.extend(["-p", project_name])
    for layer in layers:
        arguments.extend(["-f", str(layer)])
    result = subprocess.run(
        [*arguments, "config", "--no-env-resolution", "--format", "json"],
        capture_output=True, text=True, timeout=60,
    )
    require(result.returncode == 0, "compose_resolution_failed")
    model = json.loads(result.stdout)
    require(isinstance(model.get("services", {}).get(SERVICE), dict), "nfm_service_missing")
    return model


def service_layer(fields):
    return {"services": {SERVICE: fields}}


def compact_layers(model):
    base = deepcopy(model)
    service = base["services"][SERVICE]
    for app in base["services"].values():
        for key, value in (app.get("environment") or {}).items():
            require(not value or not SENSITIVE_ENV_KEY_RE.search(key) or
                    key.endswith("_FILE") and isinstance(value, str) and value.startswith("/"),
                    "inline_credentials_require_env_file_or_secret_mount")
    host = {key: service.pop(key) for key in HOST_FIELDS if key in service}
    mounts = []
    watches = {}
    for mount in service.pop("volumes", []):
        target = mount.get("target", "")
        if target.startswith(PREFIX):
            require(mount.get("type") == "bind" and Path(mount.get("source", "")).is_absolute(),
                    "invalid_watch_mount")
            # Compose's serialized model already escapes dollars for reuse.
            # The restart helper takes the literal host path and escapes it.
            watches[target] = (mount["source"].replace("$$", "$"), not mount.get("read_only", False))
        else:
            mounts.append(mount)
    layers = dict(zip(LAYER_NAMES, (base, service_layer(host), service_layer({"volumes": mounts}))))
    if watches:
        layers[LAYER] = override(watches)
    return layers


def equivalent(before, after):
    def normalized(model):
        result = deepcopy(model)
        for service in result["services"].values():
            if "volumes" in service:
                service["volumes"].sort(key=lambda mount: mount["target"])
        return result
    return normalized(before) == normalized(after)


def preview(command, project_dir, project_name, inputs, target):
    require(inputs and all(path.is_file() for path in inputs), "missing_compose_layer")
    require(not target.exists() and not target.is_symlink(), "output_dir_exists")
    before = compose_model(command, project_dir, project_name, inputs)
    layers = compact_layers(before)
    with TemporaryDirectory(prefix="nfm-compact-", dir=target.parent) as staging:
        temporary = Path(staging)
        for name, model in layers.items():
            write_json_file(temporary / name, model)
        candidate = [temporary / name for name in layers]
        after = compose_model(command, project_dir, project_name, candidate)
        require(equivalent(before, after), "compact_model_differs")
        target.mkdir(mode=0o700)
        for item in candidate:
            item.replace(target / item.name)
    return {"ok": True, "equivalent": True, "input_layers": len(inputs),
            "layers": [str(target / name) for name in layers]}


def main():
    os.umask(0o077)
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--project-dir", required=True, type=Path)
    parser.add_argument("--project-name")
    parser.add_argument("--compose-file", required=True, action="append", type=Path)
    parser.add_argument("--output-dir", required=True, type=Path)
    parser.add_argument("--docker", default="docker")
    parser.add_argument("--compose-bin", help="Optional standalone Compose executable")
    args = parser.parse_args()
    try:
        command = [args.compose_bin] if args.compose_bin else [args.docker, "compose"]
        result = preview(command, args.project_dir.resolve(), args.project_name,
                         [path.resolve() for path in args.compose_file], args.output_dir)
    except (OSError, ValueError, TypeError, AttributeError, subprocess.SubprocessError) as exc:
        print(json.dumps({"ok": False, "error": str(exc) if isinstance(exc, ValueError) else type(exc).__name__}), file=sys.stderr)
        return 1
    print(json.dumps(result, ensure_ascii=False, indent=2))
    return 0


if __name__ == "__main__":
    sys.exit(main())
