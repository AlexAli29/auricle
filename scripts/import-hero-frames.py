#!/usr/bin/env python3
"""Import hero device photos/renders into Auricle sprite sets.

Takes rendered frames (transparent or studio-background), produces
normalized sprites: background keyed out (border flood fill following
background smoothness), edges feathered, auto-cropped to content with a
margin, saved as PNG.

    python3 scripts/import-hero-frames.py --src IMG --out DIR/name.png [--key]
                                          [--tolerance 4] [--margin 0.05]

Pure Python + GdkPixbuf (no numpy/PIL dependency).
"""
from __future__ import annotations

import argparse
import sys
from collections import deque
from pathlib import Path

import gi

gi.require_version("GdkPixbuf", "2.0")
from gi.repository import GdkPixbuf, GLib  # noqa: E402


def load_rgba(path: str) -> tuple[bytearray, int, int]:
    pb = GdkPixbuf.Pixbuf.new_from_file(path)
    if not pb.get_has_alpha():
        pb = pb.add_alpha(False, 0, 0, 0)
    w, h = pb.get_width(), pb.get_height()
    stride = pb.get_rowstride()
    src = pb.get_pixels()
    # Repack into tight RGBA rows for simple indexing.
    out = bytearray(w * h * 4)
    for y in range(h):
        row = src[y * stride:y * stride + w * 4]
        out[y * w * 4:(y + 1) * w * 4] = row
    return out, w, h


def key_background(rgba: bytearray, w: int, h: int, tolerance: int,
                   mode: str = "smooth", threshold: int = 205,
                   bloom_tol: int = 2, bloom_ceiling: int = 228) -> list[int]:
    """Flood from borders; returns bg mask (1=bg).

    mode "smooth": step criterion is local color continuity — studio
    gradients key out while sharp product edges stop the flood. Fails when
    the product blends seamlessly into a same-colored backdrop.

    mode "dark": for a WHITE product on a DARKER backdrop — a pixel joins
    the background while every channel stays below `threshold`. Interior
    dark details survive because they are not border-connected.
    """
    mask = [0] * (w * h)
    queue: deque[int] = deque()

    def color(i: int) -> tuple[int, int, int]:
        o = i * 4
        return rgba[o], rgba[o + 1], rgba[o + 2]

    def is_bg_seed(i: int) -> bool:
        if mode != "dark":
            return True
        r, g, b = color(i)
        return r < threshold and g < threshold and b < threshold

    for x in range(w):
        for i in (x, (h - 1) * w + x):
            if not mask[i] and is_bg_seed(i):
                mask[i] = 1
                queue.append(i)
    for y in range(h):
        for i in (y * w, y * w + w - 1):
            if not mask[i] and is_bg_seed(i):
                mask[i] = 1
                queue.append(i)

    tol = tolerance
    while queue:
        i = queue.popleft()
        cr, cg, cb = color(i)
        y, x = divmod(i, w)
        for nx, ny in ((x - 1, y), (x + 1, y), (x, y - 1), (x, y + 1)):
            if 0 <= nx < w and 0 <= ny < h:
                j = ny * w + nx
                if mask[j]:
                    continue
                r, g, b = color(j)
                if mode == "dark":
                    joins = r < threshold and g < threshold and b < threshold
                else:
                    joins = (abs(r - cr) <= tol and abs(g - cg) <= tol
                             and abs(b - cb) <= tol)
                if joins:
                    mask[j] = 1
                    queue.append(j)

    if mode == "dark":
        # Second pass: the studio glow right around the product is brighter
        # than the threshold and survives the gate as a halo. Grow the mask
        # through that smooth bloom; the sharp product edge stops it, and a
        # luminance ceiling protects true product whites.
        for i, bg in enumerate(mask):
            if bg:
                queue.append(i)
        while queue:
            i = queue.popleft()
            cr, cg, cb = color(i)
            y, x = divmod(i, w)
            for nx, ny in ((x - 1, y), (x + 1, y), (x, y - 1), (x, y + 1)):
                if 0 <= nx < w and 0 <= ny < h:
                    j = ny * w + nx
                    if mask[j]:
                        continue
                    r, g, b = color(j)
                    if (r < bloom_ceiling and g < bloom_ceiling
                            and b < bloom_ceiling
                            and abs(r - cr) <= bloom_tol
                            and abs(g - cg) <= bloom_tol
                            and abs(b - cb) <= bloom_tol):
                        mask[j] = 1
                        queue.append(j)
    return mask


def erode_mask(mask: list[int], w: int, h: int, passes: int) -> list[int]:
    """Expand the background by N pixels — removes color-contaminated rims."""
    for _ in range(passes):
        grow = []
        for y in range(h):
            base = y * w
            for x in range(w):
                i = base + x
                if mask[i]:
                    continue
                if ((x > 0 and mask[i - 1]) or (x < w - 1 and mask[i + 1])
                        or (y > 0 and mask[i - w])
                        or (y < h - 1 and mask[i + w])):
                    grow.append(i)
        for i in grow:
            mask[i] = 1
    return mask


def apply_mask(rgba: bytearray, mask: list[int], w: int, h: int) -> None:
    """Zero background alpha, feather the 1px boundary."""
    for i, bg in enumerate(mask):
        if bg:
            rgba[i * 4 + 3] = 0
    # Feather: foreground pixels bordering background get partial alpha.
    for y in range(1, h - 1):
        base = y * w
        for x in range(1, w - 1):
            i = base + x
            if mask[i]:
                continue
            neighbors = (mask[i - 1] + mask[i + 1] + mask[i - w] + mask[i + w]
                         + mask[i - w - 1] + mask[i - w + 1]
                         + mask[i + w - 1] + mask[i + w + 1])
            if neighbors:
                o = i * 4 + 3
                rgba[o] = min(rgba[o], 255 - neighbors * 24)


def crop_to_content(rgba: bytearray, w: int, h: int,
                    margin: float) -> tuple[bytearray, int, int]:
    min_x, min_y, max_x, max_y = w, h, -1, -1
    for y in range(h):
        base = y * w * 4 + 3
        for x in range(w):
            if rgba[base + x * 4] > 8:
                if x < min_x: min_x = x
                if x > max_x: max_x = x
                if y < min_y: min_y = y
                if y > max_y: max_y = y
    if max_x < 0:
        raise SystemExit("error: image is fully transparent after keying")
    mx = int((max_x - min_x + 1) * margin)
    my = int((max_y - min_y + 1) * margin)
    min_x, max_x = max(0, min_x - mx), min(w - 1, max_x + mx)
    min_y, max_y = max(0, min_y - my), min(h - 1, max_y + my)
    cw, ch = max_x - min_x + 1, max_y - min_y + 1
    out = bytearray(cw * ch * 4)
    for y in range(ch):
        so = ((y + min_y) * w + min_x) * 4
        out[y * cw * 4:(y + 1) * cw * 4] = rgba[so:so + cw * 4]
    return out, cw, ch


def save_png(rgba: bytearray, w: int, h: int, path: str) -> None:
    pb = GdkPixbuf.Pixbuf.new_from_bytes(
        GLib.Bytes.new(bytes(rgba)), GdkPixbuf.Colorspace.RGB,
        True, 8, w, h, w * 4)
    Path(path).parent.mkdir(parents=True, exist_ok=True)
    pb.savev(path, "png", [], [])


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--src", required=True)
    ap.add_argument("--out", required=True)
    ap.add_argument("--key", action="store_true",
                    help="remove a baked background (flood fill from borders)")
    ap.add_argument("--key-mode", choices=("smooth", "dark"), default="smooth",
                    help="dark: white product on a darker backdrop")
    ap.add_argument("--threshold", type=int, default=205,
                    help="channel threshold for --key-mode dark")
    ap.add_argument("--tolerance", type=int, default=4,
                    help="per-step color tolerance for --key (default 4)")
    ap.add_argument("--bloom-tol", type=int, default=2,
                    help="smoothness tolerance of the halo pass (dark mode)")
    ap.add_argument("--bloom-ceiling", type=int, default=228,
                    help="luminance ceiling of the halo pass (dark mode)")
    ap.add_argument("--erode", type=int, default=0,
                    help="shave N px off the cut edge (removes keying rims)")
    ap.add_argument("--margin", type=float, default=0.05)
    args = ap.parse_args()

    rgba, w, h = load_rgba(args.src)
    if args.key:
        mask = key_background(rgba, w, h, args.tolerance,
                              args.key_mode, args.threshold,
                              args.bloom_tol, args.bloom_ceiling)
        bg_frac = sum(mask) / len(mask)
        print(f"keyed {bg_frac:.0%} as background", file=sys.stderr)
        if bg_frac > 0.995:
            raise SystemExit("error: keying removed everything; lower --tolerance")
        if args.erode:
            mask = erode_mask(mask, w, h, args.erode)
        apply_mask(rgba, mask, w, h)
    rgba, w, h = crop_to_content(rgba, w, h, args.margin)
    save_png(rgba, w, h, args.out)
    print(f"wrote {args.out} ({w}x{h})")
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
