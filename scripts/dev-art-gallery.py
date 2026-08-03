#!/usr/bin/env python3
"""Offscreen gallery of DeviceArt variants/states for visual iteration.

    python3 scripts/dev-art-gallery.py [out-prefix]
"""
from __future__ import annotations

import sys
from pathlib import Path

import gi

gi.require_version("Gtk", "4.0")
gi.require_version("Adw", "1")
gi.require_version("Gsk", "4.0")
from gi.repository import Adw, GLib, Gsk, Gtk  # noqa: E402

sys.path.insert(0, str(Path(__file__).resolve().parent.parent / "ui"))
from auricle_ui.device_art import DeviceArt  # noqa: E402

PREFIX = sys.argv[1] if len(sys.argv) > 1 else "ui/dev-screenshots/art"


def device(kind: str, model: str, primary: str, secondary: str,
           case_present: bool, connected: bool = True) -> dict:
    return {
        "model_kind": kind, "model": model, "connected": connected,
        "ear": {"primary": primary, "secondary": secondary},
        "battery": {"case": {"present": case_present}},
    }


CELLS = [
    ("Pro · stowed", device("airpods_pro", "AirPods Pro 3", "in_case", "in_case", True)),
    ("Pro · both out", device("airpods_pro", "AirPods Pro 3", "in_ear", "in_ear", False)),
    ("Pro · one out (mixed)", device("airpods_pro", "AirPods Pro 3", "in_ear", "in_case", True)),
    ("Pro · disconnected", device("airpods_pro", "AirPods Pro 3", "unknown", "unknown", False, connected=False)),
    ("2nd gen · stowed", device("airpods", "AirPods (2nd generation)", "in_case", "in_case", True)),
    ("2nd gen · one out (mixed)", device("airpods", "AirPods (2nd generation)", "in_ear", "in_case", True)),
    ("3rd gen · both out", device("airpods", "AirPods (3rd generation)", "in_ear", "in_ear", False)),
    ("3rd gen · closed", device("airpods", "AirPods (3rd generation)", "unknown", "unknown", False)),
    ("3rd gen · solo bud", device("airpods", "AirPods (3rd generation)", "in_ear", "disconnected", False)),
    ("Max (photo)", device("airpods_max", "AirPods Max", "in_ear", "in_ear", False)),
]


def capture(window: Gtk.Window, path: str) -> None:
    paintable = Gtk.WidgetPaintable.new(window)
    w = paintable.get_intrinsic_width() or window.get_width()
    h = paintable.get_intrinsic_height() or window.get_height()
    snapshot = Gtk.Snapshot()
    paintable.snapshot(snapshot, w, h)
    node = snapshot.to_node()
    if node is None:
        print(f"warn: empty node for {path}", file=sys.stderr)
        return
    renderer = Gsk.CairoRenderer.new()
    renderer.realize(None)
    try:
        texture = renderer.render_texture(node, None)
        Path(path).parent.mkdir(parents=True, exist_ok=True)
        texture.save_to_png(path)
        print(f"saved {path} ({w}x{h})")
    finally:
        renderer.unrealize()


def main() -> int:
    app = Adw.Application(application_id="dev.auricle.ArtGallery")

    def on_activate(app: Adw.Application) -> None:
        window = Gtk.ApplicationWindow(application=app, title="Art Gallery")
        grid = Gtk.FlowBox(max_children_per_line=2, min_children_per_line=2,
                           selection_mode=Gtk.SelectionMode.NONE,
                           column_spacing=8, row_spacing=8,
                           margin_top=12, margin_bottom=12,
                           margin_start=12, margin_end=12)
        for title, dev in CELLS:
            cell = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=2)
            art = DeviceArt(height=130)
            art.update_state(dev)
            label = Gtk.Label(label=title)
            label.add_css_class("caption")
            label.add_css_class("dim-label")
            cell.append(art)
            cell.append(label)
            grid.append(cell)
        window.set_child(grid)
        window.set_default_size(640, 660)
        window.present()

        style = Adw.StyleManager.get_default()
        style.set_color_scheme(Adw.ColorScheme.FORCE_LIGHT)

        def light() -> bool:
            capture(window, f"{PREFIX}-light.png")
            style.set_color_scheme(Adw.ColorScheme.FORCE_DARK)
            GLib.timeout_add(500, dark)
            return False

        def dark() -> bool:
            capture(window, f"{PREFIX}-dark.png")
            app.quit()
            return False

        GLib.timeout_add(1800, light)

    app.connect("activate", on_activate)
    return app.run([])


if __name__ == "__main__":
    raise SystemExit(main())
