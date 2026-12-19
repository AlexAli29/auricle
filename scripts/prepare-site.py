#!/usr/bin/env python3
"""Assemble same-origin downloads only after checking the complete release."""
import argparse
import gzip
import hashlib
import json
import re
import shutil
import subprocess
import tarfile
import tempfile
import zipfile
from pathlib import Path


ROOT = Path(__file__).resolve().parents[1]


def omarchy_bundles(dest, files):
    """Package the verified Arch builds and the optional plugin separately."""
    def metadata(info):
        info.uid = info.gid = info.mtime = 0
        info.uname = info.gname = ""
        info.mode = 0o755 if info.isdir() or info.name.endswith("/install.sh") else 0o644
        return info

    with tempfile.TemporaryDirectory() as folder:
        plugin = Path(folder) / "io.github.alexali29.auricle"
        subprocess.run([ROOT / "scripts/export-omarchy.sh", plugin], check=True)
        for kind in ["plugin", *files]:
            name = "auricle-omarchy-" + kind
            with (dest / (name + ".tar.gz")).open("wb") as output, \
                    gzip.GzipFile(filename="", fileobj=output, mode="wb", mtime=0) as stream, \
                    tarfile.open(fileobj=stream, mode="w|") as bundle:
                bundle.add(ROOT / "scripts/omarchy.sh", name + "/install.sh", filter=metadata)
                bundle.add(plugin, name + "/" + plugin.name, filter=metadata)
                if kind != "plugin":
                    package = files[kind]["arch"]
                    sums = Path(folder) / "SHA256SUMS"
                    sums.write_text(f"{package['sha256']}  {package['name']}\n")
                    for asset in [sums, dest / package["name"]]:
                        bundle.add(asset, name + "/" + asset.name, filter=metadata)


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
    omarchy_bundles(dest, files)
    # Keep the archive portable across hosts. The package payloads are already compressed.
    archive = dest / "Auricle-all.zip"
    with zipfile.ZipFile(archive, "w") as bundle:
        for _, _, name in packages(version):
            bundle.write(dest / name, name)
        bundle.write(dest / "SHA256SUMS", "SHA256SUMS")
    models = json.loads((ROOT / "internal/airpods/models.json").read_text())
    # Browsers treat local file URLs as separate origins and block external text tracks.
    assets = ROOT / "site/assets"
    captions = {path.relative_to(assets.parent).as_posix(): path.read_text(encoding="utf-8")
                for path in sorted(assets.rglob("demo-*.vtt"))}
    data = json.dumps({"version": version, "files": files, "models": models,
                       "captions": captions, "archiveBytes": archive.stat().st_size}, indent=2)
    (dest / "manifest.js").write_text(f"window.auricleRelease = {data};\n")
    print(f"Auricle {version}: {len(sums)} packages in {dest}")


if __name__ == "__main__":
    parser = argparse.ArgumentParser()
    parser.add_argument("version")
    parser.add_argument("--verify", action="store_true", help="require existing SHA256SUMS")
    args = parser.parse_args()
    assemble(args.version, ROOT / "build/release", ROOT / "site/downloads", args.verify)
