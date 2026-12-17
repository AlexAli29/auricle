# Product artwork · M6/M7

**Implemented.** The GPUI scene uses original procedural geometry, packaged as
three transparent WebP atlases. Source and renders are MIT-licensed with Auricle.
No third-party meshes, image cutouts or brand artwork are embedded. The general
dimensions follow [Apple's size specifications](https://www.apple.com/airpods-pro/specs/).
The shape, optical materials, positions of vents and sockets are approximations.
It is a Pro 3 illustration, not an engineering model or a representation of every
AirPods model.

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
Each ear has its own world-space lighting, tapered stem, contacts, mesh,
side marking and hollow silicone tip.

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

Checked offline composites of closed, partial, fully open, empty and populated
case states on light and dark backgrounds. The Rust trajectory test samples
the stem clearance and upper bound of the open-case extraction. The composited
window, high-refresh pacing and mixed-DPI transitions need separate UI checks.
