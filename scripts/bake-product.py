#!/usr/bin/env python3
"""Convert Auricle's implicit surfaces into indexed meshes for the live renderer."""
import argparse
from pathlib import Path
import struct
import subprocess
import tempfile

import fast_simplification
import numpy as np
from skimage.measure import marching_cubes

ROOT = Path(__file__).resolve().parent.parent
PROFILES = ("pro3", "pro", "classic", "open3", "open", "max", "smart")
# Sampling pitch, half extents, triangle budget. Keep both sides of the thin canopy.
PARTS = (
    (.22, (33, 38, 13), 12500),
    (.20, (33, 20, 13), 12500),
    (.14, (18, 31, 13), 9300),
    (.15, (27, 30, 13), 46000),
    (.15, (29, 32, 13), 34000),
)


def surface(binary, profile, part):
    step, bounds, count = PARTS[part]
    shape = np.ceil(np.array(bounds) / step).astype(int) * 2
    args = [binary, str(profile % 5), str(part), str(step), *map(str, shape)]
    data = subprocess.check_output([*args, "0"])
    grid = np.frombuffer(data, dtype="=f4").reshape(shape).copy()
    points, faces, _, _ = marching_cubes(grid, 0, allow_degenerate=False)
    if points.min() < 1 or (shape - points.max(axis=0)).min() < 2:
        raise ValueError(f"Clipped field {profile}/{part}")
    points = (points - shape // 2) * step
    points, faces = fast_simplification.simplify(points, faces, target_count=count)
    data = subprocess.check_output([*args, str(len(points))], input=points.astype("=f4").tobytes())
    vertices = np.frombuffer(data, dtype="=f4").reshape(-1, 8)
    if len(points) >= 65536 or abs(vertices[:, :3]).max() >= 64:
        raise ValueError("Mesh exceeds packed coordinate range")
    # 14 bytes/vertex. Position at 1/512 unit, signed normals, AO and material.
    packed = np.empty((len(points), 14), dtype="u1")
    packed[:, :12] = np.rint(vertices[:, :6] *
                              [512, 512, 512, 32767, 32767, 32767]).astype("<i2").view("u1")
    packed[:, 12] = np.rint(vertices[:, 6] * 255)
    packed[:, 13] = vertices[:, 7]
    return (struct.pack("<II", len(points), len(faces)) + packed.tobytes()
            + faces.astype("<u2").tobytes())


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("profiles", nargs="*", help="Subset of " + ", ".join(PROFILES))
    parser.add_argument("--out", type=Path, default=ROOT / "desktop/meshes")
    args = parser.parse_args()
    args.out.mkdir(parents=True, exist_ok=True)
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / "field"
        subprocess.run(["g++", "-std=c++17", "-Wall", "-Wextra", "-O3", "-fopenmp",
                        ROOT / "scripts/render-product.cpp", "-o", binary], check=True)
        for profile in args.profiles or PROFILES:
            data = bytearray(b"AUR1")
            for part in {"max": [3], "smart": [4]}.get(profile, [0, 1, 2]):
                data.extend(surface(binary, PROFILES.index(profile), part))
            (args.out / f"{profile}.mesh").write_bytes(data)
            print(profile, len(data), flush=True)


if __name__ == "__main__":
    main()
