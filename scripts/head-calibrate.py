#!/usr/bin/env python3
"""Head-tracking calibration and live orientation readout.

Run this in a terminal — it walks you through what to do:

    python3 scripts/head-calibrate.py           # calibrate (once), then show
    python3 scripts/head-calibrate.py --setup   # calibrate again
    python3 scripts/head-calibrate.py --live    # raw axis counts
    python3 scripts/head-calibrate.py --hold    # absolute-vs-rate diagnostic
    python3 scripts/head-calibrate.py --calibrate  # per-axis response table

Head tracking is enabled for the duration and switched off on exit. It costs
accessory battery, so it is not left running.

Why this exists: the six axes the earbuds stream are raw sensor counts with
no documented meaning. Holding the head in known orientations and seeing
which axis responds is what turns them into yaw / pitch / roll.
"""
from __future__ import annotations

import argparse
import json
import os
import socket
import sys
import time

AXES = 6


def socket_path() -> str:
    base = os.environ.get("XDG_RUNTIME_DIR") or f"/run/user/{os.getuid()}"
    return os.environ.get("AURICLE_SOCKET", os.path.join(base, "auricle", "ipc.sock"))


class Daemon:
    """Minimal synchronous IPC client."""

    def __init__(self) -> None:
        self.sock = socket.socket(socket.AF_UNIX)
        self.sock.settimeout(10)
        self.sock.connect(socket_path())
        self.f = self.sock.makefile("rwb")
        self._id = 0

    def call(self, method: str, params: dict | None = None) -> dict:
        self._id += 1
        req = {"id": self._id, "method": method}
        if params:
            req["params"] = params
        self.f.write(json.dumps(req).encode() + b"\n")
        self.f.flush()
        for line in self.f:
            msg = json.loads(line)
            if msg.get("id") == self._id:
                if msg.get("error"):
                    raise RuntimeError(msg["error"].get("message", "call failed"))
                return msg.get("result") or {}
        raise RuntimeError("daemon closed the connection")

    def connected_address(self) -> str:
        for d in self.call("get_state").get("devices", []):
            if d.get("connected") and d.get("aap_connected"):
                return d["address"]
        raise SystemExit("no connected earbuds with an active control channel")

    def samples(self, seconds: float):
        """Yield head samples for a period."""
        end = time.time() + seconds
        self.sock.settimeout(0.5)
        while time.time() < end:
            try:
                line = self.f.readline()
            except socket.timeout:
                continue
            if not line:
                return
            try:
                msg = json.loads(line)
            except ValueError:
                continue
            if msg.get("event") == "head":
                yield msg["data"]["axes"]

    def raw_samples(self, seconds: float):
        """Yield whole frames as hex, for decoding experiments."""
        end = time.time() + seconds
        self.sock.settimeout(0.5)
        while time.time() < end:
            try:
                line = self.f.readline()
            except socket.timeout:
                continue
            if not line:
                return
            try:
                msg = json.loads(line)
            except ValueError:
                continue
            if msg.get("event") == "head" and msg["data"].get("raw"):
                yield msg["data"]["raw"]


def live(d: Daemon) -> int:
    print("live head-tracking readout — Ctrl+C to stop\n")
    print("   " + "".join(f"axis{i}".rjust(9) for i in range(AXES)))
    last = 0.0
    count = 0
    for axes in d.samples(3600):
        count += 1
        now = time.time()
        if now - last < 0.1:      # readable refresh rate
            continue
        last = now
        print("\r   " + "".join(f"{v:9d}" for v in axes), end="", flush=True)
    print(f"\n{count} samples")
    return 0


def calibrate(d: Daemon) -> int:
    phases = [
        ("Hold STILL, looking straight ahead", 6),
        ("Turn your head LEFT and RIGHT, repeatedly", 7),
        ("Nod UP and DOWN, repeatedly", 7),
        ("Tilt your head toward each SHOULDER", 7),
    ]
    results = {}
    print("Calibration: follow each instruction while it is shown.\n")
    for title, seconds in phases:
        for n in (3, 2, 1):
            print(f"\r  next: {title} … starting in {n} ", end="", flush=True)
            time.sleep(1)
        print(f"\r  >>> {title}" + " " * 24, flush=True)
        rows = list(d.samples(seconds))
        results[title] = rows
        print(f"      captured {len(rows)} samples")

    baseline = results[phases[0][0]]
    if not baseline:
        print("\nno samples arrived — is head tracking supported on this model?")
        return 1

    def spread(rows, i):
        vals = [r[i] for r in rows]
        return max(vals) - min(vals) if vals else 0

    noise = [spread(baseline, i) for i in range(AXES)]
    print("\n=== response per axis, relative to resting noise ===")
    print(f"{'movement':40s}" + "".join(f"axis{i}".rjust(9) for i in range(AXES)))
    for title, _ in phases[1:]:
        rows = results[title]
        ratios = []
        for i in range(AXES):
            n = max(noise[i], 1)
            ratios.append(spread(rows, i) / n)
        best = max(range(AXES), key=lambda i: ratios[i])
        line = "".join(f"{ratios[i]:9.1f}" for i in range(AXES))
        print(f"{title[:40]:40s}{line}   -> axis{best}")
    print("\nA ratio near 1.0 means the axis did not respond to that "
          "movement.\nThe axis with the clearly highest ratio is the one "
          "that movement drives.")
    return 0


def hold(d: Daemon) -> int:
    """Distinguish rate sensors from absolute orientation.

    A gyroscope reads ~zero whenever the head is still, whatever direction
    it faces; an absolute orientation sensor holds a different steady value
    per pose. Comparing the MEAN of each axis while holding poses answers
    which we have — and therefore whether yaw is recoverable, which spatial
    audio depends on.
    """
    poses = [
        ("Face STRAIGHT ahead and hold still", 5),
        ("Turn head fully LEFT and hold still", 5),
        ("Turn head fully RIGHT and hold still", 5),
        ("Face straight, look UP and hold still", 5),
    ]
    means = {}
    print("Hold test: keep completely still during each pose.\n")
    for title, seconds in poses:
        for n in (3, 2, 1):
            print(f"\r  next: {title} … {n} ", end="", flush=True)
            time.sleep(1)
        print(f"\r  >>> {title}" + " " * 24, flush=True)
        rows = list(d.samples(seconds))
        if not rows:
            print("      no samples")
            continue
        # Drop the first second: the head is still settling.
        settled = rows[len(rows) // 5:]
        means[title] = [sum(r[i] for r in settled) / len(settled)
                        for i in range(AXES)]
        print(f"      {len(rows)} samples")

    if len(means) < 2:
        return 1
    print("\n=== mean value per axis while holding each pose ===")
    print(f"{'pose':40s}" + "".join(f"axis{i}".rjust(10) for i in range(AXES)))
    for title, vals in means.items():
        print(f"{title[:40]:40s}" + "".join(f"{v:10.0f}" for v in vals))

    base = means.get(poses[0][0])
    if base:
        print("\n=== difference from facing straight ahead ===")
        print(f"{'pose':40s}" + "".join(f"axis{i}".rjust(10) for i in range(AXES)))
        for title, vals in means.items():
            if title == poses[0][0]:
                continue
            print(f"{title[:40]:40s}"
                  + "".join(f"{vals[i] - base[i]:10.0f}" for i in range(AXES)))
        print("\nAxes near 0 for LEFT and RIGHT hold no yaw information "
              "(rate sensor).\nAxes with large, opposite values for LEFT vs "
              "RIGHT do — yaw is recoverable.")
    return 0


def scan(d: Daemon) -> int:
    """Search the whole sensor frame for a heading sensor.

    Only 12 of the frame's 58 payload bytes are identified, and none of them
    carry yaw. A gyroscope or quaternion could be present in another
    encoding — 32-bit integers or floats would be invisible to a 16-bit
    scan. This tries several interpretations of every offset and looks for
    the one signature that matters: strong response to TURNING, weak
    response to TILTING (which would just be the accelerometer again).
    """
    import struct

    phases = [("Sit STILL, looking straight ahead", 5),
              ("Turn your head LEFT and RIGHT, repeatedly", 8),
              ("Nod UP and DOWN, and tilt to your shoulders", 8)]
    caps = {}
    print("Frame scan — three phases, follow each instruction.\n")
    for title, seconds in phases:
        countdown(f"Next: {title}")
        print(f"  >>> {title}", flush=True)
        rows = [bytes.fromhex(r) for r in d.raw_samples(seconds)]
        caps[title] = rows
        print(f"      {len(rows)} frames")

    still, yaw, tilt = (caps[t] for t, _ in phases)
    if min(len(still), len(yaw), len(tilt)) < 30:
        print("\nnot enough frames captured")
        return 1
    size = min(len(f) for f in still + yaw + tilt)

    codecs = [
        ("int16le", 2, lambda b, o: struct.unpack_from("<h", b, o)[0]),
        ("int16be", 2, lambda b, o: struct.unpack_from(">h", b, o)[0]),
        ("int32le", 4, lambda b, o: struct.unpack_from("<i", b, o)[0]),
        ("float32le", 4, lambda b, o: struct.unpack_from("<f", b, o)[0]),
        ("float32be", 4, lambda b, o: struct.unpack_from(">f", b, o)[0]),
    ]

    def activity(frames, off, width, fn):
        vals = []
        for f in frames:
            if off + width > len(f):
                return None
            try:
                v = fn(f, off)
            except Exception:
                return None
            if v != v or abs(v) > 1e12:      # NaN / absurd -> not a number field
                return None
            vals.append(float(v))
        if not vals:
            return None
        return max(vals) - min(vals)

    results = []
    for name, width, fn in codecs:
        for off in range(12, size - width + 1):
            a_still = activity(still, off, width, fn)
            a_yaw = activity(yaw, off, width, fn)
            a_tilt = activity(tilt, off, width, fn)
            if None in (a_still, a_yaw, a_tilt) or a_yaw == 0:
                continue
            floor = max(a_still, 1e-9)
            yaw_gain = a_yaw / floor
            tilt_gain = a_tilt / floor
            # Wanted: reacts to turning, and reacts to turning MORE than to
            # tilting. The accelerometer does the opposite.
            if yaw_gain > 3 and yaw_gain > tilt_gain * 1.5:
                results.append((yaw_gain / max(tilt_gain, 0.1), yaw_gain,
                                tilt_gain, name, off))
    results.sort(reverse=True)

    print("\n=== fields that respond to TURNING more than to TILTING ===")
    if not results:
        print("  none found.\n")
        print("  Every field that reacts to head movement reacts at least as")
        print("  strongly to tilting, which is the accelerometer. On this")
        print("  firmware the frame carries no heading sensor.")
        return 1
    print(f"  {'encoding':10s} {'offset':>6s} {'turn gain':>10s} "
          f"{'tilt gain':>10s} {'ratio':>7s}")
    for ratio, yg, tg, name, off in results[:12]:
        print(f"  {name:10s} {off:6d} {yg:10.1f} {tg:10.1f} {ratio:7.1f}")
    print("\n  A real heading sensor shows a high turn gain and a ratio well")
    print("  above 1. Re-run to confirm a candidate is repeatable before")
    print("  trusting it.")
    return 0


def probe(d: Daemon, offset: int) -> int:
    """Classify one raw frame field: absolute heading, rate, or neither.

    Held poses separate the two. An absolute heading holds a distinct value
    per direction faced; a rate returns to its resting value the moment the
    head stops. Signed turns then check that opposite rotations behave
    oppositely, which noise never does.
    """
    import struct

    def val(fr):
        return struct.unpack_from("<h", fr, offset)[0]

    def grab(seconds):
        return [val(bytes.fromhex(r)) for r in d.raw_samples(seconds)]

    print(f"Probing int16le at frame offset {offset}.\n")
    poses = [("Face STRAIGHT ahead, hold still", 5),
             ("Turn fully LEFT and HOLD still", 5),
             ("Turn fully RIGHT and HOLD still", 5)]
    means, stable = {}, {}
    for title, secs in poses:
        countdown(f"Next: {title}")
        print(f"  >>> {title}", flush=True)
        rows = grab(secs)
        if len(rows) < 20:
            print("      too few frames"); return 1
        # Use only the last half — the first part still contains the
        # movement INTO the pose, whose transients would otherwise skew the
        # mean and make a rate sensor look like a heading.
        settled = rows[len(rows)//2:]
        means[title] = sum(settled)/len(settled)
        spread = max(settled) - min(settled)
        stable[title] = spread
        print(f"      mean {means[title]:+.1f}  spread {spread}"
              f"  (range {min(settled)} to {max(settled)})")

    base = means[poses[0][0]]
    dl = means[poses[1][0]] - base
    dr = means[poses[2][0]] - base
    print(f"\n  held LEFT  differs by {dl:+.1f}")
    print(f"  held RIGHT differs by {dr:+.1f}")
    # A heading must be STEADY while held: the offset has to dominate the
    # spread. A rate sensor spikes during the movement and settles back, so
    # its spread dwarfs any apparent offset.
    worst_spread = max(stable.values())
    steady = worst_spread < max(abs(dl), abs(dr))
    absolute = (abs(dl) > 30 and abs(dr) > 30 and (dl > 0) != (dr > 0)
                and steady)
    if not steady:
        print(f"  (values swing by up to {worst_spread} while held — too"
              f" unsteady to be a direction)")

    print()
    integrals = []
    for direction in ("LEFT", "RIGHT"):
        countdown(f"Next: face straight, then turn {direction} 90°")
        print(f"  >>> Turn {direction} 90°, smoothly, then stop", flush=True)
        rows = grab(6)
        rest = base
        total = sum((v - rest) * 0.04 for v in rows)
        integrals.append(total)
        print(f"      integral {total:+.0f}")
        countdown("Return to centre", 2); grab(1.5)

    opposite = (integrals[0] > 0) != (integrals[1] > 0) and \
        min(abs(i) for i in integrals) > 20

    print("\n=== verdict ===")
    if absolute:
        print("  ABSOLUTE HEADING. Held left and right give steady, opposite")
        print("  offsets — this field is a direction, not a rate. Yaw is")
        print("  directly readable and does not drift.")
    elif opposite:
        print("  ROTATION RATE. Turns integrate to opposite signs, so yaw can")
        print("  be integrated from this field (with drift correction).")
    else:
        print("  NEITHER. It reacts to turning but holds no direction and")
        print("  does not integrate consistently — not usable as heading.")
    return 0


YAW_OFFSET = 49  # the turn-rate field; see docs/PROTOCOL.md


def yaw_rate(frame_hex: str) -> int:
    import struct
    b = bytes.fromhex(frame_hex)
    return struct.unpack_from("<h", b, YAW_OFFSET)[0]


def scale_setup(d: Daemon, turns: int = 6) -> int:
    """Measure degrees-per-count from several deliberate 90 degree turns.

    Two turns were not enough — they disagreed by more than 2x. This takes
    the MEDIAN of many, alternating direction, and rejects any turn that
    disagrees badly with the rest, so one sloppy movement cannot set the
    scale.
    """
    countdown("First: sit STILL, looking straight ahead")
    print("  >>> Hold still", flush=True)
    rest = [yaw_rate(r) for r in d.raw_samples(5)]
    if len(rest) < 20:
        print("      no frames — is head tracking working?")
        return 1
    bias = sum(rest) / len(rest)
    # Use a robust spread, not the full range: this field shows occasional
    # spikes at rest, and range-based thresholds were rejecting real turns.
    dev = sorted(abs(v - bias) for v in rest)
    typical = dev[int(len(dev) * 0.9)]
    threshold = max(3 * typical, 60)
    print(f"      resting rate {bias:+.1f}, typical deviation {typical}, "
          f"movement threshold {threshold:.0f}")

    print(f"\n{turns} turns of exactly 90°, alternating direction.")
    print("Turn to a fixed landmark each time so the angle is consistent.\n")
    integrals = []
    for i in range(turns):
        direction = "LEFT" if i % 2 == 0 else "RIGHT"
        countdown(f"Face straight ahead, then turn {direction} 90°")
        print(f"  >>> Turn {direction} 90° smoothly, then STOP", flush=True)
        total, started, still_for = 0.0, False, 0.0
        prev = time.time()
        for r in d.raw_samples(10):
            now = time.time()
            dt = min(max(now - prev, 0.001), 0.5)
            prev = now
            v = yaw_rate(r) - bias
            if abs(v) > threshold:
                started, still_for = True, 0.0
                total += v * dt
            elif started:
                still_for += dt
                if still_for > 0.7:
                    break
        if started and abs(total) > 20:
            # Record the direction with the value: inferring it from list
            # position breaks as soon as a turn is discarded.
            integrals.append((direction, total))
            print(f"      integral {total:+.0f}")
        else:
            print("      discarded (no clear turn)")
        countdown("Return to centre", 2)
        list(d.raw_samples(1.2))

    if len(integrals) < 3:
        print("\nToo few usable turns to set a scale.")
        return 1

    # Each direction must be internally consistent in sign, and the two
    # directions must be opposite to each other.
    lefts = [v for d, v in integrals if d == "LEFT"]
    rights = [v for d, v in integrals if d == "RIGHT"]
    def one_sign(vals):
        return not vals or all(v > 0 for v in vals) or all(v < 0 for v in vals)
    signs_ok = one_sign(lefts) and one_sign(rights)
    if lefts and rights:
        signs_ok = signs_ok and (lefts[0] > 0) != (rights[0] > 0)

    mags = sorted(abs(v) for _, v in integrals)
    median = mags[len(mags) // 2]
    kept = [m for m in mags if 0.5 * median <= m <= 2 * median]
    dropped = len(mags) - len(kept)
    mean = sum(kept) / len(kept)
    scale = 90.0 / mean
    spread = (max(kept) - min(kept)) / mean

    print("\n=== result ===")
    print(f"  usable turns : {len(integrals)} "
          f"({len(lefts)} left, {len(rights)} right; "
          f"{dropped} rejected as outliers)")
    print(f"  median       : {median:.0f} count-seconds per 90°")
    print(f"  scale        : {scale:.4f} deg/s per count")
    print(f"  consistency  : ±{spread * 50:.0f}% across kept turns")
    if not signs_ok:
        print("\n  Left and right turns did not produce opposite signs —")
        print("  refusing to save a scale from that.")
        return 1
    if spread > 0.6:
        print("\n  Turns still disagree too much; try again, turning to the")
        print("  same landmark each time. Nothing saved.")
        return 1
    save_config({"yaw_offset": YAW_OFFSET, "yaw_scale": round(scale, 5),
                 "turns": len(integrals),
                 "measured_at": time.strftime("%Y-%m-%d %H:%M:%S")})
    return 0


def config_path() -> str:
    base = os.environ.get("XDG_CONFIG_HOME") or os.path.expanduser("~/.config")
    return os.path.join(base, "auricle", "headtrack.json")


def load_config() -> dict | None:
    try:
        with open(config_path()) as fh:
            cfg = json.load(fh)
        if isinstance(cfg.get("yaw_axis"), int) and cfg.get("yaw_scale"):
            return cfg
    except (OSError, ValueError):
        pass
    return None


def save_config(cfg: dict) -> None:
    path = config_path()
    os.makedirs(os.path.dirname(path), exist_ok=True)
    with open(path, "w") as fh:
        json.dump(cfg, fh, indent=2)
    print(f"\nsaved to {path}")


def countdown(message: str, seconds: int = 3) -> None:
    for n in range(seconds, 0, -1):
        print(f"\r  {message} … {n} ", end="", flush=True)
        time.sleep(1)
    print("\r" + " " * 70 + "\r", end="")


def collect(d: Daemon, seconds: float) -> list:
    return list(d.samples(seconds))


def measure_turn(d: Daemon, axis: int, bias: float, degrees: float,
                 direction: str) -> float | None:
    """Integrate the rate axis across one deliberate turn.

    Movement is detected rather than timed, so you can turn at your own
    pace: integration starts when the head begins moving and stops once it
    has been still again for a moment.
    """
    print(f"  >>> Turn your head {direction} about {degrees:.0f}° "
          f"— smoothly — then STOP and hold still", flush=True)
    total = 0.0
    started = False
    still_for = 0.0
    prev = time.time()
    deadline = time.time() + 12
    for axes in d.samples(12):
        now = time.time()
        dt = min(max(now - prev, 0.001), 0.5)
        prev = now
        rate = axes[axis] - bias
        moving = abs(rate) > 25
        if moving:
            started = True
            still_for = 0.0
            total += rate * dt
        elif started:
            still_for += dt
            if still_for > 0.8:
                break
        if now > deadline:
            break
    if not started or abs(total) < 1:
        print("      no clear movement detected")
        return None
    print(f"      integrated {total:+.0f} count-seconds")
    return total


class Fusion:
    """Mirror of internal/headtrack, for validating it against real heads.

    Tilt comes from gravity and is absolute. Heading is integrated from the
    rate axes, so it drifts and is pulled back to centre while still.
    """

    STILL_RATE = 120.0  # the turn-rate field is noisier than a clean gyro
    STILL_HOLD = 1.5
    RECENTER_PER_S = 0.35
    BIAS_BLEND = 0.02

    def __init__(self, yaw_scale: float = 0.193) -> None:
        self.yaw_scale = yaw_scale
        self.ref = None
        self.yaw = 0.0
        self.bias = 0.0
        self.still_for = 0.0

    def recenter(self) -> None:
        self.ref = None
        self.yaw = 0.0

    def update(self, axes, yaw_rate, dt=0.04):
        import math
        g = axes[3:6]
        n = math.sqrt(sum(v * v for v in g)) or 1.0
        g = [v / n for v in g]
        if self.ref is None:
            seed = [0.0, 0.0, 1.0]
            if abs(sum(a * b for a, b in zip(seed, g))) > 0.9:
                seed = [1.0, 0.0, 0.0]

            def cross(a, b):
                return [a[1] * b[2] - a[2] * b[1],
                        a[2] * b[0] - a[0] * b[2],
                        a[0] * b[1] - a[1] * b[0]]

            def unit(v):
                m = math.sqrt(sum(x * x for x in v)) or 1.0
                return [x / m for x in v]

            self.ref = g
            self.east = unit(cross(g, seed))
            self.north = unit(cross(g, self.east))

        # Stillness comes from the turn rate itself: the decoded axes carry
        # no rotation signal and cannot tell whether the head is moving.
        rate = yaw_rate - self.bias
        still = abs(rate) < self.STILL_RATE
        if still:
            self.still_for += dt
            self.bias += (yaw_rate - self.bias) * self.BIAS_BLEND
        else:
            self.still_for = 0.0
            self.yaw += rate * self.yaw_scale * dt
        if still and self.still_for > self.STILL_HOLD:
            self.yaw *= max(0.0, 1 - self.RECENTER_PER_S * dt)

        def ang(basis):
            d = max(-1.0, min(1.0, sum(a * b for a, b in zip(g, basis))))
            return math.degrees(math.asin(d))

        return ang(self.north), ang(self.east), self.yaw, still


def orientation(d: Daemon, yaw_scale: float) -> int:
    import struct
    print("Live orientation — Ctrl+C to stop.")
    print("Tilt is absolute (gravity). Heading is integrated from the")
    print("turn-rate field, so it drifts and eases back to centre when you")
    print("hold still.\n")
    f = Fusion(yaw_scale=yaw_scale)
    last = 0.0
    prev = time.time()
    for raw in d.raw_samples(3600):
        frame = bytes.fromhex(raw)
        axes = list(struct.unpack_from("<6h", frame, 61))
        rate = struct.unpack_from("<h", frame, YAW_OFFSET)[0]
        now = time.time()
        pitch, roll, yaw, still = f.update(
            axes, rate, min(max(now - prev, 0.001), 1))
        prev = now
        if now - last < 0.08:
            continue
        last = now
        print(f"\r  pitch {pitch:7.1f}°   roll {roll:7.1f}°   "
              f"heading {yaw:7.1f}°   {'still ' if still else 'moving'}",
              end="", flush=True)
    return 0


def main() -> int:
    ap = argparse.ArgumentParser()
    ap.add_argument("--calibrate", action="store_true",
                    help="run the guided axis-mapping sequence")
    ap.add_argument("--hold", action="store_true",
                    help="test whether the axes carry absolute orientation")
    ap.add_argument("--setup", action="store_true",
                    help="re-measure the turn-rate scale")
    ap.add_argument("--live", action="store_true",
                    help="raw axis readout, no fusion")
    ap.add_argument("--scan", action="store_true",
                    help="search the whole frame for a heading sensor")
    ap.add_argument("--probe", type=int, metavar="OFFSET",
                    help="classify one raw int16le field (e.g. --probe 49)")
    ap.add_argument("--scale", action="store_true",
                    help="measure degrees-per-count from repeated 90° turns")
    ap.add_argument("--yaw-scale", type=float, help="override deg/s per count")
    args = ap.parse_args()

    d = Daemon()
    address = d.connected_address()
    d.call("set_head_tracking", {"address": address, "enabled": True})
    try:
        if args.scale:
            return scale_setup(d)
        if args.probe is not None:
            return probe(d, args.probe)
        if args.scan:
            return scan(d)
        if args.live:
            return live(d)
        if args.hold:
            return hold(d)
        if args.calibrate:
            return calibrate(d)

        # Default: get the user to a working readout without them having to
        # know which axis or scale to pass. Calibrate once, then show it.
        cfg = None if args.setup else load_config()
        if cfg is None or not cfg.get("yaw_offset"):
            print("No calibration yet — measuring the turn-rate scale.\n")
            if scale_setup(d) != 0:
                return 1
            cfg = load_config() or {}
            countdown("Calibrated — starting the live view", 2)
        else:
            print(f"using saved calibration: {cfg['yaw_scale']} deg/s per "
                  f"count at offset {cfg['yaw_offset']}")
            print("(re-run with --setup to measure again)\n")
        scale = args.yaw_scale or cfg.get("yaw_scale", 0.193)
        return orientation(d, scale)
    except KeyboardInterrupt:
        print()
        return 0
    finally:
        try:
            d.call("set_head_tracking", {"address": address, "enabled": False})
            print("head tracking disabled")
        except Exception:
            pass


if __name__ == "__main__":
    sys.exit(main())
