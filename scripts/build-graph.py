#!/usr/bin/env python3
"""Generate the PipeWire filter graph for the spatial renderer.

Shape of the graph
------------------
Head tracking has to rotate the stage continuously, but a loaded filter
graph's impulse responses are fixed -- only control values can change. So
every direction in the HRIR bank gets its own convolver pair, and steering
is done entirely with mixer gains:

    FL --> fanL --.
                   >-- mix[d] --> conv[d]L --> sumL --> left ear
    FR --> fanR --'            \\- conv[d]R --> sumR --> right ear

`mix[d]` decides how much of each input channel is heard from direction d.
Its two gains are the only things the daemon writes at runtime, and they
are what a head turn moves.

Putting the mixer BEFORE the convolvers rather than gain-mixing their
outputs halves the convolver count: convolution is linear, so scaling the
input is the same as scaling the output, and one mixed signal per direction
feeds both ears. That is 2 convolvers per direction instead of 4.

Each direction keeps its own measured response, so its interaural delay is
exact. That matters -- deriving direction from a smooth function of angle
instead was tried and failed badly (see scripts/build-decoder.py).

Only the directions bracketing each virtual speaker carry signal at any
moment; the rest convolve silence. That is wasted work in principle, but a
static graph is the constraint, and measured cost is low enough not to care.

The `mixer` builtin accepts at most 8 inputs ("Gain 1".."Gain 8"), so the
per-ear sum is a two-level tree rather than one wide node.
"""

from __future__ import annotations

import argparse
import json
import sys
from pathlib import Path

MIXER_INPUTS = 8

# The channel order must also match spatial.Speakers in the daemon.
FRONT = [("FL", 30), ("FR", -30)]
CENTER = [("FC", 0), ("LFE", None)]
LAYOUTS = {
    "stereo": FRONT,
    "5.1": FRONT + CENTER + [("RL", 110), ("RR", -110)],
    "7.1": FRONT + CENTER + [("RL", 150), ("RR", -150), ("SL", 90), ("SR", -90)],
}

BASE = """context.properties = {
    log.level = %(loglevel)d
}
context.spa-libs = {
    audio.convert.* = audioconvert/libspa-audioconvert
    support.*       = support/libspa-support
}
context.modules = [
    { name = libpipewire-module-rt          flags = [ ifexists nofail ] }
    { name = libpipewire-module-protocol-native }
    { name = libpipewire-module-client-node }
    { name = libpipewire-module-adapter }
"""


def fan_tree(root: str, targets: list[str], prefix: str) -> tuple[list[str], list[str]]:
    """Fan one signal out to many input ports through a tree of `copy` nodes.

    Linking a single output port to many inputs corrupts the heap in
    PipeWire 1.0.5's filter-chain: 12 directions load fine, 24 aborts with
    "malloc(): corrupted top size" before the sink appears. Keeping the
    links per output port within the same bound the `mixer` builtin uses
    for its own ports avoids it.

    This is a workaround for a module bug, not a design preference -- if a
    later PipeWire handles wide fan-out, this tree can collapse to direct
    links with no other change.
    """
    nodes: list[str] = []
    links: list[str] = []

    if len(targets) <= MIXER_INPUTS:
        for t in targets:
            links.append(f'          {{ output = "{root}:Out" input = "{t}" }}')
        return nodes, links

    groups = [
        targets[i : i + MIXER_INPUTS] for i in range(0, len(targets), MIXER_INPUTS)
    ]
    # Recurse so the branch layer itself never exceeds the bound either.
    branches: list[str] = []
    for i, group in enumerate(groups):
        name = f"{prefix}b{i}"
        nodes.append(f"          {{ type = builtin name = {name} label = copy }}")
        branches.append(name)
        for t in group:
            links.append(f'          {{ output = "{name}:Out" input = "{t}" }}')

    up_nodes, up_links = fan_tree(root, [f"{b}:In" for b in branches], prefix + "u")
    return nodes + up_nodes, links + up_links


def tree(names: list[str], ear: str) -> tuple[list[str], list[str], str]:
    """Build a mixer tree summing many signals into one.

    Returns (node definitions, link definitions, name of the root node).
    """
    nodes: list[str] = []
    links: list[str] = []
    level = 0
    current = names

    while len(current) > 1:
        nxt: list[str] = []
        for i in range(0, len(current), MIXER_INPUTS):
            chunk = current[i : i + MIXER_INPUTS]
            name = f"sum{ear}{level}_{i // MIXER_INPUTS}"
            nodes.append(f"          {{ type = builtin name = {name} label = mixer }}")
            for slot, src in enumerate(chunk, start=1):
                links.append(
                    f'          {{ output = "{src}:Out" input = "{name}:In {slot}" }}'
                )
            nxt.append(name)
        current = nxt
        level += 1

    return nodes, links, current[0]


def build(
    bank: Path, azimuths: list[int], loglevel: int, layout="stereo", target="", eq=False
) -> str:
    channels = LAYOUTS[layout]
    nodes, links = [], []
    sources = {"L": [], "R": []}
    for az in azimuths:
        mix = f"m{az:03d}"
        wav = bank / f"{az:03d}.wav"
        if not wav.is_file():
            sys.exit(f"missing {wav} -- run scripts/build-hrir-bank.py")
        # The mixer defaults to unity on every input. Explicitly silence
        # unused directions before a client can connect to the node.
        controls = " ".join(
            f'"Gain {slot}" = {initial_gain(az, angle, azimuths):.6f}'
            for slot, (_, angle) in enumerate(channels, 1)
            if angle is not None
        )
        nodes.append(
            f"          {{ type = builtin name = {mix} label = mixer "
            f"control = {{ {controls} }} }}"
        )
        for ch, ear in enumerate(("L", "R")):
            node = f"c{az:03d}{ear}"
            nodes.append(
                f"          {{ type = builtin name = {node} label = convolver "
                f"config = {{ filename = {json.dumps(str(wav), ensure_ascii=False)} "
                f"blocksize = 128 tailsize = 512 channel = {ch} }} }}"
            )
            links.append(f'          {{ output = "{mix}:Out" input = "{node}:In" }}')
            sources[ear].append(node)

    for slot, (channel, angle) in enumerate(channels, 1):
        fan = f"fan{channel}"
        nodes.append(f"          {{ type = builtin name = {fan} label = copy }}")
        targets = (
            [f"m{az:03d}:In {slot}" for az in azimuths] if angle is not None else []
        )
        for ear in ("L", "R"):
            if channel in ("FC", "LFE") or channel.endswith(ear):
                targets.append(f"dry{ear}:In {slot}")
            if channel == "LFE":
                targets.append(f"bass{ear}:In")
        fn, fl = fan_tree(fan, targets, channel)
        nodes += fn
        links += fl

    # The bypass downmix and non-directional LFE share the 128-sample
    # reference delay applied to the compensated binaural impulse responses.
    for ear in ("L", "R"):
        sn, sl, root = tree(sources[ear], ear)
        nodes += sn
        links += sl
        dry = " ".join(
            f'"Gain {i}" = {1 if ch in ("FL", "FR") else 0.7071}'
            for i, (ch, _) in enumerate(channels, 1)
        )
        nodes += [
            f"          {{ type = builtin name = dry{ear} label = mixer control = {{ {dry} }} }}",
            (
                f"          {{ type = builtin name = align{ear} label = convolver "
                'config = { filename = "/dirac" delay = 128 blocksize = 128 } }'
            ),
            (
                f"          {{ type = builtin name = blend{ear} label = mixer "
                'control = { "Gain 1" = 1.0 "Gain 2" = 0.0 "Gain 3" = 0.7071 } }'
            ),
        ]
        links += [
            f'          {{ output = "dry{ear}:Out" input = "align{ear}:In" }}',
            f'          {{ output = "{root}:Out" input = "blend{ear}:In 1" }}',
            f'          {{ output = "align{ear}:Out" input = "blend{ear}:In 2" }}',
        ]
        if layout != "stereo":
            nodes.append(
                f"          {{ type = builtin name = bass{ear} label = convolver "
                'config = { filename = "/dirac" delay = 128 blocksize = 128 } }'
            )
            links.append(
                f'          {{ output = "bass{ear}:Out" input = "blend{ear}:In 3" }}'
            )

    # Flat mode keeps the original output path byte-for-byte identical.
    outputs = []
    for ear in ("L", "R"):
        last = f"blend{ear}"
        if eq:
            for index, freq in enumerate((100, 1000, 8000)):
                name = f"eq{ear}{index}"
                nodes.append(
                    f"          {{ type = builtin name = {name} label = bq_peaking "
                    f'control = {{ "Freq" = {freq}.0 "Q" = 1.0 "Gain" = 0.0 }} }}'
                )
                links.append(
                    f'          {{ output = "{last}:Out" input = "{name}:In" }}'
                )
                last = name
        outputs.append(f'"{last}:Out"')

    route = []
    if target:
        route = [
            f"          target.object = {json.dumps(target)}",
            "          node.dont-fallback = true",
            "          node.follow-default-target = false",
            "          node.linger = true",
        ]
    positions = " ".join(ch for ch, _ in channels)
    inputs = " ".join(f'"fan{ch}:In"' for ch, _ in channels)
    return (BASE % {"loglevel": loglevel}) + "\n".join(
        [
            "    { name = libpipewire-module-filter-chain",
            "      args = {",
            '        node.name        = "auricle_spatial"',
            '        node.description = "Auricle Spatial Audio"',
            '        media.name       = "Auricle Spatial Audio"',
            '        node.latency     = "128/48000"',
            "        filter.graph = {",
            "          nodes = [",
            *nodes,
            "          ]",
            "          links = [",
            *links,
            "          ]",
            f"          inputs  = [ {inputs} ]",
            "          outputs = [ " + " ".join(outputs) + " ]",
            "        }",
            "        capture.props = {",
            '          node.name   = "auricle_spatial"',
            '          media.class = "Audio/Sink"',
            f"          audio.channels = {len(channels)}",
            f"          audio.position = [ {positions} ]",
            "        }",
            "        playback.props = {",
            '          node.name    = "auricle_spatial_out"',
            *route,
            "          node.passive = true",
            "          audio.channels = 2",
            "          audio.position = [ FL FR ]",
            "        }",
            "      }",
            "    }",
            "]",
            "",
        ]
    )


def initial_gain(az: float, speaker_az: float, azimuths: list[int]) -> float:
    """Crossfade weight of bank direction `az` for a speaker at `speaker_az`.

    Amplitude panning between the two bracketing bank directions. The
    daemon computes the same thing for the rotated angle -- keep them in
    step (internal/spatial).
    """
    step = 360 / len(azimuths)
    delta = (speaker_az - az + 180) % 360 - 180
    if abs(delta) >= step:
        return 0.0
    return 1.0 - abs(delta) / step


def main() -> int:
    ap = argparse.ArgumentParser(description=__doc__.splitlines()[0])
    ap.add_argument("--eq", action="store_true", help="include three runtime EQ bands")
    ap.add_argument("--target", default="", help="output node name")
    ap.add_argument("--layout", choices=LAYOUTS, default="stereo")
    ap.add_argument("--bank", help="HRIR bank directory")
    ap.add_argument("--out", help="where to write the graph config")
    ap.add_argument(
        "--directions",
        type=int,
        help="use this many evenly spaced directions from the "
        "bank instead of all of them, trading smoothness "
        "for CPU",
    )
    ap.add_argument("--loglevel", type=int, default=2)
    args = ap.parse_args()

    bank = Path(args.bank) if args.bank else Path.home() / ".local/share/auricle/hrir"
    out = Path(args.out) if args.out else Path.home() / ".config/auricle/spatial.conf"

    have = sorted(int(p.stem) for p in bank.glob("*.wav") if p.stem.isdigit())
    if not have:
        sys.exit(f"no HRIR bank in {bank} -- run scripts/build-hrir-bank.py first")

    azimuths = have
    if args.directions:
        n = args.directions
        if n < 4:
            sys.exit(f"--directions needs at least 4, got {n}")
        if n > len(have) or len(have) % n:
            sys.exit(
                f"--directions {n} must divide the bank's {len(have)} "
                f"directions evenly so the spacing stays uniform"
            )
        stride = len(have) // n
        azimuths = have[::stride]

    conf = build(bank, azimuths, args.loglevel, args.layout, args.target, args.eq)
    out.parent.mkdir(parents=True, exist_ok=True)
    tmp = out.with_suffix(".tmp")
    tmp.write_text(conf)
    tmp.replace(out)

    convolvers = len(azimuths) * 2
    print(f"bank       : {len(have)} directions in {bank}")
    print(f"graph      : {len(azimuths)} directions every {360 // len(azimuths)}deg")
    print(f"convolvers : {convolvers}")
    print(f"written    : {out}")
    print(f"\ntry it     : pipewire -c {out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
