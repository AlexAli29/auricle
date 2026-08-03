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
import math
import sys
from pathlib import Path

MIXER_INPUTS = 8

# Virtual loudspeaker positions for stereo content, degrees from straight
# ahead, positive to the left. +/-30 is the standard stereo triangle: wide
# enough to give an image, narrow enough to stay plausible.
SPEAKERS = {"L": 30.0, "R": -30.0}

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


def fan_tree(root: str, targets: list[str],
             prefix: str) -> tuple[list[str], list[str]]:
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

    groups = [targets[i:i + MIXER_INPUTS]
              for i in range(0, len(targets), MIXER_INPUTS)]
    # Recurse so the branch layer itself never exceeds the bound either.
    branches: list[str] = []
    for i, group in enumerate(groups):
        name = f"{prefix}b{i}"
        nodes.append(f'          {{ type = builtin name = {name} label = copy }}')
        branches.append(name)
        for t in group:
            links.append(f'          {{ output = "{name}:Out" input = "{t}" }}')

    up_nodes, up_links = fan_tree(root, [f"{b}:In" for b in branches],
                                  prefix + "u")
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
            nodes.append(f'          {{ type = builtin name = {name} label = mixer }}')
            for slot, src in enumerate(chunk, start=1):
                links.append(
                    f'          {{ output = "{src}:Out" input = "{name}:In {slot}" }}'
                )
            nxt.append(name)
        current = nxt
        level += 1

    return nodes, links, current[0]


def build(bank: Path, azimuths: list[int], loglevel: int) -> str:
    nodes = [
        '          { type = builtin name = fanL label = copy }',
        '          { type = builtin name = fanR label = copy }',
    ]
    links: list[str] = []
    left_srcs: list[str] = []
    right_srcs: list[str] = []

    for az in azimuths:
        mix = f"m{az:03d}"
        cl, cr = f"c{az:03d}l", f"c{az:03d}r"
        wav = bank / f"{az:03d}.wav"
        if not wav.is_file():
            sys.exit(f"missing {wav} -- run scripts/build-hrir-bank.py")

        nodes.append(f'          {{ type = builtin name = {mix} label = mixer }}')
        # channel 0/1 pick the two ears out of the stereo response file.
        for node, ch in ((cl, 0), (cr, 1)):
            nodes.append(
                f'          {{ type = builtin name = {node} label = convolver '
                f'config = {{ filename = "{wav}" channel = {ch} }} }}'
            )

        links += [
            f'          {{ output = "{mix}:Out" input = "{cl}:In" }}',
            f'          {{ output = "{mix}:Out" input = "{cr}:In" }}',
        ]
        left_srcs.append(cl)
        right_srcs.append(cr)

    # Each input channel reaches every direction's mixer, through a tree so
    # no single output port carries too many links.
    for fan, slot, tag in (("fanL", 1, "l"), ("fanR", 2, "r")):
        fn, fl = fan_tree(fan, [f"m{az:03d}:In {slot}" for az in azimuths], tag)
        nodes += fn
        links += fl

    ln, ll, lroot = tree(left_srcs, "L")
    rn, rl, rroot = tree(right_srcs, "R")
    nodes += ln + rn
    links += ll + rl

    # Start with the stage un-rotated so the sink is usable before the
    # daemon ever writes a gain: silence would look like a broken sink.
    controls: list[str] = []
    for az in azimuths:
        for slot, speaker in enumerate(("L", "R"), start=1):
            g = initial_gain(az, SPEAKERS[speaker], azimuths)
            if g:
                controls.append(f'          "m{az:03d}:Gain {slot}" = {g:.6f}')

    graph = "\n".join([
        "      filter.graph = {",
        "        nodes = [",
        *nodes,
        "        ]",
        "        links = [",
        *links,
        "        ]",
        "        inputs  = [ \"fanL:In\" \"fanR:In\" ]",
        f'        outputs = [ "{lroot}:Out" "{rroot}:Out" ]',
        "      }",
    ])

    module = "\n".join([
        "    { name = libpipewire-module-filter-chain",
        "      args = {",
        '        node.name        = "auricle_spatial"',
        '        node.description = "Auricle Spatial Audio"',
        '        media.name       = "Auricle Spatial Audio"',
        "        audio.channels   = 2",
        "        audio.position   = [ FL FR ]",
        graph,
        "        capture.props = {",
        '          node.name   = "auricle_spatial"',
        '          media.class = "Audio/Sink"',
        # Advertise stereo in/out so applications see an ordinary sink.
        "          audio.channels = 2",
        "          audio.position = [ FL FR ]",
        "        }",
        "        playback.props = {",
        '          node.name    = "auricle_spatial_out"',
        # passive so it does not itself keep the graph running when idle
        "          node.passive = true",
        "          audio.channels = 2",
        "          audio.position = [ FL FR ]",
        "        }",
        "      }",
        "    }",
    ])

    controls_note = "\n".join(controls)
    return (BASE % {"loglevel": loglevel}) + module + "\n]\n" + (
        f"\n# initial gains (daemon overwrites these at runtime):\n"
        f"# {len(controls)} non-zero of {len(azimuths) * 2}\n"
        if controls_note else ""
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
    ap.add_argument("--bank", help="HRIR bank directory")
    ap.add_argument("--out", help="where to write the graph config")
    ap.add_argument("--directions", type=int,
                    help="use this many evenly spaced directions from the "
                         "bank instead of all of them, trading smoothness "
                         "for CPU")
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

    conf = build(bank, azimuths, args.loglevel)
    out.parent.mkdir(parents=True, exist_ok=True)
    out.write_text(conf)

    convolvers = len(azimuths) * 2
    print(f"bank       : {len(have)} directions in {bank}")
    print(f"graph      : {len(azimuths)} directions every "
          f"{360 // len(azimuths)}deg")
    print(f"convolvers : {convolvers}")
    print(f"written    : {out}")
    print(f"\ntry it     : pipewire -c {out}")
    return 0


if __name__ == "__main__":
    sys.exit(main())
