#!/usr/bin/env python3
"""Exercise only a private, headless Sway display and the embedded simulator."""

import argparse
import contextlib
import json
import os
from pathlib import Path
import subprocess
import tempfile
import time


ROOT = Path(__file__).resolve().parent.parent
BIN = ROOT / "desktop/target/simulation/auricle-desktop"
OUT = ROOT / "build/visual"


def run(*args):
    return subprocess.check_output(args, timeout=12)


def sway(command):
    replies = json.loads(run("swaymsg", "-r", command))
    if not all(r["success"] for r in replies):
        raise RuntimeError(replies)


@contextlib.contextmanager
def session():
    with tempfile.TemporaryDirectory(prefix="auricle-wl-") as name:
        base = Path(name)
        os.environ.update(XDG_RUNTIME_DIR=name, XDG_DATA_HOME=str(base / "data"),
                          XDG_CONFIG_HOME=str(base / "config"),
                          WLR_BACKENDS="headless", WLR_RENDERER="gles2",
                          WLR_LIBINPUT_NO_DEVICES="1")
        for key in ("SWAYSOCK", "I3SOCK", "DISPLAY", "WAYLAND_DISPLAY"):
            os.environ.pop(key, None)
        conf = base / "sway.conf"
        conf.write_text("xwayland disable\ndefault_border none\n"
                        "output * mode 620x850\n"
                        'no_focus [app_id="^dev.auricle.Hud$"]\n')
        compositor = subprocess.Popen(["sway", "-c", conf])
        try:
            for _ in range(150):
                sockets = list(base.glob("sway-ipc*.sock"))
                displays = [p for p in base.glob("wayland-*") if p.is_socket()]
                if compositor.poll() is not None:
                    raise RuntimeError("Sway failed to start")
                if displays and sockets:
                    break
                time.sleep(.04)
            else:
                raise TimeoutError("private display")
            os.environ.update(SWAYSOCK=str(sockets[0]), WAYLAND_DISPLAY=displays[0].name)
            outputs = json.loads(run("swaymsg", "-t", "get_outputs", "-r"))
            if [output["name"] for output in outputs] != ["HEADLESS-1"]:
                raise RuntimeError("refusing to capture a non-test desktop")
            yield base
        finally:
            compositor.terminate()
            compositor.wait(timeout=8)


@contextlib.contextmanager
def app(name, *args):
    with (OUT / (name + ".log")).open("w") as log:
        proc = subprocess.Popen([BIN, "--bench", "--sim", *args], stderr=log)
        try:
            yield proc
            if "--hud" not in args:
                sway(f"[pid={proc.pid}] kill")
            if proc.wait(timeout=7):
                raise RuntimeError(f"{name} failed, see {log.name}")
        finally:
            if proc.poll() is None:
                proc.terminate()
                proc.wait(timeout=5)


def shot(name, baseline, product=False):
    path = OUT / (name + ".png")
    run("grim", str(path))
    if path.stat().st_size < 6000:
        raise AssertionError(f"{name}: unexpectedly empty screenshot")
    if product:
        # A dark stage with no loaded model has no white area in the hero.
        bright = float(run("magick", path, "-gravity", "center", "-crop", "42%x16%+0-64",
                           "-colorspace", "Gray", "-threshold", "74%",
                           "-format", "%[fx:mean]", "info:"))
        if bright < .04:
            raise AssertionError(f"{name}: missing product renderer")
    if baseline and name not in ("heart", "hud"):
        ref = baseline / path.name
        if ref.resolve() == path.resolve():
            raise ValueError("baseline must be separate")
        error = float(run("magick", ref, path, "-compose", "difference", "-composite",
                          "-format", "%[fx:mean]", "info:"))
        if error > .008:
            raise AssertionError(f"{name}: mean absolute pixel delta {error:.4f}")
        if name == "pods":
            # A missing 22 px glyph can pass a whole-window comparison.
            for i in range(7):
                region = f"24x24+{58 + 80 * i}+65"
                delta = float(run("magick", ref, path, "-crop", region, "+repage",
                                  "-compose", "difference", "-composite",
                                  "-format", "%[fx:mean]", "info:"))
                if delta > .025:
                    raise AssertionError(f"tab {i + 1}: icon pixel delta {delta:.4f}")


def select_tab(key):
    # Each wtype process attaches a fresh keyboard. Allow Sway to advertise
    # the device to the client before dispatching the first modifier.
    run("wtype", "-s", "150", "-M", "ctrl", "-s", "40", "-k", key, "-m", "ctrl")


def model_gallery(baseline):
    # Keep a fixed order independent of catalogue order. Compare the product
    # in each cell so a reversed cup cannot hide in a whole-window average.
    ids = ("airpods-2", "airpods-3", "airpods-4-anc", "pro-2-usbc", "pro-3", "max-2")
    path = OUT / "models.png"
    run("magick", "montage", *(OUT / f"{key}.png" for key in ids),
        "-crop", "466x340+77+120", "-tile", "3x2", "-geometry", "+2+2",
        "-background", "#141824", path)
    if baseline:
        ref = baseline / path.name
        for i, key in enumerate(ids):
            crop = f"410x246+{30 + 470 * (i % 3)}+{84 + 344 * (i // 3)}"
            delta = float(run("magick", ref, path, "-crop", crop, "+repage",
                              "-compose", "difference", "-composite",
                              "-format", "%[fx:mean]", "info:"))
            if delta > .008:
                raise AssertionError(f"{key}: product pixel delta {delta:.4f}")


def record(name, seconds):
    path = OUT / (name + ".mp4")
    def grab():
        header, dimensions, limit, pixels = run("grim", "-t", "ppm", "-").split(b"\n", 3)
        w, h = map(int, dimensions.split())
        if header != b"P6" or limit != b"255" or len(pixels) != 3 * w * h:
            raise ValueError("invalid RGB capture")
        return f"{w}x{h}", pixels

    size, frame = grab()
    with subprocess.Popen(["ffmpeg", "-v", "error", "-xerror", "-y", "-f", "rawvideo",
                           "-video_size", size, "-pixel_format", "rgb24", "-framerate", "30",
                           "-i", "-", "-an", "-c:v", "libx264", "-threads", "2", "-preset",
                           "veryfast", "-pix_fmt", "yuv420p", "-crf", "17",
                           "-movflags", "+faststart", path], stdin=subprocess.PIPE) as writer:
        start = time.monotonic()
        # If the compositor is late, hold the last captured frame. Never change
        # playback speed to force a fixed number of distinct screenshots.
        written = 0
        grabs = 1
        while written < seconds * 30:
            writer.stdin.write(frame)
            written += 1
            time.sleep(max(0, start + written / 30 - time.monotonic()))
            if written >= seconds * 30:
                break
            new_size, new_frame = grab()
            if new_size != size:
                raise ValueError("display resized during capture")
            target = min(seconds * 30, round((time.monotonic() - start) * 30))
            while written < target:
                writer.stdin.write(frame)
                written += 1
            frame = new_frame
            grabs += 1
        print(f"{name}: {grabs} grabs for {written} frames", flush=True)
        writer.stdin.close()
        if writer.wait(timeout=10):
            raise RuntimeError("encoding failed")


def main():
    parser = argparse.ArgumentParser()
    parser.add_argument("--video", action="store_true")
    parser.add_argument("--models", action="store_true", help="capture the full AirPods catalogue")
    parser.add_argument("--baseline", type=Path)
    args = parser.parse_args()
    OUT.mkdir(parents=True, exist_ok=True)
    with session() as base:
        for page, mode, scale, theme, lang in (
            ("pods", "620x850", 1, "dark", "en"),
            ("spatial", "775x1060", 1.25, "light", "ru"),
            ("heart", "930x1275", 1.5, "dark", "ru"),
            ("profiles", "1240x1700", 2, "light", "en"),
            ("tune", "410x870", 1, "dark", "ru"),
            ("check", "510x800", 1, "light", "ru"),
            ("sim", "620x950", 1, "dark", "en"),
            ("quick", "430x656", 1, "light", "ru"),
            ("hud", "410x316", 1, "dark", "ru"),
        ):
            sway(f"output HEADLESS-1 mode {mode} scale {scale}")
            entry = ["--" + page] if page in ("hud", "quick") else ["--page", page]
            with app(page, *entry, "--theme", theme, "--lang", lang) as process:
                time.sleep(4.3 if page == "heart" else 1.65)
                shot(page, args.baseline, page == "pods")
                if page == "pods":
                    select_tab("3")
                    time.sleep(.6)
                    shot("heart-idle", args.baseline)
                    if (OUT / "pods.png").read_bytes() == (OUT / "heart-idle.png").read_bytes():
                        raise AssertionError("keyboard navigation failed")
                    select_tab("1")
                    time.sleep(.8)
                    status = Path(f"/proc/{process.pid}/smaps_rollup").read_text()
                    print([s for s in status.splitlines() if s.startswith(("Rss:", "Pss:"))])
                    stat = Path(f"/proc/{process.pid}/stat")
                    ticks = sum(map(int, stat.read_text().split()[13:15]))
                    time.sleep(3)
                    delta = sum(map(int, stat.read_text().split()[13:15])) - ticks
                    print(f"Idle CPU, one core, 3 s: {100*delta/os.sysconf('SC_CLK_TCK')/3:.2f}%")
                print(page, scale, flush=True)
        sway("output HEADLESS-1 mode 360x650 scale 1")
        replay = base / "long.jsonl"
        replay.write_text(json.dumps({"event": "state", "data": {"devices": [
            {"paired": True, "address": "SIM", "connected": True, "name": "AirPods Pro · " * 8,
             "battery": {"left": {"level": 0, "present": True}, "case": {"level": 75, "present": False}}}
        ]}}) + "\n")
        with app("long", "--replay", replay, "--lang", "ru", "--theme", "light"):
            time.sleep(1.5)
            shot("long", args.baseline)
        if args.models:
            sway("output HEADLESS-1 mode 620x850 scale 1")
            catalogue = json.loads((ROOT / "internal/airpods/models.json").read_text())
            silhouettes = {}
            for entry in catalogue:
                key = entry["id"]
                with app(key, "--model", key, "--theme", "dark", "--lang", "en"):
                    time.sleep(1.65)
                    shot(key, None)
                    # Check the stage only. Names and capability rows differ too.
                    path = OUT / (key + ".png")
                    mask = run("magick", path, "-crop", "410x246+105+202", "+repage",
                               "-colorspace", "Gray", "-threshold", "65%", "-depth", "8", "gray:-")
                    if mask.count(255) < 4000:
                        raise AssertionError(f"{key}: missing product")
                    art = entry["art"]
                    if art not in silhouettes and mask in silhouettes.values():
                        raise AssertionError(f"{key}: reused a different family's silhouette")
                    silhouettes[art] = mask
            model_gallery(args.baseline)
            print(f"{len(catalogue)} models, {len(silhouettes)} distinct shapes", flush=True)
        if args.video:
            sway("output HEADLESS-1 mode 620x850 scale 1")
            with app("motion", "--demo", "--theme", "dark", "--lang", "ru"):
                time.sleep(.5)
                record("motion", 6)
            with app("pulse", "--page", "heart", "--theme", "light", "--lang", "en"):
                time.sleep(1.6)
                record("pulse", 4)
        if (base / "data/auricle").exists():
            raise AssertionError("simulator wrote production data")


if __name__ == "__main__":
    main()
