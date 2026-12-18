# Product artwork · M6/M7

**Implemented.** The GPUI scene uses original procedural geometry, packaged as
transparent WebP atlases for five earbud shapes and one over-ear image.
Source and renders are MIT-licensed with Auricle.
No third-party meshes, image cutouts or brand artwork are embedded. The general
dimensions follow [Apple's size specifications](https://www.apple.com/airpods-pro/specs/).
The shape, optical materials, positions of vents and sockets are approximations.
The [catalogue](../../internal/airpods/models.json) selects a shape independently
of custom names. Generations and revisions with similar shells share artwork.

| Artwork | Products | Seat offset in renderer units |
|---|---|---|
| classic | AirPods 1 and 2 | 9.40 |
| open3 | AirPods 3 | 14.1 |
| open | Both AirPods 4 and both AirPods 5 variants | 13.0 |
| pro | AirPods Pro 1 and both Pro 2 variants | 16.4 |
| pro3 | AirPods Pro 3 | 16.95 |
| max | AirPods Max 1 and 2 | Single headset, silver finish |

![Six artwork families in the desktop simulator](media/models.png)

The Max render uses a single three-quarter view. Both cups pivot toward the
listener at the arm attachments before the entire headset turns. The near cup
shows its aluminium exterior and crown, the far cup its cushion and driver
mesh. The Max has no case or extraction animation. The front and side views
in [Apple’s Max specifications](https://www.apple.com/airpods-max/specs/)
and [the AirPods guide](https://support.apple.com/guide/airpods/which-airpods-do-i-have-dev1ffaae000/web)
serve as visual references.

The open profiles have recessed grilles. The [long-stem pair](https://support.apple.com/en-us/111856)
uses an offset stem with a curved neck, a tapered housing, a recessed mesh
and a polished contact ring. The exposed views show the left ear in profile
and the right grille head-on, following [Apple’s product views](https://www.apple.com/newsroom/2019/03/airpods-the-worlds-most-popular-wireless-headphones-are-getting-even-better/).
The charging channels flare to clear the bend. [AirPods 3](https://support.apple.com/en-us/111863) have a
microphone in the side recess, and [AirPods 4](https://support.apple.com/en-us/121203)
and [AirPods 5](https://www.apple.com/airpods-5/specs/) have a curved upper
vent and two separate contacts. The profiles use normalized dimensions.
Only Pro 3 uses the original millimetre scale.

## Renderer

From the repository root, with a C++17 compiler, OpenMP and libwebp headers:

```sh
g++ -std=c++17 -Wall -Wextra -O3 -fopenmp scripts/render-product.cpp -lwebp -o /tmp/auricle-render
/tmp/auricle-render
```

An optional first argument changes the output directory. Density defaults to eight
pixels per unit and supersampling to three per axis. The offline renderer traces
signed distance fields with an orthographic camera, soft-box
reflections, ambient occlusion and separate depth layers for the lips of the
charging wells and the rotating lid. The hinge pivots through 108 degrees.
The shell follows an oblique acoustic axis. An asymmetric blend carries the
outside curve into the stem while preserving an undercut on the inside.
On Pro models, the silicone skirt has a rolled edge and a recessed bore. The microphone
mesh, sensor, charging contacts and letter markings rotate with each ear.
The case openings and lid masks share the seated ear's axes and offset.

Tiles extend 12 units above the ear origin. Long stems use 44-unit tiles
with 32 units below the origin. All other earbuds use 36-unit tiles with
24 units below. Keep the sizes and seat offsets synchronized with
`Layout` and the stage in `desktop/src/product.rs`. The renderer
rejects a tile if coverage reaches its border. For each side, frames 6–11
show the exposed ear. The renderer checks that the acoustic axis stays
within 60 degrees of the camera direction in those views. The turn in
`Model::local` is a world-to-object transform, so its yaw becomes more
negative as the tips turn toward the viewer.

The client uses GPUI's cached async image loader and clipped GPU sprites.
Case tiles are 66 × 36 units (body, front, shadow). The lid has 30 orientations
plus 10 foreground masks in a 4 × 10 grid at 75% density. The ear atlas has
12 orientations on each side in a 4 × 6 grid. Each loaded earbud set uses about
21 MiB (25 MiB for the long stems) of decoded RGBA before GPU storage and cache overhead. This approach avoids a
second real-time renderer, an additional runtime graphics backend and idle
redraws. The viewing angle is fixed and angular highlights are quantized.
It does not support freely orbiting the device, full scene interreflections
or continuous mesh collision checks.

## Presentation

The caller owns timing, springs and reduced motion. Each ear travels vertically
before moving outwards, then turns further and lifts when worn. The LED is
a UI status cue (none, amber or green). A large neutral pair without the case
is available for uncertain placement. Never derive physical left/right or lid
state from the artwork.

Checked [the assembled scene](media/pods.png), [the exposed pair](media/long.png)
and the [opening and extraction sequence](media/motion.mp4) in GPUI. The Rust
trajectory test samples the stem clearance and vertical bounds at 101 positions
with three wear values. Physical monitor transitions remain unverified.
