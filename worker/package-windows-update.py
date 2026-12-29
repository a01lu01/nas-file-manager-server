"""Assemble the signed update payload from the same files as the NSIS bundle."""
from pathlib import Path
from sys import argv
from zipfile import ZipFile, ZIP_DEFLATED

dest, worker = map(Path, argv[1:])
root = Path("desktop-worker/src-tauri")
shell = root / "target/release/nfm-media-worker-desktop.exe"
with ZipFile(dest, "x", ZIP_DEFLATED, compresslevel=5) as archive:
    for name in ("nfm-media-worker", "ffmpeg", "ffprobe"):
        archive.write(worker.with_name(worker.name.replace("nfm-media-worker-", name + "-")), name + ".exe")
    archive.write(root / "resources/sidecar-checksums.json", "resources/sidecar-checksums.json")
    archive.write(root.parent / "THIRD_PARTY_LICENSES.md", "_up_/THIRD_PARTY_LICENSES.md")
    archive.write(shell, shell.name)
