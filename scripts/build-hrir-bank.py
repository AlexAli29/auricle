#!/usr/bin/env python3
"""Build a bank of head-related impulse responses for the spatial renderer.

Why this exists
---------------
Spatialising audio needs a head-related transfer function: the pair of
impulse responses describing how sound from a given direction reaches each
ear. PipeWire can convolve them in real time, but it cannot read the
research-standard SOFA files that contain them:

  * Ubuntu's PipeWire is built WITHOUT the `sofa` filter (its
    module-filter-chain has no libmysofa linkage at all), so the graph
    cannot load a SOFA file itself.
  * ffmpeg's `sofalizer` filter CAN read them -- but its `rotation` option
    is not runtime-settable (no `T` flag in `ffmpeg -h filter=sofalizer`),
    so ffmpeg cannot be steered by head movement while audio is playing.

What ffmpeg can do is render one fixed direction perfectly. So this script
uses it offline: push a single-sample impulse through `sofalizer` once per
direction and capture the stereo result. The output of an impulse IS the
impulse response, so each render yields exactly the HRIR pair for that
azimuth as a plain WAV -- which PipeWire's `convolver` builtin does read.

The realtime graph then crossfades between neighbouring directions using
mixer gains, which are runtime-controllable. No custom DSP, no cgo, and
no HRTF data shipped in this repository: the responses are derived on the
target machine from the SOFA file libmysofa already installs, which keeps
us clear of redistribution terms.

Correctness is verified rather than assumed -- see check_bank(). A silently
wrong HRIR does not fail loudly, it just sounds subtly flat, so the checks
assert the physics: a centred source must be symmetric, mirrored angles
must mirror, and the near ear must lead the far one.
"""

from __future__ import annotations

import argparse
import shutil
import struct
import subprocess
import sys
import tempfile
import wave
from pathlib import Path

# Azimuth spacing of the bank, in degrees. Every direction costs two
# convolvers per input channel in the realtime graph, so this trades CPU
# against how smooth the crossfade is. 15 degrees is finer than the ear's
# localisation blur in front (~1-3 degrees is only resolvable for moving
# sources; static confusion is far coarser) and keeps the bank modest.
STEP = 15

# Length of each captured response. MIT KEMAR's own responses are 512 taps;
# the extra room absorbs sofalizer's internal delay so nothing is truncated.
TAPS = 1024
RATE = 48000

SOFA_CANDIDATES = (
    "/usr/share/libmysofa/default.sofa",
    "/usr/share/libmysofa/MIT_KEMAR_normal_pinna.sofa",
)


def find_sofa(explicit: str | None) -> Path:
    if explicit:
        p = Path(explicit)
        if not p.is_file():
            sys.exit(f"no SOFA file at {p}")
        return p
    for c in SOFA_CANDIDATES:
        if Path(c).is_file():
            return Path(c)
    sys.exit(
        "no SOFA file found. Install libmysofa's data (Debian/Ubuntu:\n"
        "  sudo apt install libmysofa1\n"
        "and it lands in /usr/share/libmysofa/), or pass --sofa PATH."
    )


def write_impulse(path: Path) -> None:
    """A single full-scale sample followed by silence."""
    frames = [0] * TAPS
    # Not 32767: sofalizer applies gain internally and a full-scale input
    # can clip on directions where the near-ear response has gain > 1.
    frames[0] = 16000
    with wave.open(str(path), "wb") as w:
        w.setnchannels(1)
        w.setsampwidth(2)
        w.setframerate(RATE)
        w.writeframes(b"".join(struct.pack("<h", v) for v in frames))


def read_stereo(path: Path) -> tuple[list[int], list[int]]:
    with wave.open(str(path), "rb") as w:
        if w.getnchannels() != 2:
            raise ValueError(f"{path.name}: expected stereo, got {w.getnchannels()}ch")
        n = w.getnframes()
        raw = struct.unpack(f"<{n * 2}h", w.readframes(n))
    return list(raw[0::2]), list(raw[1::2])


def render(sofa: Path, impulse: Path, out: Path, azimuth: float) -> None:
    """Capture the HRIR pair for one azimuth.

    type=time uses direct convolution: for a 1024-sample render that is
    both exact and instant, and unlike the default frequency-domain path it
    introduces no block padding around the response.

    interpolate=true asks sofalizer to blend the SOFA file's nearest
    measured points instead of snapping to one, so angles that fall between
    KEMAR's 5-degree grid are still rendered at the angle we asked for.
    """
    cmd = [
        "ffmpeg", "-hide_banner", "-loglevel", "error", "-y",
        "-i", str(impulse),
        "-af", (
            f"sofalizer=sofa={sofa}"
            f":type=time"
            f":interpolate=true"
            f":rotation={azimuth % 360}"
        ),
        "-ar", str(RATE),
        "-f", "wav", str(out),
    ]
    proc = subprocess.run(cmd, capture_output=True, text=True)
    if proc.returncode != 0 or not out.is_file():
        sys.exit(f"ffmpeg failed at azimuth {azimuth}:\n{proc.stderr.strip()}")


def energy(ch: list[int]) -> int:
    return sum(abs(v) for v in ch)


def onset(ch: list[int]) -> int:
    """Index where the response first passes a tenth of its peak.

    A crude arrival time, but enough to see interaural delay: the ear
    nearer the source is reached first, and that difference is one of the
    two cues the brain uses to place a sound horizontally.
    """
    peak = max((abs(v) for v in ch), default=0)
    if peak == 0:
        return -1
    return next(i for i, v in enumerate(ch) if abs(v) > peak * 0.1)


def check_bank(bank: dict[int, tuple[list[int], list[int]]]) -> list[str]:
    """Assert the bank obeys the physics of a head. Returns problems found.

    These catch the failure that matters: ffmpeg silently ignoring the
    rotation option, or a SOFA file whose angle convention differs from
    what we assume, either of which yields a bank that convolves cleanly
    and localises nothing.
    """
    problems: list[str] = []

    front_l, front_r = bank[0]
    if energy(front_r) == 0 or energy(front_l) == 0:
        problems.append("azimuth 0 is silent in at least one ear")
        return problems

    # A source straight ahead is equidistant from both ears.
    ratio = energy(front_l) / energy(front_r)
    if not 0.8 <= ratio <= 1.25:
        problems.append(f"azimuth 0 should be near-symmetric, L/R energy ratio {ratio:.2f}")

    # If rotation were ignored every direction would be identical to front.
    side = bank.get(90)
    if side and energy(side[0]) and abs(energy(side[0]) / energy(front_l) - 1) < 0.02:
        both = side[1] and abs(energy(side[1]) / energy(front_r) - 1) < 0.02
        if both:
            problems.append(
                "azimuth 90 is indistinguishable from 0 -- rotation had no effect, "
                "so the bank cannot localise"
            )

    # Mirrored angles must swap ears: this is what proves the bank's angle
    # convention is consistent and that both ears are really being modelled.
    for az in sorted(a for a in bank if 0 < a < 180):
        mirror = 360 - az
        if mirror not in bank:
            continue
        l1, r1 = bank[az]
        l2, r2 = bank[mirror]
        for a, b, what in ((energy(l1), energy(r2), "left"), (energy(r1), energy(l2), "right")):
            if a and b and abs(a / b - 1) > 0.25:
                problems.append(
                    f"azimuth {az} vs {mirror}: {what}-ear energy should mirror "
                    f"({a} vs {b})"
                )
                break

    # The near ear must lead. At 90 degrees the delay is largest.
    if side:
        near, far = onset(side[0]), onset(side[1])
        if near < 0 or far < 0:
            problems.append("azimuth 90 has no detectable arrival")
        elif near >= far:
            problems.append(
                f"azimuth 90: near ear must arrive first, got L={near} R={far}"
            )
        else:
            itd_us = (far - near) / RATE * 1e6
            # Human interaural delay tops out near 700 microseconds; an
            # order-of-magnitude miss means the responses are misaligned.
            if not 200 <= itd_us <= 1200:
                problems.append(
                    f"azimuth 90 interaural delay {itd_us:.0f}us is not physical"
                )

    return problems


def main() -> int:
    ap = argparse.ArgumentParser(
        description="Render a bank of HRIR WAVs for the spatial audio renderer."
    )
    ap.add_argument("--sofa", help="SOFA file to derive responses from")
    ap.add_argument("--step", type=int, default=STEP,
                    help=f"azimuth spacing in degrees (default {STEP})")
    ap.add_argument("--out", help="output directory (default: XDG data dir)")
    ap.add_argument("--force", action="store_true",
                    help="rebuild even if the bank looks complete")
    args = ap.parse_args()

    if not shutil.which("ffmpeg"):
        sys.exit(
            "ffmpeg is required to derive the responses (Debian/Ubuntu:\n"
            "  sudo apt install ffmpeg\n"
            "It is only needed for this one-off setup step, not at runtime.)"
        )

    if 360 % args.step:
        sys.exit(f"--step must divide 360 evenly, got {args.step}")

    sofa = find_sofa(args.sofa)
    out = Path(args.out) if args.out else (
        Path.home() / ".local/share/auricle/hrir"
    )
    azimuths = list(range(0, 360, args.step))

    if not args.force and out.is_dir():
        have = {int(p.stem) for p in out.glob("*.wav") if p.stem.isdigit()}
        if set(azimuths) <= have:
            print(f"bank already complete in {out} ({len(have)} directions); "
                  f"use --force to rebuild")
            return 0

    out.mkdir(parents=True, exist_ok=True)
    print(f"source : {sofa}")
    print(f"output : {out}")
    print(f"bank   : {len(azimuths)} directions every {args.step}deg\n")

    bank: dict[int, tuple[list[int], list[int]]] = {}
    with tempfile.TemporaryDirectory() as tmp:
        impulse = Path(tmp) / "impulse.wav"
        write_impulse(impulse)
        for az in azimuths:
            dest = out / f"{az:03d}.wav"
            render(sofa, impulse, dest, az)
            bank[az] = read_stereo(dest)
            l, r = bank[az]
            print(f"  {az:3}deg  L/R energy {energy(l):7d}/{energy(r):7d}  "
                  f"onset {onset(l):3}/{onset(r):3}")

    print("\n=== verification ===")
    problems = check_bank(bank)
    if problems:
        for p in problems:
            print(f"  FAIL  {p}")
        print(
            "\nThe bank is not physically consistent, so it would localise "
            "poorly or not at all.\nIt has been left in place for inspection "
            "but the renderer should not use it."
        )
        return 1

    print("  ok  centre symmetric, mirrored angles mirror, near ear leads")
    print(f"\n{len(bank)} directions written to {out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
