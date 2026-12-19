"""Custom battery widgets: animated circular progress rings.

Drawing uses the GSK path API (GTK >= 4.14) rather than cairo: the cairo
GObject bridge (python3-gi-cairo) is not part of a stock Ubuntu install,
and GSK strokes stay on the GPU render path.
"""

from __future__ import annotations

import logging
import math

import gi

gi.require_version("Gtk", "4.0")
gi.require_version("Adw", "1")
gi.require_version("Graphene", "1.0")
gi.require_version("Gsk", "4.0")

from gi.repository import Adw, Gdk, Graphene, Gsk, Gtk

log = logging.getLogger(__name__)

_TAU = math.tau

# (light, dark) stroke colors as RGB tuples.
_ACCENT = ((0.110, 0.443, 0.847), (0.471, 0.682, 0.929))   # #1c71d8 / #78aeed
_GREEN = ((0.149, 0.635, 0.412), (0.341, 0.890, 0.537))    # #26a269 / #57e389
_ORANGE = ((0.902, 0.380, 0.000), (1.000, 0.639, 0.282))   # #e66100 / #ffa348
_RED = ((0.753, 0.110, 0.157), (1.000, 0.482, 0.388))      # #c01c28 / #ff7b63

def _rgba(r: float, g: float, b: float, a: float) -> Gdk.RGBA:
    color = Gdk.RGBA()
    color.red, color.green, color.blue, color.alpha = r, g, b, a
    return color


def _gradient_stops(*pairs: tuple[float, Gdk.RGBA]) -> list[Gsk.ColorStop]:
    stops = []
    for offset, color in pairs:
        stop = Gsk.ColorStop()
        stop.offset = offset
        stop.color = color
        stops.append(stop)
    return stops


def _arc_path(cx: float, cy: float, radius: float, fraction: float) -> Gsk.Path:
    """Build a clockwise arc from 12 o'clock covering ``fraction`` of a turn."""
    builder = Gsk.PathBuilder.new()
    if fraction >= 0.999:
        center = Graphene.Point()
        center.init(cx, cy)
        builder.add_circle(center, radius)
        return builder.to_path()
    start = -math.pi / 2
    end = start + _TAU * fraction
    x0, y0 = cx + radius * math.cos(start), cy + radius * math.sin(start)
    x1, y1 = cx + radius * math.cos(end), cy + radius * math.sin(end)
    builder.move_to(x0, y0)
    # SVG arc: sweep=True is the positive-angle (clockwise on screen) turn.
    builder.svg_arc_to(radius, radius, 0.0, fraction > 0.5, True, x1, y1)
    return builder.to_path()


def _stroke_color(level: int, charging: bool, dark: bool) -> tuple[float, float, float]:
    """Pick the progress-arc color for a battery level."""
    if charging:
        pair = _GREEN
    elif level <= 10:
        pair = _RED
    elif level <= 20:
        pair = _ORANGE
    else:
        pair = _ACCENT
    return pair[1] if dark else pair[0]


class BatteryRing(Gtk.Widget):
    """A circular battery gauge drawn in ``do_snapshot``.

    Level changes are animated with an ease-out cubic Adw.TimedAnimation;
    the very first fill animates up from zero when the widget is mapped.
    """

    def __init__(self, diameter: int = 116, line_width: float = 9.0) -> None:
        super().__init__()
        self._diameter = diameter
        self._line_width = line_width
        self._shown = 0.0          # fraction currently drawn
        self._target = 0.0         # fraction we are heading to
        self._level = -1
        self._charging = False
        self._known = False
        self._stale = False
        self._animation: Adw.TimedAnimation | None = None
        self._filled_once = False
        self._style_handler = 0
        # Connect to the StyleManager singleton only while mapped: a
        # process-lifetime signal connection would keep the widget alive
        # (and redrawing) forever.
        self.connect("map", self._on_map)
        self.connect("unmap", self._on_unmap)

    def set_state(self, level: int, charging: bool, present: bool) -> None:
        """Update the gauge from a battery component dict.

        A valid level on a non-present component renders as a stale
        (dimmed) reading — the last value seen before the part went to
        sleep (case lid closed, bud dormant inside).
        """
        known = 0 <= level <= 100
        stale = known and not present
        # A stale reading keeps its charging state; it is shown dimmed like
        # the percentage rather than silently dropped.
        changed = (known != self._known or level != self._level
                   or charging != self._charging or stale != self._stale)
        self._level = level
        self._charging = charging
        self._known = known
        self._stale = stale
        if not changed:
            return
        self._target = (level / 100.0) if known else 0.0
        if not known:
            self._stop_animation()
            self._shown = 0.0
            self.queue_draw()
        elif self.get_mapped() and self._filled_once:
            self._animate_to(self._target)
        else:
            # Unmapped: snap — otherwise the arc keeps showing the level
            # from before the widget was hidden.
            self._stop_animation()
            self._shown = self._target
            self.queue_draw()

    # -- animation --------------------------------------------------------

    def _on_unmap(self, _widget: Gtk.Widget) -> None:
        if self._style_handler:
            Adw.StyleManager.get_default().disconnect(self._style_handler)
            self._style_handler = 0

    def _on_map(self, _widget: Gtk.Widget) -> None:
        if not self._style_handler:
            self._style_handler = Adw.StyleManager.get_default().connect(
                "notify::dark", self._on_theme_changed)
        if not self._filled_once:
            self._filled_once = True
            if self._known:
                self._shown = 0.0
                self._animate_to(self._target)
        elif self._shown != self._target:
            # Reconcile updates that happened while hidden.
            self._animate_to(self._target)

    def _animate_to(self, target: float) -> None:
        self._stop_animation()
        # Short enough to read as "immediate", long enough to be legible.
        animation = Adw.TimedAnimation.new(
            self, self._shown, target, 380,
            Adw.CallbackAnimationTarget.new(self._set_shown))
        animation.set_easing(Adw.Easing.EASE_OUT_CUBIC)
        animation.play()
        self._animation = animation

    def _stop_animation(self) -> None:
        if self._animation is not None:
            self._animation.pause()
            self._animation = None

    def _set_shown(self, value: float) -> None:
        self._shown = value
        self.queue_draw()

    def _on_theme_changed(self, _manager: Adw.StyleManager, _pspec: object) -> None:
        self.queue_draw()

    # -- geometry / drawing -----------------------------------------------

    def do_measure(self, _orientation: Gtk.Orientation,
                   _for_size: int) -> tuple[int, int, int, int]:
        return self._diameter, self._diameter, -1, -1

    def do_snapshot(self, snapshot: Gtk.Snapshot) -> None:
        width, height = self.get_width(), self.get_height()
        cx, cy = width / 2, height / 2
        radius = min(width, height) / 2 - self._line_width / 2
        fg = self.get_color()
        dark = Adw.StyleManager.get_default().get_dark()

        stroke = Gsk.Stroke.new(self._line_width)
        stroke.set_line_cap(Gsk.LineCap.ROUND)
        center = Graphene.Point()
        center.init(cx, cy)

        # Track.
        builder = Gsk.PathBuilder.new()
        builder.add_circle(center, radius)
        track = _rgba(fg.red, fg.green, fg.blue, 0.15 if self._known else 0.09)
        snapshot.append_stroke(builder.to_path(), stroke, track)

        if not self._known:
            return

        # Progress arc, from 12 o'clock, clockwise.
        fraction = max(0.0, min(self._shown, 1.0))
        if fraction > 0.003:
            r, g, b = _stroke_color(self._level, self._charging, dark)
            alpha = 0.35 if self._stale else 1.0
            snapshot.append_stroke(
                _arc_path(cx, cy, radius, fraction), stroke,
                _rgba(r, g, b, alpha))

        # Charging is conveyed by the green arc and the ⚡ in the label; a
        # bolt glyph would collide with the device image inside the ring.


class SegmentedControl(Gtk.Widget):
    """A pill-shaped segmented switcher with a sliding thumb.

    Items are (id, icon-name, label) triples. The active segment is marked
    by a raised thumb that slides (ease-out) between positions. Segments
    can be hidden (e.g. modes the device lacks).
    """

    __gtype_name__ = "AuricleSegmentedControl"

    def __init__(self, items: list[tuple[str, str, str]],
                 on_changed=None) -> None:
        super().__init__()
        self.set_layout_manager(Gtk.BinLayout())
        self._on_changed = on_changed
        self._active: str | None = None
        self._thumb_from: tuple[float, float] | None = None
        self._thumb_to: tuple[float, float] | None = None
        self._thumb_t = 1.0
        self._animation: Adw.TimedAnimation | None = None

        self._box = Gtk.Box(orientation=Gtk.Orientation.HORIZONTAL,
                            homogeneous=True)
        self._box.set_parent(self)
        self._buttons: dict[str, Gtk.Widget] = {}
        for item_id, icon, label in items:
            content = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=4,
                              margin_top=9, margin_bottom=9,
                              margin_start=14, margin_end=14)
            image = Gtk.Image.new_from_icon_name(icon)
            content.append(image)
            text = Gtk.Label(label=label)
            text.add_css_class("caption")
            text.add_css_class("segment-label")
            content.append(text)
            button = Gtk.Button(child=content, tooltip_text=label)
            button.add_css_class("flat")
            button.add_css_class("segment")
            button.connect("clicked", self._on_click, item_id)
            self._buttons[item_id] = button
            self._box.append(button)
        self.add_css_class("segmented")

    def do_dispose(self) -> None:
        if self._animation is not None:
            self._animation.pause()
            self._animation = None
        self._box.unparent()
        Gtk.Widget.do_dispose(self)

    # -- public API ---------------------------------------------------------

    def set_item_visible(self, item_id: str, visible: bool) -> None:
        self._buttons[item_id].set_visible(visible)

    def set_active_id(self, item_id: str | None) -> None:
        """Reflect state (no callback). None clears the selection."""
        if item_id == self._active:
            return
        old_rect = self._current_thumb_rect()
        self._active = item_id
        for bid, button in self._buttons.items():
            if bid == item_id:
                button.add_css_class("segment-active")
            else:
                button.remove_css_class("segment-active")
        new_rect = self._rect_for(item_id)
        if new_rect is None:
            self._thumb_to = None
            self.queue_draw()
            return
        if old_rect is None or not self.get_mapped():
            self._thumb_from = new_rect
            self._thumb_to = new_rect
            self._thumb_t = 1.0
            self.queue_draw()
            return
        self._thumb_from = old_rect
        self._thumb_to = new_rect
        self._thumb_t = 0.0
        if self._animation is not None:
            self._animation.pause()
        target = Adw.CallbackAnimationTarget.new(self._tick)
        self._animation = Adw.TimedAnimation.new(self, 0.0, 1.0, 260, target)
        self._animation.set_easing(Adw.Easing.EASE_OUT_CUBIC)
        self._animation.play()

    # -- internals ------------------------------------------------------------

    def _on_click(self, _button: Gtk.Button, item_id: str) -> None:
        if item_id != self._active:
            if self._on_changed is not None:
                # The owner selects the segment after device confirmation.
                self._on_changed(item_id)
            else:
                self.set_active_id(item_id)

    def _tick(self, value: float) -> None:
        self._thumb_t = value
        self.queue_draw()

    def _rect_for(self, item_id: str | None) -> tuple[float, float] | None:
        if item_id is None:
            return None
        button = self._buttons.get(item_id)
        if button is None or not button.get_visible():
            return None
        ok, bounds = button.compute_bounds(self)
        if not ok:
            return None
        return bounds.get_x(), bounds.get_width()

    def _current_thumb_rect(self) -> tuple[float, float] | None:
        if self._thumb_to is None:
            return None
        if self._thumb_from is None or self._thumb_t >= 1.0:
            return self._thumb_to
        fx, fw = self._thumb_from
        tx, tw = self._thumb_to
        t = self._thumb_t
        return fx + (tx - fx) * t, fw + (tw - fw) * t

    def do_snapshot(self, snapshot: Gtk.Snapshot) -> None:
        w, h = self.get_width(), self.get_height()
        dark = Adw.StyleManager.get_default().get_dark()
        fg = self.get_color()
        radius = h / 2

        # Track — iOS-style neutral well.
        track = Gsk.PathBuilder.new()
        rect = Graphene.Rect().init(0, 0, w, h)
        rounded = Gsk.RoundedRect()
        rounded.init_from_rect(rect, radius)
        track.add_rounded_rect(rounded)
        snapshot.append_fill(track.to_path(), Gsk.FillRule.WINDING,
                             _rgba(fg.red, fg.green, fg.blue,
                                   0.075 if not dark else 0.09))

        # Refresh the destination rect (allocations change on resize).
        live = self._rect_for(self._active)
        if live is not None and self._thumb_t >= 1.0:
            self._thumb_to = live
        thumb = self._current_thumb_rect()
        if thumb is not None:
            x, tw = thumb
            inset = 2.5
            trect = Graphene.Rect().init(x + inset, inset,
                                         tw - 2 * inset, h - 2 * inset)
            trounded = Gsk.RoundedRect()
            trounded.init_from_rect(trect, radius - inset)
            builder = Gsk.PathBuilder.new()
            builder.add_rounded_rect(trounded)
            path = builder.to_path()

            # Glass thumb: soft drop shadow, translucent gradient surface,
            # inner top highlight, outer hairline.
            snapshot.push_blur(5.0)
            snapshot.save()
            snapshot.translate(Graphene.Point().init(0, 1.8))
            snapshot.append_fill(path, Gsk.FillRule.WINDING,
                                 _rgba(0, 0, 0, 0.20 if not dark else 0.38))
            snapshot.restore()
            snapshot.pop()

            snapshot.push_fill(path, Gsk.FillRule.WINDING)
            if not dark:
                stops = _gradient_stops(
                    (0.0, _rgba(1, 1, 1, 0.99)),
                    (0.55, _rgba(0.985, 0.985, 0.99, 0.94)),
                    (1.0, _rgba(0.955, 0.955, 0.965, 0.92)))
            else:
                stops = _gradient_stops(
                    (0.0, _rgba(1, 1, 1, 0.24)),
                    (0.5, _rgba(1, 1, 1, 0.17)),
                    (1.0, _rgba(1, 1, 1, 0.13)))
            snapshot.append_linear_gradient(
                trect, Graphene.Point().init(x, inset),
                Graphene.Point().init(x, h - inset), stops)
            snapshot.pop()

            # Glass rim: one gradient-stroked edge that is bright along the
            # top and settles into a shadow at the bottom. A separate
            # highlight bar reads as a hard line, so it is deliberately
            # folded into the stroke instead.
            snapshot.push_stroke(path, Gsk.Stroke.new(1.2))
            if not dark:
                rim = _gradient_stops(
                    (0.0, _rgba(1, 1, 1, 0.95)),
                    (0.40, _rgba(1, 1, 1, 0.15)),
                    (1.0, _rgba(0, 0, 0, 0.10)))
            else:
                rim = _gradient_stops(
                    (0.0, _rgba(1, 1, 1, 0.20)),
                    (0.45, _rgba(1, 1, 1, 0.05)),
                    (1.0, _rgba(0, 0, 0, 0.18)))
            snapshot.append_linear_gradient(
                trect, Graphene.Point().init(x, inset),
                Graphene.Point().init(x, h - inset), rim)
            snapshot.pop()

        # Children (buttons) on top.
        child = self.get_first_child()
        while child is not None:
            self.snapshot_child(child, snapshot)
            child = child.get_next_sibling()


class TextureBadge(Gtk.Widget):
    """A texture (device photo) fitted into a fixed square, optionally
    mirrored, dimmed when stale."""

    def __init__(self, size: int) -> None:
        super().__init__(halign=Gtk.Align.CENTER, valign=Gtk.Align.CENTER)
        self._size = size
        self._texture: Gdk.Texture | None = None
        self._mirror = False
        self._dim = False

    def set_texture(self, texture: Gdk.Texture | None,
                    mirror: bool = False) -> None:
        if texture is not self._texture or mirror != self._mirror:
            self._texture = texture
            self._mirror = mirror
            self.queue_draw()

    def set_dim(self, dim: bool) -> None:
        if dim != self._dim:
            self._dim = dim
            self.queue_draw()

    def do_measure(self, _orientation: Gtk.Orientation,
                   _for_size: int) -> tuple[int, int, int, int]:
        return self._size, self._size, -1, -1

    def do_snapshot(self, snapshot: Gtk.Snapshot) -> None:
        if self._texture is None:
            return
        w, h = self.get_width(), self.get_height()
        tw, th = self._texture.get_width(), self._texture.get_height()
        scale = min(w / tw, h / th)
        dw, dh = tw * scale, th * scale
        snapshot.push_opacity(0.45 if self._dim else 1.0)
        snapshot.save()
        snapshot.translate(Graphene.Point().init(w / 2, h / 2))
        if self._mirror:
            snapshot.scale(-1.0, 1.0)
        rect = Graphene.Rect().init(-dw / 2, -dh / 2, dw, dh)
        snapshot.append_texture(self._texture, rect)
        snapshot.restore()
        snapshot.pop()


class BatteryCell(Gtk.Box):
    """A battery ring with the device image inside and a small percentage
    underneath. Without an image, the centre stays empty and only the ring
    and number communicate state."""

    def __init__(self, name: str, diameter: int = 116,
                 line_width: float = 9.0, emphasis: bool = True) -> None:
        super().__init__(orientation=Gtk.Orientation.VERTICAL, spacing=6,
                         valign=Gtk.Align.END)
        self.set_tooltip_text(name)
        self._ring = BatteryRing(diameter=diameter, line_width=line_width)
        self._badge = TextureBadge(int(diameter * 0.60))
        overlay = Gtk.Overlay(child=self._ring, halign=Gtk.Align.CENTER)
        overlay.add_overlay(self._badge)
        self.append(overlay)

        self._percent = Gtk.Label(label="—")
        self._percent.add_css_class("caption" if not emphasis else "heading")
        self._percent.add_css_class("numeric")
        self._percent.add_css_class("battery-percent")
        self.append(self._percent)

    def set_texture(self, texture: Gdk.Texture | None,
                    mirror: bool = False) -> None:
        """Place a device photo inside the ring."""
        self._badge.set_texture(texture, mirror)

    def set_battery(self, component: dict | None) -> None:
        """Update from a ``battery.left/right/case`` component dict."""
        component = component or {}
        level = int(component.get("level", -1))
        charging = bool(component.get("charging", False))
        present = bool(component.get("present", False))
        known = 0 <= level <= 100
        self._ring.set_state(level, charging, present)
        self._badge.set_dim(known and not present)
        if known:
            bolt = "⚡" if charging else ""
            self._percent.set_label(f"{bolt}{level}%")
            # Stale readings (component asleep) stay visible but dimmed.
            if present:
                self._percent.remove_css_class("dim-label")
            else:
                self._percent.add_css_class("dim-label")
        else:
            self._percent.set_label("—")
            self._percent.add_css_class("dim-label")
