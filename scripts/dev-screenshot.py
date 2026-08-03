#!/usr/bin/env python3
"""Capture PNG screenshots of the Auricle window without a compositor.

Renders the window's widget tree offscreen via Gtk.WidgetPaintable and a
GskCairoRenderer, so it works headlessly on Wayland where external screenshot
APIs are locked down. Usage:

    AURICLE_SOCKET=/tmp/auricle-test.sock python3 scripts/dev-screenshot.py out-prefix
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
from auricle_ui.app import AuricleApp  # noqa: E402

PREFIX = sys.argv[1] if len(sys.argv) > 1 else "ui/dev-screenshots/shot"
SETTLE_MS = 2500


def capture(window: Gtk.Window, path: str) -> None:
    paintable = Gtk.WidgetPaintable.new(window)
    w = paintable.get_intrinsic_width() or window.get_width()
    h = paintable.get_intrinsic_height() or window.get_height()
    snapshot = Gtk.Snapshot()
    paintable.snapshot(snapshot, w, h)
    node = snapshot.to_node()
    if node is None:
        print(f"warn: empty render node for {path}", file=sys.stderr)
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
    app = AuricleApp()

    def on_settled() -> bool:
        window = app.get_active_window()
        if window is None:
            print("error: no active window", file=sys.stderr)
            app.quit()
            return False
        style = Adw.StyleManager.get_default()
        style.set_color_scheme(Adw.ColorScheme.FORCE_LIGHT)

        def shot_light() -> bool:
            capture(window, f"{PREFIX}-light.png")
            style.set_color_scheme(Adw.ColorScheme.FORCE_DARK)
            GLib.timeout_add(600, shot_dark)
            return False

        def shot_dark() -> bool:
            capture(window, f"{PREFIX}-dark.png")
            app.quit()
            return False

        GLib.timeout_add(600, shot_light)
        return False

    def on_activate(_app: Adw.Application) -> None:
        GLib.timeout_add(SETTLE_MS, on_settled)

    app.connect("activate", on_activate)
    return app.run([])


if __name__ == "__main__":
    raise SystemExit(main())
