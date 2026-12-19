# Device artwork

## What ships by default

The [native GPUI renderer](auricle-v2/PRODUCT.md) uses Auricle's own indexed
meshes and studio lighting. The GTK client ships matching stills in
`auricle_ui/products` for the hero and battery rings. Its existing GSK
drawing path remains available when a set cannot be loaded. Run
`python scripts/product-stills.py` after updating the geometry. This also
refreshes the transparent views used by the landing page.

The original SVG mark lives in `data/icons/dev.auricle.Auricle.svg`.
Run `make icons` to regenerate the desktop, tray and web sizes using
librsvg and ImageMagick. Rebuild both executables after changing the mark.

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
