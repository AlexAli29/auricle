#!/usr/bin/env python3
"""Export matched GPUI views for the fallback GTK client and landing page."""
from pathlib import Path
import subprocess
import tempfile

ROOT = Path(__file__).resolve().parent.parent
# A keyed pair never borrows the other channel's markings or microphone.
MODELS = {"classic": "airpods-2", "open3": "airpods-3", "open": "airpods-5",
          "pro1": "pro-1", "pro": "pro-2", "pro3": "pro-3", "max": "max-2"}


def picture(source, region, size, dest):
    subprocess.run(["magick", source, "-crop", region, "+repage",
                    "-channel", "A", "-level", "45%,71%", "+channel",
                    "-trim", "+repage", "-resize", size, "-strip", "-quality", "97", dest],
                   check=True)


def main():
    subprocess.run(["cargo", "build", "--locked", "--release", "--example", "product",
                    "--manifest-path", ROOT / "desktop/Cargo.toml"], check=True)
    with tempfile.TemporaryDirectory() as work:
        for art, model in MODELS.items():
            dest = ROOT / "ui/auricle_ui/products" / art
            dest.mkdir(exist_ok=True, parents=True)
            web = ROOT / "site/assets/models"
            binary = ROOT / "desktop/target/release/examples/product"
            subprocess.run([binary, work, model, "2200", "0"], check=True)
            png = Path(work) / (model + "-000.png")
            if art == "max":
                picture(png, "2200x1320+0+0", "x340", dest / "device.png")
                picture(png, "2200x1320+0+0", "x1024", web / "max.webp")
                continue
            for x, side in [(0, "left"), (1100, "right")]:
                region = f"1100x1320+{x}+0"
                picture(png, region, "x275", dest / f"bud-{side}.png")
                if art != "pro1":
                    picture(png, region, "x840", web / f"{art}-{side}.webp")
            subprocess.run([binary, work, model, "1200", "stills"], check=True)
            for state in ["open", "closed", "left", "right"]:
                src = Path(work) / f"{model}-{state}.png"
                picture(src, "1200x720+0+0", "x320", dest / f"case-{state}.png")


if __name__ == "__main__":
    main()
