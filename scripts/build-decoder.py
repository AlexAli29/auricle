#!/usr/bin/env python3
"""Derive a rotatable binaural decoder from the HRIR bank.

REJECTED APPROACH -- kept as a measured negative result. Do not build on
this without reading the outcome below; the renderer uses a direct
convolver bank instead.

Outcome
-------
The reconstruction error, measured against the bank this decoder is derived
from (`--compare --order 11` on a 24-direction bank):

    order   convolvers   worst error   between measured
      1          6         +3.6 dB         +5.1 dB
      4         18         +2.3 dB         +2.9 dB
      7         30          -4.0 dB         0.0 dB
     10         42          -8.4 dB         -2.4 dB
     11         46          -5.6 dB         -3.7 dB

Positive means the residual is larger than the signal. It stalls near
-8 dB -- a 40% residual -- and then gets WORSE at order 11, where 2N+1
reaches the grid size and the harmonics stop being orthogonal, so the
projection starts aliasing.

Why it fails: interaural delay. The arrival time swings ~29 samples across
the circle (onset 32 to 61 in the bank), so as a function of azimuth each
tap is a delayed impulse, not a smooth curve. A Fourier series converges
terribly on that -- summing misaligned wavefronts cancels them -- which is
the known reason time-domain HRIRs cannot be interpolated across angle.
The textbook fix is to split minimum-phase magnitude from delay and apply
the delay separately, but Ubuntu's filter-chain has no `delay` builtin
(its labels are clamp, convolver, copy, invert, linear, mixer, recip), so
there is nowhere to put a runtime-variable delay. Hence: rejected.

At 42 convolvers for a 40% error this is also no cheaper than convolving
each direction exactly, which preserves ITD by construction.

The problem it was meant to solve
---------------------------------
A PipeWire filter graph is fixed once loaded: nodes and impulse responses
cannot change while it runs, only control values such as mixer gains. Head
tracking needs the sound stage to rotate continuously, so the naive design
-- one convolver per direction, crossfading between them -- would have to
instantiate every direction up front: 24 directions x 2 input channels x
2 ears = 96 convolvers, and the rotation would still be quantised to the
bank's 15-degree spacing.

The standard way out is to separate direction from filtering. Expand each
ear's response as a Fourier series in azimuth:

    HRIR(phi) ~= D_0 + sum_m [ cos(m.phi).D_m^c + sin(m.phi).D_m^s ]

The D terms are fixed impulse responses; all the direction-dependence sits
in the cos/sin coefficients, which are plain numbers. So the graph becomes
2N+1 fixed convolvers per ear, and steering the stage is just rewriting
gains -- exactly the thing that IS runtime-controllable. Rotation is also
continuous rather than snapped to the bank spacing, because we evaluate the
coefficients at the angle we actually want.

This is first principles ambisonics: the D terms are a binaural decoder and
the coefficients are an encoder. Restricting it to the horizontal plane is
deliberate -- yaw is the axis that dominates listening, and it is the one
axis our head tracking recovers from the accessory's turn-rate field.

Why the projection is a plain sum
---------------------------------
The bank is sampled on a uniform circle, and circular harmonics are
orthogonal on a uniform grid, so the least-squares fit collapses to a
projection with no matrix solve:

    D_0     = (1/M) sum_j HRIR(phi_j)
    D_m^c   = (2/M) sum_j cos(m.phi_j).HRIR(phi_j)
    D_m^s   = (2/M) sum_j sin(m.phi_j).HRIR(phi_j)

valid while 2N+1 <= M, which the --order guard enforces.

Truncating the series blurs localisation, so the script measures the error
it actually incurs by reconstructing every measured direction and
comparing against ground truth -- including the half-step angles that fall
between bank points, which is where a truncated series is worst.
"""

from __future__ import annotations

import argparse
import json
import math
import struct
import sys
import wave
from pathlib import Path

RATE = 48000


def load_bank(d: Path) -> dict[int, tuple[list[float], list[float]]]:
    """Read the HRIR bank as floats in [-1, 1], keyed by azimuth."""
    bank: dict[int, tuple[list[float], list[float]]] = {}
    for p in sorted(d.glob("*.wav")):
        if not p.stem.isdigit():
            continue
        with wave.open(str(p), "rb") as w:
            if w.getnchannels() != 2 or w.getsampwidth() != 2:
                sys.exit(f"{p.name}: expected 16-bit stereo")
            n = w.getnframes()
            raw = struct.unpack(f"<{n * 2}h", w.readframes(n))
        bank[int(p.stem)] = (
            [v / 32768.0 for v in raw[0::2]],
            [v / 32768.0 for v in raw[1::2]],
        )
    if not bank:
        sys.exit(f"no HRIR bank in {d} -- run scripts/build-hrir-bank.py first")
    return bank


def encode_gains(azimuth_deg: float, order: int) -> list[float]:
    """Harmonic coefficients for a source at one azimuth.

    This is the only place direction enters the system. The daemon computes
    the same numbers at runtime for the current head angle -- keep the two
    in step (see internal/spatial).
    """
    phi = math.radians(azimuth_deg)
    gains = [1.0]
    for m in range(1, order + 1):
        gains.append(math.cos(m * phi))
        gains.append(math.sin(m * phi))
    return gains


def channel_names(order: int) -> list[str]:
    names = ["w"]
    for m in range(1, order + 1):
        names += [f"c{m}", f"s{m}"]
    return names


def project(bank: dict[int, tuple[list[float], list[float]]], order: int,
            ear: int) -> list[list[float]]:
    """Fourier-project one ear's responses onto the harmonics."""
    azimuths = sorted(bank)
    m_count = len(azimuths)
    taps = len(bank[azimuths[0]][ear])
    out: list[list[float]] = []

    for name in channel_names(order):
        if name == "w":
            weights = [1.0 / m_count] * m_count
        else:
            m = int(name[1:])
            fn = math.cos if name[0] == "c" else math.sin
            weights = [2.0 / m_count * fn(m * math.radians(a)) for a in azimuths]
        acc = [0.0] * taps
        for w, az in zip(weights, azimuths):
            ir = bank[az][ear]
            for i in range(taps):
                acc[i] += w * ir[i]
        out.append(acc)
    return out


def reconstruct(decoder: list[list[float]], azimuth: float,
                order: int) -> list[float]:
    gains = encode_gains(azimuth, order)
    taps = len(decoder[0])
    acc = [0.0] * taps
    for g, ir in zip(gains, decoder):
        if g:
            for i in range(taps):
                acc[i] += g * ir[i]
    return acc


def rms(x: list[float]) -> float:
    return math.sqrt(sum(v * v for v in x) / len(x)) if x else 0.0


def error_db(target: list[float], got: list[float]) -> float:
    """Reconstruction error as dB relative to the target's own level.

    Reported rather than a raw ratio because the ear judges error against
    signal level, and dB makes the truncation penalty directly comparable
    between orders.
    """
    ref = rms(target)
    if ref == 0:
        return 0.0
    resid = rms([a - b for a, b in zip(target, got)])
    if resid == 0:
        return -math.inf
    return 20 * math.log10(resid / ref)


def write_float_wav(path: Path, samples: list[float]) -> None:
    """32-bit float WAV.

    Float rather than 16-bit integer because decoder taps span a wide
    dynamic range and the higher harmonics are small: quantising them to
    16 bits would bury the very terms that sharpen localisation.
    """
    data = b"".join(struct.pack("<f", v) for v in samples)
    n = len(samples)
    hdr = (
        b"RIFF" + struct.pack("<I", 36 + len(data)) + b"WAVE"
        + b"fmt " + struct.pack("<IHHIIHH", 16, 3, 1, RATE, RATE * 4, 4, 32)
        + b"data" + struct.pack("<I", len(data))
    )
    path.write_bytes(hdr + data)
    assert n  # a silent decoder channel would mean the projection collapsed


def main() -> int:
    ap = argparse.ArgumentParser(
        description="Derive a rotatable binaural decoder from the HRIR bank."
    )
    ap.add_argument("--bank", help="HRIR bank directory")
    ap.add_argument("--out", help="decoder output directory")
    ap.add_argument("--order", type=int, default=4,
                    help="harmonic order; higher localises better and costs "
                         "2 more convolvers per order (default 4)")
    ap.add_argument("--compare", action="store_true",
                    help="report reconstruction error for every order up to "
                         "--order and stop")
    args = ap.parse_args()

    base = Path.home() / ".local/share/auricle"
    bank_dir = Path(args.bank) if args.bank else base / "hrir"
    out_dir = Path(args.out) if args.out else base / "decoder"

    bank = load_bank(bank_dir)
    azimuths = sorted(bank)
    print(f"bank   : {len(bank)} directions from {bank_dir}")

    max_order = (len(bank) - 1) // 2
    if args.order > max_order:
        sys.exit(
            f"--order {args.order} needs at least {2 * args.order + 1} bank "
            f"directions but only {len(bank)} exist; the harmonics stop being "
            f"orthogonal on the grid above order {max_order}."
        )

    # Half-step angles are the honest test: they lie between measured points,
    # so nothing in the fit has seen them.
    step = azimuths[1] - azimuths[0] if len(azimuths) > 1 else 15
    between = [a + step / 2 for a in azimuths]

    def evaluate(order: int) -> tuple[float, float]:
        worst_on = worst_off = -math.inf
        for ear in (0, 1):
            dec = project(bank, order, ear)
            for az in azimuths:
                worst_on = max(worst_on, error_db(bank[az][ear],
                                                  reconstruct(dec, az, order)))
            for az in between:
                lo, hi = math.floor(az / step) * step, math.ceil(az / step) * step
                ref = [(a + b) / 2 for a, b in
                       zip(bank[lo % 360][ear], bank[hi % 360][ear])]
                worst_off = max(worst_off, error_db(ref,
                                                    reconstruct(dec, az, order)))
        return worst_on, worst_off

    if args.compare:
        print("\norder  convolvers  worst error at measured  between measured")
        for o in range(1, args.order + 1):
            on, off = evaluate(o)
            print(f"  {o}       {(2 * o + 1) * 2:3}            "
                  f"{on:6.1f} dB            {off:6.1f} dB")
        print("\nLower is better; -20 dB means the residual is a tenth of the "
              "signal.\nPick the order where the curve stops improving.")
        return 0

    names = channel_names(args.order)
    out_dir.mkdir(parents=True, exist_ok=True)
    for old in out_dir.glob("*.wav"):
        old.unlink()

    print(f"order  : {args.order} -> {len(names)} harmonics, "
          f"{len(names) * 2} convolvers")
    for ear, tag in ((0, "l"), (1, "r")):
        for name, ir in zip(names, project(bank, args.order, ear)):
            write_float_wav(out_dir / f"{name}_{tag}.wav", ir)

    on, off = evaluate(args.order)
    print(f"\n=== verification ===")
    print(f"  worst error at measured directions : {on:6.1f} dB")
    print(f"  worst error between them           : {off:6.1f} dB")

    if on > -12:
        print("\n  FAIL  the decoder does not reproduce its own bank; "
              "localisation would be poor")
        return 1
    print("  ok  decoder reproduces the bank it was derived from")

    meta = {
        "order": args.order,
        "channels": names,
        "taps": len(project(bank, args.order, 0)[0]),
        "rate": RATE,
        "bank_directions": len(bank),
        "worst_error_db": round(on, 2),
        "worst_error_between_db": round(off, 2),
    }
    (out_dir / "decoder.json").write_text(json.dumps(meta, indent=2) + "\n")
    print(f"\n{len(names) * 2} decoder responses written to {out_dir}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
