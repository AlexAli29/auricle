#!/usr/bin/env python3
"""Turn a square source image into the app's icon set.

Desktop icons are looked up by size, so a single large PNG is not enough: the
hicolor theme wants each size present, and GNOME picks 48px for lists while
using 256px in the about dialog. Downscaling a 256 to 48 in the toolkit gives
noticeably worse results than resampling once, properly, here.

Two things this handles that a plain resize does not:

  * **Finding the artwork.** Generated images usually sit on a backdrop with
    the icon centred and some glow around it. The bounding box is detected from
    saturation rather than assumed, so a differently framed source still works.
  * **Corners.** A rounded icon on an opaque backdrop keeps four wedges of that
    backdrop in its corners, which look like dirt against a panel of any other
    colour. Those are masked to transparent.

Usage:
    python3 scripts/make-icon.py SOURCE.png
    python3 scripts/make-icon.py SOURCE.png --radius 0.24 --pad 0.02
"""

from __future__ import annotations

import argparse
import base64
import sys
from pathlib import Path

try:
    from PIL import Image, ImageDraw, ImageFilter
except ImportError:
    sys.exit("Pillow is required: sudo apt install python3-pil")

APP_ID = "dev.auricle.Auricle"

# The sizes the hicolor theme and the Makefile install.
SIZES = (48, 64, 128, 256)

# Corner radius as a fraction of the icon's width. 0.22 is close to the
# squircle proportion used by current desktop icon styles; it is a parameter
# because a source whose own corners are already rounded needs a matching
# value or the mask will either clip the artwork or leave a sliver of backdrop.
DEFAULT_RADIUS = 0.22


def find_artwork(img: Image.Image, floor: int) -> tuple[int, int, int, int]:
    """Locate the coloured artwork within a neutral backdrop.

    Saturation rather than brightness: the backdrop in generated icon art is
    usually a grey gradient, which defeats a luminance threshold but has almost
    no saturation at all.

    The threshold matters more than it looks: generated art often carries a
    coloured glow spilling well past the icon, and a low threshold treats that
    glow as artwork, producing a crop with a wide dead margin. Raise `floor`
    until the reported box hugs the icon.
    """
    hsv = img.convert("RGB").convert("HSV")
    sat = hsv.getchannel("S").filter(ImageFilter.MedianFilter(5))
    mask = sat.point(lambda v: 255 if v > floor else 0)
    box = mask.getbbox()
    if box is None:
        raise SystemExit(
            "could not find the artwork: the whole image looks unsaturated.\n"
            "Crop the source to the icon yourself and re-run."
        )
    return box


def squarify(box: tuple[int, int, int, int], size: tuple[int, int],
             pad: float) -> tuple[int, int, int, int]:
    """Expand a bounding box to a centred square, clamped to the image."""
    left, top, right, bottom = box
    cx, cy = (left + right) / 2, (top + bottom) / 2
    side = max(right - left, bottom - top) * (1 + pad * 2)

    w, h = size
    # Round the side to a whole number and derive the far edges from the near
    # ones. Rounding each edge independently can leave the box a pixel off
    # square, which then fails to match a square mask.
    side = int(min(side, w, h))
    half = side / 2
    # Keep the square inside the image without letting it drift off centre
    # more than it must.
    cx = min(max(cx, half), w - half)
    cy = min(max(cy, half), h - half)
    left, top = round(cx - half), round(cy - half)
    left = max(0, min(left, w - side))
    top = max(0, min(top, h - side))
    return (left, top, left + side, top + side)


def rounded_mask(side: int, radius: float, supersample: int = 4) -> Image.Image:
    """An anti-aliased rounded-square alpha mask.

    Drawn large and downscaled because PIL's rounded_rectangle has hard edges;
    at 48px a jagged corner is obvious.
    """
    big = side * supersample
    mask = Image.new("L", (big, big), 0)
    ImageDraw.Draw(mask).rounded_rectangle(
        (0, 0, big - 1, big - 1), radius=radius * big, fill=255)
    return mask.resize((side, side), Image.LANCZOS)


def dominant_hue(img: Image.Image, floor: int) -> tuple[int, int, int]:
    """The average colour of the saturated pixels: the icon's own accent.

    Sampled rather than hardcoded so the simplified variant cannot drift out of
    step with the artwork it sits beside in the same theme.
    """
    rgb = img.convert("RGB")
    hsv = rgb.convert("HSV")
    sat = hsv.getchannel("S")
    total = [0, 0, 0]
    n = 0
    # Every fourth pixel is plenty for an average and keeps this instant on a
    # multi-megapixel source.
    for (r, g, b), sv in zip(list(rgb.getdata())[::4], list(sat.getdata())[::4]):
        if sv > floor:
            total[0] += r
            total[1] += g
            total[2] += b
            n += 1
    if n == 0:
        return (110, 70, 220)
    return tuple(v // n for v in total)


def draw_simple(side: int, accent: tuple[int, int, int],
                radius: float) -> Image.Image:
    """A simplified mark for small sizes.

    Photorealistic artwork collapses into a smudge below about 96px, which is
    the size desktops use in app lists and window switchers -- the most-seen
    one. The icon theme keeps a separate file per size precisely so small sizes
    can carry their own, blunter drawing.

    Reduced to what survives 48px: the case silhouette, its lid seam, and the
    status dot. No earbuds, no highlights, no gradients finer than the
    background.
    """
    ss = 8  # drawn large and downscaled once; small shapes alias badly otherwise
    big = side * ss
    img = Image.new("RGBA", (big, big), (0, 0, 0, 0))
    d = ImageDraw.Draw(img)

    # Background squircle, with a gentle vertical lift so it does not read flat.
    r, g, b = accent
    top = tuple(min(255, int(c * 1.22)) for c in (r, g, b))
    plate = Image.new("RGBA", (big, big))
    pd = ImageDraw.Draw(plate)
    for y in range(big):
        t = y / max(big - 1, 1)
        pd.line([(0, y), (big, y)], fill=(
            int(top[0] + (r - top[0]) * t),
            int(top[1] + (g - top[1]) * t),
            int(top[2] + (b - top[2]) * t), 255))
    shape = Image.new("L", (big, big), 0)
    ImageDraw.Draw(shape).rounded_rectangle(
        (0, 0, big - 1, big - 1), radius=radius * big, fill=255)
    img.paste(plate, (0, 0), shape)

    # The case: a wide rounded rectangle, generous enough to stay solid at 48px.
    m = big * 0.24
    case = (m, big * 0.28, big - m, big - big * 0.26)
    d.rounded_rectangle(case, radius=big * 0.115, fill=(255, 255, 255, 255))

    # Lid seam, in the accent so it reads as a division rather than a shadow.
    seam_y = big * 0.435
    d.rounded_rectangle(
        (m + big * 0.045, seam_y - big * 0.016,
         big - m - big * 0.045, seam_y + big * 0.016),
        radius=big * 0.016, fill=(r, g, b, 235))

    # Status dot.
    cx, cy, rr = big / 2, big * 0.60, big * 0.032
    d.ellipse((cx - rr, cy - rr, cx + rr, cy + rr), fill=(r, g, b, 235))

    return img.resize((side, side), Image.LANCZOS)


def svg_wrapper(png: bytes, side: int) -> str:
    """Wrap a raster in SVG for the theme's scalable slot.

    Not a real vectorisation -- the source is a raster, and pretending
    otherwise would be worse than saying so. The scalable slot is required by
    the icon theme spec and is what desktops reach for at unusual sizes, so an
    embedded high-resolution bitmap serves better than leaving it empty.
    """
    b64 = base64.b64encode(png).decode("ascii")
    return (
        f'<svg xmlns="http://www.w3.org/2000/svg" '
        f'xmlns:xlink="http://www.w3.org/1999/xlink" '
        f'width="{side}" height="{side}" viewBox="0 0 {side} {side}">\n'
        f'  <!-- Embedded raster: the source artwork is a bitmap, so this is\n'
        f'       not a true vector icon. -->\n'
        f'  <image width="{side}" height="{side}" '
        f'xlink:href="data:image/png;base64,{b64}"/>\n'
        f'</svg>\n'
    )


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("source", help="square-ish source image")
    ap.add_argument("--out", default="data/icons", help="icon tree root")
    ap.add_argument("--radius", type=float, default=DEFAULT_RADIUS,
                    help=f"corner radius as a fraction of width "
                         f"(default {DEFAULT_RADIUS})")
    ap.add_argument("--pad", type=float, default=0.0,
                    help="extra margin around the detected artwork, as a "
                         "fraction of its size")
    ap.add_argument("--floor", type=int, default=110,
                    help="saturation above which a pixel counts as artwork, "
                         "0-255. Lower catches more; too low catches the glow "
                         "around the icon (default 110)")
    ap.add_argument("--simplify-below", type=int, default=96, metavar="PX",
                    help="draw a simplified mark for sizes below this, since "
                         "detailed artwork turns to mush when small. 0 uses "
                         "the source at every size (default 96)")
    ap.add_argument("--tray", default="internal/tray/icon.png", metavar="PATH",
                    help="also write the tray icon, which is embedded into the "
                         "daemon binary and so is NOT part of the icon theme. "
                         "Empty string skips it.")
    ap.add_argument("--no-mask", action="store_true",
                    help="skip corner masking, if the source is already "
                         "transparent outside the icon")
    args = ap.parse_args()

    src = Path(args.source)
    if not src.is_file():
        sys.exit(f"no such file: {src}")

    img = Image.open(src)
    print(f"source     : {src.name}  {img.width}x{img.height}")

    box = find_artwork(img, args.floor)
    print(f"artwork at : {box[0]},{box[1]} to {box[2]},{box[3]}")
    box = squarify(box, img.size, args.pad)
    side = box[2] - box[0]
    print(f"cropped to : {side}x{side} square")

    icon = img.convert("RGBA").crop(box)
    if not args.no_mask:
        # Composite onto transparency through the mask, so corners carry no
        # backdrop rather than merely being hidden.
        masked = Image.new("RGBA", icon.size, (0, 0, 0, 0))
        masked.paste(icon, (0, 0), rounded_mask(icon.width, args.radius))
        icon = masked

    accent = dominant_hue(img, args.floor)
    if args.simplify_below:
        print(f"accent     : rgb{accent} sampled from the artwork")

    root = Path(args.out)
    written = []
    for size in SIZES:
        dest = root / "hicolor" / f"{size}x{size}" / "apps" / f"{APP_ID}.png"
        dest.parent.mkdir(parents=True, exist_ok=True)
        if args.simplify_below and size < args.simplify_below:
            art = draw_simple(size, accent, args.radius)
            kind = "simplified"
        else:
            art = icon.resize((size, size), Image.LANCZOS)
            kind = "artwork"
        art.save(dest, optimize=True)
        written.append((dest, size, kind))

    # A generous raster inside the scalable slot: 512 covers HiDPI without
    # bloating the file.
    scalable_px = min(512, side)
    buf = root / f"{APP_ID}.svg"
    tmp = root / "_scalable.png"
    icon.resize((scalable_px, scalable_px), Image.LANCZOS).save(tmp, optimize=True)
    buf.write_text(svg_wrapper(tmp.read_bytes(), scalable_px))
    tmp.unlink()

    for dest, size, kind in written:
        print(f"wrote      : {size:3}px {kind:10} {dest.stat().st_size:>7,} bytes")
    print(f"wrote      : {buf}  ({buf.stat().st_size:,} bytes, "
          f"{scalable_px}px raster)")

    if args.tray:
        # The tray icon lives inside the Go binary (go:embed), completely
        # separate from the icon theme -- updating the theme alone leaves the
        # tray showing whatever the last build baked in. It renders at roughly
        # 22px, so it gets the simplified mark regardless of --simplify-below.
        tray = Path(args.tray)
        tray.parent.mkdir(parents=True, exist_ok=True)
        # Follows the same rule as the theme icons: a mark bold enough to hold
        # up small needs no substitute, and drawing one anyway would put a
        # different shape in the tray from the one in the app grid.
        if args.simplify_below:
            art, kind = draw_simple(128, accent, args.radius), "simplified"
        else:
            art, kind = icon.resize((128, 128), Image.LANCZOS), "artwork"
        art.save(tray, optimize=True)
        print(f"wrote      : {tray}  ({tray.stat().st_size:,} bytes, {kind} "
              f"-- rebuild the daemon for this to take effect)")

    if not args.no_mask:
        # Verify the mask did something: fully opaque corners mean the radius
        # was too small to bite, which is worth knowing now rather than after
        # the icon ships.
        px = icon.load()
        corners = [px[1, 1][3], px[side - 2, 1][3],
                   px[1, side - 2][3], px[side - 2, side - 2][3]]
        if min(corners) > 8:
            print("\nwarning: the corners are still opaque, so --radius is "
                  "smaller than the source's own rounding.")
    return 0


if __name__ == "__main__":
    sys.exit(main())
