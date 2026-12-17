#!/usr/bin/env python3
"""Derive a binaural FIR bank from local SOFA data through libmysofa.

Read both ears at the same point, resample once to the graph rate, preserve
delay differences and use one scale across all directions. Generating WAVs
offline works even when FFmpeg and PipeWire lack their optional SOFA filters.
"""

from __future__ import annotations

import argparse
import cmath
import ctypes as c
import functools
import math
import os
import struct
import sys
import wave
from pathlib import Path

STEP = 15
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
    for candidate in SOFA_CANDIDATES:
        if Path(candidate).is_file():
            return Path(candidate)
    sys.exit(
        "no SOFA file found. Install libmysofa's data (Debian/Ubuntu:\n"
        "  sudo apt install libmysofa1\n"
        "and it lands in /usr/share/libmysofa/), or pass --sofa PATH."
    )


def extract(sofa: Path, azimuths: list[int]) -> dict[int, tuple[list[int], list[int]]]:
    """Read normalized interpolated HRIRs. The easy API uses seconds for delays."""
    try:
        lib = c.CDLL("libmysofa.so.1")
    except OSError as exc:
        sys.exit(f"install libmysofa (libmysofa1 on Debian): {exc}")
    lib.mysofa_open.argtypes = [
        c.c_char_p,
        c.c_float,
        c.POINTER(c.c_int),
        c.POINTER(c.c_int),
    ]
    lib.mysofa_open.restype = c.c_void_p
    lib.mysofa_getfilter_float.argtypes = (
        [c.c_void_p] + [c.c_float] * 3 + [c.POINTER(c.c_float)] * 4
    )
    lib.mysofa_getfilter_float.restype = None
    lib.mysofa_close.argtypes = [c.c_void_p]
    lib.mysofa_close.restype = None

    taps, error = c.c_int(), c.c_int()
    handle = lib.mysofa_open(os.fsencode(sofa), RATE, c.byref(taps), c.byref(error))
    if not handle:
        sys.exit(f"invalid or unsupported SOFA profile (libmysofa error {error.value})")
    data = {}
    try:
        if not 1 <= taps.value <= 4096:
            sys.exit(f"expected free-field HRIRs of 1–4096 taps, got {taps.value}")
        buf = c.c_float * taps.value
        for az in azimuths:
            radians = math.radians(az)
            left, right = buf(), buf()
            dl, dr = c.c_float(), c.c_float()
            lib.mysofa_getfilter_float(
                handle,
                math.cos(radians),
                math.sin(radians),
                0,
                left,
                right,
                c.byref(dl),
                c.byref(dr),
            )
            for ear, signal, delay in [(0, left, dl), (1, right, dr)]:
                if not math.isfinite(delay.value) or not all(
                    map(math.isfinite, signal)
                ):
                    sys.exit(f"non-finite response at {az} degrees")
                data[az, ear] = (list(signal), round(delay.value * RATE))
    finally:
        lib.mysofa_close(handle)

    # Strip common propagation latency, retaining the interaural differences.
    start = min(d for _, d in data.values())
    stop = max(d for _, d in data.values())
    if stop - start > RATE * 0.005:
        sys.exit("SOFA delay spread exceeds 5 ms")
    peak = max(abs(v) for ch, _ in data.values() for v in ch)
    if not peak:
        sys.exit("silent SOFA response")
    scale = min(1.0, 0.95 / peak) * 32767

    def pcm(az, ear):
        signal, delay = data[az, ear]
        return (
            [0] * (delay - start)
            + [round(v * scale) for v in signal]
            + [0] * (stop - delay)
        )

    return {az: (pcm(az, 0), pcm(az, 1)) for az in azimuths}


def fft(signal):
    """Radix-2 transform used only during provisioning."""
    n = len(signal)
    if n == 1:
        return signal
    even = fft(signal[::2])
    odd = fft(signal[1::2])
    twiddled = [v * w for v, w in zip(odd, twiddles(n))]
    return [a + b for a, b in zip(even, twiddled)] + [
        a - b for a, b in zip(even, twiddled)
    ]


@functools.cache
def twiddles(n):
    return [cmath.exp(-2j * math.pi * k / n) for k in range(n // 2)]


def compensate(bank):
    """Remove shared coloration without equalizing the two ears separately.

    Use the phase of the frontal response and a smoothed diffuse-field
    magnitude. Keep directional spectral differences and interaural phase.
    The KEMAR dataset has almost no energy below 100 Hz. Restore coherent
    low bass rather than applying large inverse gains near the noise floor.
    """
    taps = len(bank[0][0])
    n = 1 << (taps + 512 - 1).bit_length()
    spectra = {
        (az, ear): fft([v / 32768 for v in signal] + [0] * (n - taps))
        for az, pair in bank.items()
        for ear, signal in enumerate(pair)
    }
    power = [
        sum(abs(v) ** 2 for v in column) / len(spectra)
        for column in zip(*spectra.values())
    ]
    eq, bass = [], []
    for k in range(n):
        hz = min(k, n - k) * RATE / n
        radius = max(1, round(0.11 * hz * n / RATE))
        rms = math.sqrt(
            sum(power[(k + i) % n] for i in range(-radius, radius + 1))
            / (2 * radius + 1)
        )
        ref = spectra[0, 0][k] + spectra[0, 1][k]
        phase = ref.conjugate() / max(abs(ref), 1e-6)
        blend = 0.5 - 0.5 * math.cos(math.pi * min(1, max(0, (hz - 100) / 160)))
        eq.append(phase * blend / max(rms, 0.2))
        bass.append(1 - blend)

    # Leave room for negative relative delays, including the near ear at
    # 90 degrees. Taper both tails to avoid a hard circular truncation.
    def impulse(spectrum):
        rotated = [(v * w + b).conjugate() for v, w, b in zip(spectrum, eq, bass)]
        raw = fft(rotated)
        length = min(n, taps + 384)
        result = []
        for i in range(length):
            fade = min(1.0, i / 64, (length - 1 - i) / 128)
            result.append(
                raw[(i - 128) % n].real / n * (0.5 - 0.5 * math.cos(fade * math.pi))
            )
        return result

    responses = {key: impulse(spec) for key, spec in spectra.items()}
    # One gain shared across ears and positions. Reserve stereo headroom.
    scale = 32767 * min(
        0.5, 0.95 / max(abs(v) for sig in responses.values() for v in sig)
    )
    return {
        az: tuple([round(v * scale) for v in responses[az, ear]] for ear in (0, 1))
        for az in bank
    }


def write_stereo(path: Path, left: list[int], right: list[int]) -> None:
    with wave.open(str(path), "wb") as w:
        w.setnchannels(2)
        w.setsampwidth(2)
        w.setframerate(RATE)
        w.writeframes(
            b"".join(struct.pack("<hh", l, r) for l, r in zip(left, right, strict=True))
        )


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


def check_bank(
    bank: dict[int, tuple[list[int], list[int]]], *, strict=False
) -> list[str]:
    """Assert the bank obeys the physics of a head. Returns problems found.

    These catch the failure that matters: a repeated response, or a SOFA file whose angle convention differs from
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
    if not 0.5 <= ratio <= 2.0 or (strict and not 0.8 <= ratio <= 1.25):
        problems.append(
            f"azimuth 0 should be near-symmetric, L/R energy ratio {ratio:.2f}"
        )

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
        for a, b, what in (
            (energy(l1), energy(r2), "left"),
            (energy(r1), energy(l2), "right"),
        ):
            if not a or not b or (strict and abs(a / b - 1) > 0.25):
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
    ap.add_argument(
        "--step",
        type=int,
        default=STEP,
        help=f"azimuth spacing in degrees (default {STEP})",
    )
    ap.add_argument("--out", help="output directory (default: XDG data dir)")
    ap.add_argument(
        "--force", action="store_true", help="rebuild even if the bank looks complete"
    )
    args = ap.parse_args()

    if args.step <= 0 or 90 % args.step:
        sys.exit("--step must divide 90 evenly")

    sofa = find_sofa(args.sofa)
    out = Path(args.out) if args.out else (Path.home() / ".local/share/auricle/hrir")
    azimuths = list(range(0, 360, args.step))

    if not args.force and out.is_dir():
        have = {int(p.stem) for p in out.glob("*.wav") if p.stem.isdigit()}
        if set(azimuths) <= have:
            print(
                f"bank already complete in {out} ({len(have)} directions); "
                f"use --force to rebuild"
            )
            return 0

    out.mkdir(parents=True, exist_ok=True)
    print(f"source : {sofa}")
    print(f"output : {out}")
    print(f"bank   : {len(azimuths)} directions every {args.step}deg\n")

    source = extract(sofa, azimuths)
    strict = "KEMAR" in sofa.resolve().name
    errors = check_bank(source, strict=strict)
    if errors:
        sys.exit("\n".join(errors))
    bank = compensate(source)
    for az, (left, right) in bank.items():
        print(f"{az:3} deg  onsets {onset(left):3}/{onset(right):3}")

    problems = check_bank(bank, strict=strict)
    if problems:
        for problem in problems:
            print(f"FAIL  {problem}")
        return 1

    for az, (left, right) in bank.items():
        write_stereo(out / f"{az:03d}.wav", left, right)
    print(f"{len(bank)} directions verified and written to {out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
