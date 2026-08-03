# Device artwork

## What ships by default

Auricle draws its device images **procedurally** (`ui/auricle_ui/device_art.py`)
— gradient-shaded, blur-lit vector art rendered by GSK at any scale, in both
themes, with animation: the case lid springs open when the case wakes up,
buds rise out when you take them from the case, settle back when stowed,
fade when a bud disconnects, and the whole scene dims while disconnected.

Why not photoreal renders out of the box:

- **Apple's own imagery** (marketing renders, the USDZ AR models on
  apple.com) is copyrighted and cannot be redistributed in this project.
- **Community 3D models** (Sketchfab etc.) each carry their own license.
  Many are "Standard" (no redistribution) or CC-BY-NC; bundling one in a
  MIT-licensed app is only possible for genuinely permissive uploads, with
  attribution shipped alongside. That's a per-asset legal decision, so the
  app doesn't hard-depend on any.

## Plugging in photoreal sprites

When a sprite set exists for a variant, the widget switches to a photo
state machine — closed case ⇄ open case with buds ⇄ floating buds — with
crossfades and spring rise/settle transitions driven by the same live
state. The UI looks for PNG sprite sets at:

```
$XDG_DATA_HOME/auricle/art/<variant>/     (~/.local/share/auricle/art/…)
$XDG_DATA_DIRS/auricle/art/<variant>/     (/usr/share/auricle/art/…)
```

where `<variant>` is `pro`, `classic_long`, `classic_short`, or `max`.
A set contains transparent-background, front-view PNGs:

| file | content | required |
|---|---|---|
| `device.png` | whole-device hero (headphones) | alone activates a set |
| `bud.png` | one bud (mirrored for the right side) | yes* |
| `bud-left.png` / `bud-right.png` | dedicated per-side buds (preferred over mirroring) | optional |
| `case-open.png` | open case with buds stowed inside | yes* |
| `case-one.png` | open case with one bud inside (used for the "one bud out" scene) | optional |
| `case-closed.png` | closed case | yes* |
| `buds-pair.png` | both buds composed together | optional |

\* unless `device.png` is provided (single-image sets suit over-ear
models). Any aspect ratio works — images are auto-fitted. Restart the app
after installing sprites.

## Importing rendered frames (AI renders, photos)

`scripts/import-hero-frames.py` normalizes source frames into sprites:
auto-crop, edge feathering, and optional background keying for frames that
were rendered on a studio backdrop:

```sh
python3 scripts/import-hero-frames.py \
    --src frame.png --out ~/.local/share/auricle/art/pro/bud.png \
    [--key --key-mode dark --erode 2]
```

- Frames with a real **alpha channel** import losslessly — this is by far
  the best input. When generating renders with an AI image tool, ask for a
  **transparent background**.
- `--key --key-mode dark` handles a white product on a *darker* studio
  backdrop (flood fill from the borders below a luminance gate, plus a
  bloom pass for the glow around the product; `--erode N` shaves
  contaminated edge pixels).
- A white product on a **white/near-white backdrop cannot be keyed
  reliably** — regenerate such frames with a transparent background
  instead.

## Baking sprites with Blender

`scripts/bake-sprites.py` renders a `.glb/.gltf/.obj/.fbx` into a correctly
framed sprite with studio lighting and a transparent background:

```sh
blender --background --python scripts/bake-sprites.py -- \
    --model left-bud.glb --name bud \
    --out ~/.local/share/auricle/art/pro
```

Adjust `--yaw/--pitch` so the bud faces the camera the way the procedural
art does (ear tip toward the left). Repeat with `--name case-body` /
`--name case-lid` if the model includes the case.

**Licensing checklist before you bake someone's model**: the model page
must permit redistribution of derived renders (CC0, CC-BY, CC-BY-SA);
for CC-BY, ship the attribution (e.g. in this file and the About dialog);
"Sketchfab Standard License" and CC-…-NC models are **not** suitable for
inclusion in this repository.
