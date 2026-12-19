#!/usr/bin/env python3
"""Render the app, GPUI, tray and website from the same hand-drawn vector."""
from pathlib import Path
import subprocess

ROOT = Path(__file__).resolve().parent.parent
NAME = "dev.auricle.Auricle"
SOURCE = ROOT / "data/icons" / f"{NAME}.svg"


def icon(dest: Path, size: int) -> None:
    dest.parent.mkdir(parents=True, exist_ok=True)
    raster = subprocess.check_output(["rsvg-convert", "--width", str(size * 4), SOURCE])
    subprocess.run(["magick", "png:-", "-resize", str(size), "-strip", f"PNG32:{dest}"],
                   input=raster, check=True)


if __name__ == "__main__":
    for width in (48, 64, 128, 256):
        directory = ROOT / f"data/icons/hicolor/{width}x{width}/apps"
        icon(directory / f"{NAME}.png", width)
    icon(ROOT / "site/icon.png", 512)
    icon(ROOT / "internal/tray/icon.png", 128)
