"""Export an unprivileged read-only view of the effective Samba share list.

Run on the UGOS host with a newly provisioned NFM metadata directory.
Never export Samba credentials, includes, ACLs, local paths outside shares or
user names. Only the single generated file is refreshed.
"""
import argparse
import os
from pathlib import Path
import re
import subprocess
import tempfile


def index(text):
    shares = {}
    for section in re.split(r"(?m)^\s*(?=\[)", text):
        lines = section.strip().splitlines()
        if not lines or not re.fullmatch(r"\[[^/\[\]\\%]+\]", lines[0]):
            continue
        name = lines[0][1:-1]
        key = name.casefold()
        if key in shares:
            shares[key] = None
            continue
        shares[key] = None
        if (key in {"global", "homes", "home", "ipc$", "printers", "print$", ".", ".."}
                or name.startswith(("@","#")) or name != name.strip()
                or not name.isprintable() or len(name.encode()) > 255):
            continue
        path = None
        enabled = True
        for line in lines[1:]:
            k, sep, v = line.partition("=")
            if not sep:
                continue
            k, v = k.strip().lower(), v.strip()
            if k == "available" and v.lower() not in ("yes", "1", "true"):
                enabled = False
            if k == "path":
                if path is not None:
                    enabled = False
                path = v.strip('"').rstrip("/")
        if enabled and path and re.fullmatch(r"/volume[1-9][0-9]*/"+re.escape(name), path):
            shares[key] = f"[{name}]\npath = {path}\n"
    return "".join(v for v in shares.values() if v)


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--output-dir", type=Path, required=True)
    args = parser.parse_args()
    if not args.output_dir.is_dir() or args.output_dir.is_symlink():
        parser.error("provide a dedicated metadata directory")
    raw = subprocess.run(["testparm", "-s"], check=True, stdout=subprocess.PIPE,
                         stderr=subprocess.DEVNULL, timeout=15).stdout
    result = index(raw.decode("utf-8")).encode()
    if len(result) > 2 << 20:
        parser.error("share index too large")
    with tempfile.NamedTemporaryFile(dir=args.output_dir, delete=False) as out:
        out.write(result)
        out.flush()
        os.fchmod(out.fileno(), 0o444)
    os.replace(out.name, args.output_dir / "ugos-shares.conf")
    print("Exported shares:", result.count(b"\npath = "))


if __name__ == "__main__":
    main()
