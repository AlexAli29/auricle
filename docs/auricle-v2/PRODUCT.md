# Product artwork · M6/M7

**Implemented.** The GPUI scene uses original procedural geometry, packaged as
three transparent WebP atlases. Source and renders are MIT-licensed with Auricle.
No third-party meshes, image cutouts or brand artwork are embedded. The general
dimensions follow [Apple's size specifications](https://www.apple.com/airpods-pro/specs/).
The shape, optical materials, positions of vents and sockets are approximations.
This illustration approximates Pro 3. Its proportions and details were checked
against the [product views](https://www.apple.com/airpods-pro/).

## Renderer

From the repository root, with a C++17 compiler, OpenMP and libwebp headers:

```sh
g++ -std=c++17 -Wall -Wextra -O3 -fopenmp scripts/render-product.cpp -lwebp -o /tmp/auricle-render
/tmp/auricle-render
```

An optional first argument changes the output directory. Density defaults to eight
pixels per mm and supersampling to three per axis. The offline renderer traces
signed distance fields, with a ten-degree orthographic camera, soft-box
reflections, ambient occlusion and separate depth layers for the lips of the
charging wells and the rotating lid. The hinge pivots through 108 degrees.
The shell follows an oblique acoustic axis. An asymmetric blend carries the
outside curve into the stem while preserving an undercut on the inside.
The silicone skirt has a rolled edge and a recessed bore. The microphone
mesh, sensor, charging contacts and letter markings rotate with each ear.
The case openings and lid masks share the seated ear's axes and offset.

The two seat centres are 16.95 mm from the case centre. Each 36 mm ear
tile extends 12 mm above its local origin and 24 mm below it. Keep these
numbers synchronized with SEAT_X and EAR_OFFSET in product.rs. The renderer
rejects a tile if coverage reaches its border.

The client uses GPUI's cached async image loader and clipped GPU sprites.
Case tiles are 66 × 36 mm (body, front, shadow). The lid has 30 orientations
plus 10 foreground masks in a 4 × 10 grid at 75% density. The ear atlas has
12 orientations on each side in a 4 × 6 grid. Together these use about 21 MiB
decoded RGBA before GPU storage and cache overhead. This approach avoids a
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
trajectory test samples the stem clearance and upper bound at 101 positions
with three wear values. Physical monitor transitions remain unverified.
