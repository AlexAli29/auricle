#!/usr/bin/env python3
"""Assemble same-origin downloads only after checking the complete release."""
import argparse
import hashlib
import json
import re
import shutil
import zipfile
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]


def packages(version):
    for arch, deb in [("x86_64", "amd64"), ("aarch64", "arm64")]:
        yield arch, "deb", f"auricle_{version}_{deb}.deb"
        yield arch, "rpm", f"auricle-{version}-1.{arch}.rpm"
        yield arch, "arch", f"auricle-{version}-1-{arch}.pkg.tar.zst"
        yield arch, "appimage", f"Auricle-{version}-{arch}.AppImage"


def assemble(version, source, dest, verify):
    if not re.fullmatch(r"[0-9]+\.[0-9]+\.[0-9]+", version):
        raise ValueError("expected a release version (major.minor.patch)")
    files = {}
    sums = []
    for arch, kind, name in packages(version):
        path = source / name
        if not path.is_file() or path.stat().st_size == 0:
            raise ValueError(f"missing or empty release asset: {name}")
        digest = hashlib.sha256(path.read_bytes()).hexdigest()
        files.setdefault(arch, {})[kind] = {"name": name, "bytes": path.stat().st_size,
                                           "sha256": digest}
        sums.append(f"{digest}  {name}\n")
    checksums = "".join(sums)
    if verify and (source / "SHA256SUMS").read_text() != checksums:
        raise ValueError("release does not match SHA256SUMS")
    dest.mkdir(parents=True, exist_ok=True)
    for _, _, name in packages(version):
        shutil.copyfile(source / name, dest / name)
    (dest / "SHA256SUMS").write_text(checksums)
    # Keep the archive portable across hosts. The package payloads are already compressed.
    archive = dest / "Auricle-all.zip"
    with zipfile.ZipFile(archive, "w") as bundle:
        for _, _, name in packages(version):
            bundle.write(dest / name, name)
        bundle.write(dest / "SHA256SUMS", "SHA256SUMS")
    models = json.loads((ROOT / "internal/airpods/models.json").read_text())
    data = json.dumps({"version": version, "files": files, "models": models,
                       "archiveBytes": archive.stat().st_size}, indent=2)
    (dest / "manifest.js").write_text(f"window.auricleRelease = {data};\n")
    print(f"Auricle {version}: {len(sums)} packages in {dest}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("version")
    parser.add_argument("--verify", action="store_true", help="require existing SHA256SUMS")
    args = parser.parse_args()
    assemble(args.version, ROOT / "build/release", ROOT / "site/downloads", args.verify)
