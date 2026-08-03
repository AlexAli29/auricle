#!/usr/bin/env -S blender --background --python
"""Bake photoreal UI sprites from a 3D model (Blender headless).

Renders a licensed .glb/.gltf/.obj/.fbx model into the transparent PNG
sprites Auricle's UI picks up automatically (see docs/ART.md):

    bud.png          one earbud, front view          (required)
    case-open.png    open case with buds stowed      (required)
    case-closed.png  closed case                     (required)
    buds-pair.png    both buds composed together     (optional)

Usage:

    blender --background --python scripts/bake-sprites.py -- \
        --model path/to/left-bud.glb --out ~/.local/share/auricle/art/pro \
        --name bud [--yaw 0 --pitch 0 --px 512]

Run once per sprite (models are usually separate objects or easy to
isolate by collection in the .blend). YOU are responsible for the model's
license terms (attribution etc.) — see docs/ART.md.
"""

import argparse
import math
import sys
from pathlib import Path

import bpy

ASPECTS = {"bud": (1.0, 1.6), "buds-pair": (1.6, 1.0),
           "case-open": (1.0, 1.1), "case-closed": (1.0, 0.9)}


def parse_args() -> argparse.Namespace:
    argv = sys.argv[sys.argv.index("--") + 1:] if "--" in sys.argv else []
    p = argparse.ArgumentParser()
    p.add_argument("--model", required=True)
    p.add_argument("--out", required=True, help="output directory")
    p.add_argument("--name", required=True, choices=sorted(ASPECTS))
    p.add_argument("--yaw", type=float, default=0.0, help="degrees around Z")
    p.add_argument("--pitch", type=float, default=0.0, help="degrees around X")
    p.add_argument("--px", type=int, default=512, help="sprite width in pixels")
    return p.parse_args(argv)


def import_model(path: str) -> None:
    ext = Path(path).suffix.lower()
    if ext in (".glb", ".gltf"):
        bpy.ops.import_scene.gltf(filepath=path)
    elif ext == ".obj":
        bpy.ops.wm.obj_import(filepath=path)
    elif ext == ".fbx":
        bpy.ops.import_scene.fbx(filepath=path)
    else:
        raise SystemExit(f"unsupported model format: {ext}")


def main() -> None:
    args = parse_args()
    bpy.ops.wm.read_factory_settings(use_empty=True)
    import_model(args.model)

    objs = [o for o in bpy.context.scene.objects if o.type == "MESH"]
    if not objs:
        raise SystemExit("no meshes found in model")

    # Rotate the whole model as requested.
    for o in objs:
        o.rotation_euler[2] += math.radians(args.yaw)
        o.rotation_euler[0] += math.radians(args.pitch)
    bpy.context.view_layer.update()

    # Fit an orthographic front camera to the model bounds.
    from mathutils import Vector
    lo = Vector((1e9, 1e9, 1e9))
    hi = Vector((-1e9, -1e9, -1e9))
    for o in objs:
        for corner in o.bound_box:
            w = o.matrix_world @ Vector(corner)
            lo = Vector(map(min, lo, w))
            hi = Vector(map(max, hi, w))
    center = (lo + hi) / 2
    size = hi - lo

    cam_data = bpy.data.cameras.new("cam")
    cam_data.type = "ORTHO"
    aw, ah = ASPECTS[args.name]
    cam_data.ortho_scale = max(size.x * 1.08, size.z * 1.08 * aw / ah)
    cam = bpy.data.objects.new("cam", cam_data)
    cam.location = center + Vector((0, -(size.y + max(size.x, size.z)) * 3, 0))
    cam.rotation_euler = (math.radians(90), 0, 0)
    bpy.context.scene.collection.objects.link(cam)
    bpy.context.scene.camera = cam

    # Soft studio lighting: key + fill + rim.
    for name, loc, energy in (
            ("key", center + Vector((-2, -3, 3)), 800),
            ("fill", center + Vector((3, -2, 1)), 300),
            ("rim", center + Vector((0, 3, 2)), 400)):
        light_data = bpy.data.lights.new(name, type="AREA")
        light_data.energy = energy
        light_data.size = 3.0
        light = bpy.data.objects.new(name, light_data)
        light.location = loc
        direction = center - light.location
        light.rotation_euler = direction.to_track_quat("-Z", "Y").to_euler()
        bpy.context.scene.collection.objects.link(light)

    scene = bpy.context.scene
    scene.render.engine = "CYCLES"
    scene.cycles.samples = 128
    scene.render.film_transparent = True
    scene.render.resolution_x = args.px
    scene.render.resolution_y = int(args.px * ah / aw)
    out = Path(args.out).expanduser()
    out.mkdir(parents=True, exist_ok=True)
    scene.render.filepath = str(out / f"{args.name}.png")
    bpy.ops.render.render(write_still=True)
    print(f"baked {scene.render.filepath}")


if __name__ == "__main__":
    main()
