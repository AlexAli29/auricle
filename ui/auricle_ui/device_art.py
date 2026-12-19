"""Display Auricle studio stills or user-provided artwork with GSK fallback."""

from __future__ import annotations

import logging
import os
from pathlib import Path

import gi

gi.require_version("Gtk", "4.0")
gi.require_version("Adw", "1")
gi.require_version("Graphene", "1.0")
gi.require_version("Gsk", "4.0")

from gi.repository import Adw, Gdk, Graphene, Gsk, Gtk

log = logging.getLogger(__name__)

# Scene geometry (logical units; the widget scales to its allocation).
_SCENE_W = 300.0
_SCENE_H = 150.0

_CASE_W = 112.0
_CASE_H = 58.0
_LID_H = 26.0

_FLOAT_Y = 46.0    # bud centre line when floating
_BUD_GAP = 34.0    # half-distance between the two buds


# Optional photoreal sprite overrides. If a sprite set exists for a
# variant, the widget switches to a photo state machine (closed case /
# open case with buds stowed / one bud out / floating buds) with
# crossfade + spring transitions. Install transparent PNGs (see
# scripts/import-hero-frames.py and docs/ART.md) into
# $XDG_DATA_HOME/auricle/art/<variant>/:
#
#   device.png       whole-device hero (headphones)      — alone is enough
#   bud.png          one bud (mirrored for the right side)
#   bud-left.png     dedicated left bud   (preferred over mirroring)
#   bud-right.png    dedicated right bud
#   case-open.png    open case, both buds stowed
#   case-one.png     open case with one bud inside       (optional)
#   case-closed.png  closed case
#   buds-pair.png    both buds composed together         (optional)
_SPRITE_NAMES = ("device", "bud", "bud-left", "bud-right",
                 "case-open", "case-one", "case-closed", "buds-pair",
                 "case-left", "case-right")


def _sprite_dirs() -> list[Path]:
    dirs = [Path(os.environ.get("XDG_DATA_HOME",
                                Path.home() / ".local" / "share"))]
    for d in os.environ.get("XDG_DATA_DIRS",
                            "/usr/local/share:/usr/share").split(":"):
        if d:
            dirs.append(Path(d))
    # Sandboxed launch contexts (snap/flatpak shells) redirect XDG_DATA_HOME
    # to a private folder; keep the real home as a last-resort candidate so
    # user-installed art is always found.
    home_share = Path.home() / ".local" / "share"
    if home_share not in dirs:
        dirs.append(home_share)
    return [d / "auricle" / "art" for d in dirs]


class _SpriteSet:
    """Lazy loader for a variant's sprite textures (None when absent)."""

    _cache: dict[str, "_SpriteSet | None"] = {}

    def __init__(self, textures: dict[str, Gdk.Texture]) -> None:
        self.device = textures.get("device")
        self.bud = textures.get("bud")
        self.bud_left = textures.get("bud-left")
        self.bud_right = textures.get("bud-right")
        self.case_open = textures.get("case-open")
        self.case_one = textures.get("case-one")
        self.seated = {side: textures.get(f"case-{side}") for side in ("left", "right")}
        self.case_closed = textures.get("case-closed")
        self.buds_pair = textures.get("buds-pair")

    def bud_for(self, side: int) -> tuple[Gdk.Texture, bool]:
        """Texture and mirror flag for one side (-1 left, 1 right)."""
        if side > 0 and self.bud_right is not None:
            return self.bud_right, False
        if side <= 0 and self.bud_left is not None:
            return self.bud_left, False
        base = self.bud or self.bud_left or self.bud_right
        return base, side > 0

    @property
    def complete(self) -> bool:
        if self.device is not None:
            return True
        has_bud = any(t is not None
                      for t in (self.bud, self.bud_left, self.bud_right))
        return has_bud and self.case_open is not None \
            and self.case_closed is not None

    @classmethod
    def load(cls, variant: str, profile: str = "") -> "_SpriteSet | None":
        key = f"{variant}:{profile}"
        if key in cls._cache:
            return cls._cache[key]
        result = None
        folders = [base / variant for base in _sprite_dirs()]
        if profile:
            folders.append(Path(__file__).parent / "products" / profile)
        for vdir in folders:
            if not vdir.is_dir():
                continue
            try:
                textures = {}
                for name in _SPRITE_NAMES:
                    p = vdir / f"{name}.png"
                    if p.is_file():
                        textures[name] = Gdk.Texture.new_from_filename(str(p))
                if not textures:
                    continue
                candidate = cls(textures)
                if candidate.complete:
                    result = candidate
                    log.info("using photo art for %s from %s", variant, vdir)
                    break
                # Incomplete set: keep looking — a half-finished import in
                # the user dir must not shadow a complete packaged set.
                log.warning("incomplete sprite set in %s", vdir)
            except Exception:
                log.exception("failed to load sprite set in %s", vdir)
        cls._cache[key] = result
        return result


def profile_for(device: dict) -> str:
    """Choose an installed directory only from trusted catalogue identifiers."""
    ident = device.get("model_id") or ""
    return {
        "airpods-1": "classic", "airpods-2": "classic", "airpods-3": "open3",
        "airpods-4": "open", "airpods-4-anc": "open", "airpods-5": "open",
        "airpods-5-wireless": "open", "pro-1": "pro1", "pro-2": "pro",
        "pro-2-usbc": "pro", "pro-3": "pro3", "max-1": "max",
        "max-1-usbc": "max", "max-2": "max",
    }.get(ident, "")


def variant_for(model_kind: str, model_name: str) -> str:
    """Map daemon model info onto an art variant."""
    name = (model_name or "").lower()
    if model_kind == "airpods_max" or "max" in name:
        return "max"
    if model_kind == "airpods_pro" or "pro" in name:
        return "pro"
    if any(tag in name for tag in ("3rd", "airpods 3", "airpods 4", "airpods 5", "four")):
        return "classic_short"
    return "classic_long"


def _rgba(r: float, g: float, b: float, a: float = 1.0) -> Gdk.RGBA:
    color = Gdk.RGBA()
    color.red, color.green, color.blue, color.alpha = r, g, b, a
    return color


def _mix(a: float, b: float, t: float) -> float:
    return a + (b - a) * t


def _point(x: float, y: float) -> Graphene.Point:
    p = Graphene.Point()
    p.init(x, y)
    return p


def _stops(*pairs: tuple[float, Gdk.RGBA]) -> list[Gsk.ColorStop]:
    out = []
    for offset, color in pairs:
        stop = Gsk.ColorStop()
        stop.offset = offset
        stop.color = color
        out.append(stop)
    return out


def _rounded_rect_path(x: float, y: float, w: float, h: float,
                       r: float) -> Gsk.Path:
    builder = Gsk.PathBuilder.new()
    rect = Graphene.Rect().init(x, y, w, h)
    rounded = Gsk.RoundedRect()
    rounded.init_from_rect(rect, r)
    builder.add_rounded_rect(rounded)
    return builder.to_path()


def _ellipse_path(cx: float, cy: float, rx: float, ry: float) -> Gsk.Path:
    k = 0.5522847
    b = Gsk.PathBuilder.new()
    b.move_to(cx + rx, cy)
    b.cubic_to(cx + rx, cy + k * ry, cx + k * rx, cy + ry, cx, cy + ry)
    b.cubic_to(cx - k * rx, cy + ry, cx - rx, cy + k * ry, cx - rx, cy)
    b.cubic_to(cx - rx, cy - k * ry, cx - k * rx, cy - ry, cx, cy - ry)
    b.cubic_to(cx + k * rx, cy - ry, cx + rx, cy - k * ry, cx + rx, cy)
    b.close()
    return b.to_path()


class _Shader:
    """Small material toolkit over Gtk.Snapshot."""

    def __init__(self, snapshot: Gtk.Snapshot, dark: bool) -> None:
        self.s = snapshot
        self.dark = dark
        # Glossy white plastic ramp.
        if dark:
            self.plastic_top = _rgba(0.980, 0.980, 0.990)
            self.plastic_bot = _rgba(0.760, 0.765, 0.800)
            self.shadow_a = 0.45
        else:
            self.plastic_top = _rgba(1.000, 1.000, 1.000)
            self.plastic_bot = _rgba(0.745, 0.750, 0.795)
            self.shadow_a = 0.24

    # -- masked gradient fills ------------------------------------------------

    def fill_v(self, path: Gsk.Path, bounds: Graphene.Rect,
               stops: list[Gsk.ColorStop]) -> None:
        self.s.push_fill(path, Gsk.FillRule.WINDING)
        self.s.append_linear_gradient(
            bounds, _point(bounds.get_x(), bounds.get_y()),
            _point(bounds.get_x(), bounds.get_y() + bounds.get_height()),
            stops)
        self.s.pop()

    def fill_h(self, path: Gsk.Path, bounds: Graphene.Rect,
               stops: list[Gsk.ColorStop]) -> None:
        self.s.push_fill(path, Gsk.FillRule.WINDING)
        self.s.append_linear_gradient(
            bounds, _point(bounds.get_x(), bounds.get_y()),
            _point(bounds.get_x() + bounds.get_width(), bounds.get_y()),
            stops)
        self.s.pop()

    def fill_radial(self, path: Gsk.Path, bounds: Graphene.Rect,
                    cx: float, cy: float, radius: float,
                    stops: list[Gsk.ColorStop]) -> None:
        self.s.push_fill(path, Gsk.FillRule.WINDING)
        self.s.append_radial_gradient(bounds, _point(cx, cy),
                                      radius, radius, 0.0, radius, stops)
        self.s.pop()

    def blur_fill(self, path: Gsk.Path, color: Gdk.RGBA, blur: float) -> None:
        self.s.push_blur(blur)
        self.s.append_fill(path, Gsk.FillRule.WINDING, color)
        self.s.pop()

    # -- materials --------------------------------------------------------------

    def plastic(self, path: Gsk.Path, bounds: Graphene.Rect) -> None:
        """Base glossy white body with vertical falloff + rim shading."""
        self.fill_v(path, bounds, _stops(
            (0.0, self.plastic_top),
            (0.55, _rgba(0.930, 0.932, 0.950)),
            (1.0, self.plastic_bot)))
        # Rounded-form illusion: darken both silhouette edges slightly.
        transparent = _rgba(0, 0, 0, 0)
        edge = _rgba(0, 0, 0, 0.13 if not self.dark else 0.14)
        self.fill_h(path, bounds, _stops(
            (0.0, edge), (0.18, transparent), (0.80, transparent), (1.0, edge)))
        # Hairline keeps white plastic legible on white backgrounds.
        self.s.append_stroke(path, Gsk.Stroke.new(0.8),
                             _rgba(0.1, 0.12, 0.2, 0.10))

    def cast_shadow(self, path: Gsk.Path, dx: float = 1.6,
                    dy: float = 2.8) -> None:
        """Soft shadow behind a silhouette — grounds white-on-white."""
        self.s.save()
        self.s.translate(_point(dx, dy))
        self.blur_fill(path, _rgba(0.13, 0.15, 0.22,
                                   0.16 if not self.dark else 0.30), 3.2)
        self.s.restore()

    def occlusion_bottom(self, path: Gsk.Path, bounds: Graphene.Rect,
                         strength: float = 0.10) -> None:
        transparent = _rgba(0, 0, 0, 0)
        self.fill_v(path, bounds, _stops(
            (0.0, transparent), (0.72, transparent),
            (1.0, _rgba(0, 0, 0, strength))))

    def specular(self, cx: float, cy: float, rx: float, ry: float,
                 alpha: float = 0.85, blur: float = 2.6) -> None:
        self.blur_fill(_ellipse_path(cx, cy, rx, ry),
                       _rgba(1, 1, 1, alpha), blur)

    def ground_shadow(self, cx: float, cy: float, rx: float,
                      strength: float = 1.0) -> None:
        self.blur_fill(_ellipse_path(cx, cy, rx, rx * 0.16),
                       _rgba(0, 0, 0, self.shadow_a * strength), 4.5)


class DeviceArt(Gtk.Widget):
    """Animated, theme-aware illustration of the connected device."""

    def __init__(self, height: int = 150) -> None:
        super().__init__()
        self._height = height
        self._variant = "pro"
        self._profile = ""
        self._dimmed = True

        # Animated parameters (0..1 unless noted).
        self._lid = 0.0            # case lid: closed → open
        self._case_vis = 1.0       # case: hidden → shown
        self._reveal = 0.0         # whole-scene entrance
        self._lift = [1.0, 1.0]    # per bud: 0 seated in case → 1 floating
        self._bud_vis = [1.0, 1.0]  # per bud: hidden → shown

        self._animations: dict[str, Adw.Animation] = {}
        self._placements: tuple[str, str] = ("unknown", "unknown")
        self._case_present = False
        self._first = True
        self._sprites = _SpriteSet.load(self._variant)

        # Photo state machine (used when a sprite set is present).
        self._photo_state = "closed"   # closed | stowed | mixed | active | device
        self._photo_prev: str | None = None
        self._state_mix = 1.0          # crossfade: 0 = prev, 1 = current
        self._side_in_case: str | None = None
        self._worn_side: str | None = None
        self._worn_count = 0

        # StyleManager is a process-lifetime singleton: connect only while
        # mapped so this widget can be garbage-collected.
        self._style_handler = 0
        self.connect("map", self._on_map)
        self.connect("unmap", self._on_unmap)

    # -- public API ---------------------------------------------------------

    def set_model(self, model_kind: str, model_name: str, profile: str = "") -> None:
        variant = variant_for(model_kind, model_name)
        if variant != self._variant or profile != self._profile:
            self._profile = profile
            self._variant = variant
            self._sprites = _SpriteSet.load(variant, profile)
            # Never crossfade across a sprite-set swap: the outgoing state
            # would be drawn with textures the new set may not have.
            anim = self._animations.pop("statemix", None)
            if anim is not None:
                anim.pause()
            self._photo_prev = None
            self._state_mix = 1.0
            self.queue_draw()

    def set_dimmed(self, dimmed: bool) -> None:
        if dimmed != self._dimmed:
            self._dimmed = dimmed
            self.queue_draw()

    def update_state(self, device: dict) -> None:
        """Drive the scene from a device dict (see docs/IPC.md)."""
        self.set_model(device.get("model_kind", ""), device.get("model", ""), profile_for(device))
        connected = bool(device.get("connected"))
        self.set_dimmed(not connected)

        ear = device.get("ear") or {}
        if "left" in ear or "right" in ear:
            placements = (ear.get("left", "unknown"), ear.get("right", "unknown"))
        else:
            placements = (ear.get("primary", "unknown"), ear.get("secondary", "unknown"))
        battery = device.get("battery") or {}
        case = battery.get("case") or {}
        case_present = bool(case.get("present")) and connected

        # Side attribution comes from the daemon (see docs/IPC.md): it is
        # derived from protocol state before coarse fallback data is merged
        # in, which the UI cannot distinguish on its own.
        self._worn_side = device.get("worn_side") or None
        self._side_in_case = device.get("stowed_side") or None

        if self._variant != "max":
            lid_open = connected and device.get("lid") == "open"
            self._animate("lid", self._lid, 1.0 if lid_open else 0.0,
                          self._set_lid, spring=True)

            # Case fades out when it is irrelevant (nothing to show).
            case_shown = connected and device.get("lid") in ("closed", "open")
            self._animate("case", self._case_vis, 1.0 if case_shown else 0.0,
                          self._set_case_vis)

            for i, place in enumerate(placements):
                hidden = place == "disconnected" or not connected
                self._animate(f"vis{i}", self._bud_vis[i],
                              0.0 if hidden else 1.0,
                              lambda v, i=i: self._set_bud_vis(i, v))
                if place == "in_case":
                    target = 0.0
                elif place in ("in_ear", "out_of_ear"):
                    target = 1.0
                else:
                    target = self._lift[i]  # unknown: keep current pose
                self._animate(f"lift{i}", self._lift[i], target,
                              lambda v, i=i: self._set_lift(i, v), spring=True)

        self._placements = placements
        self._case_present = case_present

        # Neither an absent radio nor an unreported lid means a closed case.
        n_worn = sum(p in ("in_ear", "out_of_ear") for p in placements)
        n_stowed = placements.count("in_case")
        sprites = self._sprites
        self._worn_count = n_worn
        if sprites is not None and sprites.device is not None:
            photo = "device"
        elif not connected or device.get("lid") not in ("open", "closed"):
            photo = "active"
            self._worn_count = 1 if connected and n_worn == 1 and self._worn_side else 2
        elif n_stowed == 2:
            photo = "closed" if device["lid"] == "closed" else "stowed"
        elif (n_worn == 1 and n_stowed == 1 and self._side_in_case and self._worn_side
              and sprites is not None and (sprites.case_one is not None
                                           or sprites.seated.get(self._side_in_case))):
            photo = "mixed"
        else:
            photo = "active"
            if not self._worn_side:
                self._worn_count = 2
        if photo != self._photo_state:
            self._photo_prev = self._photo_state
            self._photo_state = photo
            self._state_mix = 0.0
            self._animate("statemix", 0.0, 1.0, self._set_state_mix, ms=200)

        self.queue_draw()

    def _set_state_mix(self, v: float) -> None:
        self._state_mix = v
        self.queue_draw()

    # -- animation plumbing ---------------------------------------------------

    def _on_map(self, _w: Gtk.Widget) -> None:
        if not self._style_handler:
            self._style_handler = Adw.StyleManager.get_default().connect(
                "notify::dark", lambda *_: self.queue_draw())
        if self._first:
            self._first = False
            self._animate("reveal", 0.0, 1.0, self._set_reveal, ms=500)

    def _on_unmap(self, _w: Gtk.Widget) -> None:
        if self._style_handler:
            Adw.StyleManager.get_default().disconnect(self._style_handler)
            self._style_handler = 0

    def _set_lid(self, v: float) -> None:
        self._lid = v
        self.queue_draw()

    def _set_case_vis(self, v: float) -> None:
        self._case_vis = v
        self.queue_draw()

    def _set_reveal(self, v: float) -> None:
        self._reveal = v
        self.queue_draw()

    def _set_lift(self, i: int, v: float) -> None:
        self._lift[i] = v
        self.queue_draw()

    def _set_bud_vis(self, i: int, v: float) -> None:
        self._bud_vis[i] = v
        self.queue_draw()

    def _animate(self, key: str, current: float, target: float,
                 setter, *, spring: bool = False, ms: int = 300) -> None:
        # Cancel any in-flight animation for this key BEFORE the epsilon
        # check: current may already equal target while an older animation
        # is still driving the value somewhere else.
        old = self._animations.pop(key, None)
        if old is not None:
            old.pause()
        if abs(current - target) < 0.001:
            return
        if not self.get_mapped():
            # Not on screen yet: apply the end state instantly.
            setter(target)
            return
        target_obj = Adw.CallbackAnimationTarget.new(setter)
        if spring:
            # Snappier than a "bouncy" default: settles in ~250 ms.
            params = Adw.SpringParams.new(0.82, 1.0, 520.0)
            anim = Adw.SpringAnimation.new(self, current, target, params,
                                           target_obj)
            anim.set_epsilon(0.002)
        else:
            anim = Adw.TimedAnimation.new(self, current, target, ms, target_obj)
            anim.set_easing(Adw.Easing.EASE_OUT_CUBIC)
        self._animations[key] = anim
        anim.play()

    # -- geometry -------------------------------------------------------------

    def do_measure(self, orientation: Gtk.Orientation,
                   _for_size: int) -> tuple[int, int, int, int]:
        if orientation == Gtk.Orientation.HORIZONTAL:
            size = int(self._height * _SCENE_W / _SCENE_H)
        else:
            size = self._height
        return size, size, -1, -1

    # -- drawing ----------------------------------------------------------------

    def do_snapshot(self, snapshot: Gtk.Snapshot) -> None:
        width, height = self.get_width(), self.get_height()
        if width <= 0 or height <= 0:
            return
        scale = min(width / _SCENE_W, height / _SCENE_H)

        snapshot.save()
        snapshot.translate(_point((width - _SCENE_W * scale) / 2,
                                  (height - _SCENE_H * scale) / 2))
        snapshot.scale(scale, scale)

        alpha = 0.40 if self._dimmed else 1.0
        snapshot.push_opacity(alpha * self._reveal)
        snapshot.translate(_point(0.0, _mix(10.0, 0.0, self._reveal)))

        shader = _Shader(snapshot, Adw.StyleManager.get_default().get_dark())
        if self._sprites is not None:
            self._draw_photo_scene(shader)
        elif self._variant == "max":
            self._draw_max(shader)
        else:
            self._draw_buds_scene(shader)

        snapshot.pop()
        snapshot.restore()

    # -- photo scene (sprite sets) ----------------------------------------------

    def _draw_texture_fit(self, sh: _Shader, texture: Gdk.Texture,
                          cx: float, cy: float, target_h: float,
                          mirror: bool = False) -> float:
        """Draw a texture scaled to target_h, centred at (cx, cy).

        Returns the drawn width (for shadow sizing).
        """
        tw, th = texture.get_width(), texture.get_height()
        w = target_h * tw / th
        s = sh.s
        s.save()
        s.translate(_point(cx, cy))
        if mirror:
            s.scale(-1.0, 1.0)
        rect = Graphene.Rect().init(-w / 2, -target_h / 2, w, target_h)
        s.append_texture(texture, rect)
        s.restore()
        return w

    def _draw_photo_scene(self, sh: _Shader) -> None:
        animating = self._state_mix < 0.999 and self._photo_prev is not None
        if animating:
            sh.s.push_opacity(1.0 - self._state_mix)
            self._draw_photo_state(sh, self._photo_prev, outgoing=True)
            sh.s.pop()
            sh.s.push_opacity(self._state_mix)
            self._draw_photo_state(sh, self._photo_state)
            sh.s.pop()
        else:
            self._draw_photo_state(sh, self._photo_state)

    def _draw_photo_state(self, sh: _Shader, state: str,
                          outgoing: bool = False) -> None:
        cx = _SCENE_W / 2
        sprites = self._sprites
        if state == "device":
            if sprites.device is None:
                return
            sh.ground_shadow(cx, 143.0, 54.0, 0.8)
            self._draw_texture_fit(sh, sprites.device, cx, 74.0, 134.0)
        elif state == "closed":
            # Device-only sets (headphones) have no case imagery.
            tex = sprites.case_closed or sprites.device
            if tex is None:
                return
            sh.ground_shadow(cx, 141.0, 52.0, 0.8)
            self._draw_texture_fit(sh, tex, cx, 78.0, 118.0)
        elif state == "stowed":
            if sprites.case_open is None:
                return
            sh.ground_shadow(cx, 143.0, 56.0, 0.8)
            self._draw_texture_fit(sh, sprites.case_open, cx, 74.0, 136.0)
        elif state == "mixed":
            worn_side = self._worn_side
            stowed_side = self._side_in_case
            case = sprites.seated.get(stowed_side)
            mirror = case is None and stowed_side == "right"
            case = case or sprites.case_one
            if case is None or not worn_side:
                return
            rise = max(self._lift)
            dy = _mix(20.0, 0.0, rise)
            sh.ground_shadow(cx + 52.0, 143.0, 46.0, 0.75)
            self._draw_texture_fit(sh, case, cx + 52.0, 76.0,
                                   128.0, mirror=mirror)
            tex, mirror = sprites.bud_for(1 if worn_side == "right" else -1)
            sh.ground_shadow(cx - 88.0, 139.0, 20.0, 0.5)
            self._draw_texture_fit(sh, tex, cx - 88.0, 72.0 + dy, 104.0,
                                   mirror=mirror)
        else:  # active — floating buds
            if sprites.bud_for(-1)[0] is None:
                return
            rise = max(self._lift)
            dy = _mix(20.0, 0.0, rise)
            if self._worn_count >= 2:
                if sprites.buds_pair is not None and not outgoing:
                    sh.ground_shadow(cx, 140.0, 50.0, 0.6)
                    self._draw_texture_fit(sh, sprites.buds_pair,
                                           cx, 72.0 + dy, 116.0)
                    return
                for side in (-1, 1):
                    tex, mirror = sprites.bud_for(side)
                    spacing = max(36.0, 56 * tex.get_width() / tex.get_height() + 7)
                    x = cx + side * spacing
                    sh.ground_shadow(x, 138.0, 22.0, 0.5)
                    self._draw_texture_fit(sh, tex, x, 72.0 + dy, 112.0,
                                           mirror=mirror)
                return
            # A single worn bud takes centre stage — and must be the side
            # that is actually awake.
            side = 1 if self._worn_side == "right" else -1
            tex, mirror = sprites.bud_for(side)
            sh.ground_shadow(cx, 138.0, 22.0, 0.5)
            self._draw_texture_fit(sh, tex, cx, 72.0 + dy, 112.0,
                                   mirror=mirror)

    # -- earbuds + case scene --------------------------------------------------

    def _draw_buds_scene(self, sh: _Shader) -> None:
        cx = _SCENE_W / 2
        case_top = _SCENE_H - _CASE_H - 14.0

        if self._case_vis > 0.01:
            sh.s.push_opacity(self._case_vis)
            self._draw_case_back(sh, cx, case_top)
            sh.s.pop()

        # Buds seated in the case must appear *behind* the case front, so
        # draw low buds first, then the case front, then floating buds.
        for i in (0, 1):
            if self._lift[i] < 0.55:
                self._draw_bud_slot(sh, i, cx, case_top)
        if self._case_vis > 0.01:
            sh.s.push_opacity(self._case_vis)
            self._draw_case_front(sh, cx, case_top)
            sh.s.pop()
        for i in (0, 1):
            if self._lift[i] >= 0.55:
                self._draw_bud_slot(sh, i, cx, case_top)

    def _draw_bud_slot(self, sh: _Shader, i: int, cx: float,
                       case_top: float) -> None:
        if self._bud_vis[i] < 0.01:
            return
        lift = self._lift[i]
        side = -1 if i == 0 else 1
        # Floating buds flank the case while it is shown (clear of the open
        # lid), and take centre stage when the case fades away.
        float_y = _mix(_FLOAT_Y + 28.0, 78.0, self._case_vis)
        float_x_off = _mix(_BUD_GAP, _CASE_W / 2 + 30.0, self._case_vis)
        seated_y = case_top + 11.0
        y = _mix(seated_y, float_y, lift)
        x = cx + side * _mix(_BUD_GAP * 0.62, float_x_off, lift)
        bud_scale = _mix(0.74, 1.0, lift) * _mix(0.85, 1.0, self._bud_vis[i])
        tilt = side * _mix(0.0, 8.0, lift)

        if lift > 0.6 and self._case_vis < 0.5:
            sh.ground_shadow(x, _SCENE_H - 16.0, 17.0 * lift,
                             0.4 * self._bud_vis[i])

        sh.s.save()
        sh.s.push_opacity(self._bud_vis[i])
        sh.s.translate(_point(x, y))
        sh.s.rotate(tilt)
        sh.s.scale(bud_scale, bud_scale)
        if side > 0:
            sh.s.scale(-1.0, 1.0)  # mirror the right bud
        self._draw_bud(sh, seated=lift < 0.55)
        sh.s.pop()
        sh.s.restore()

    def _draw_bud(self, sh: _Shader, seated: bool = False) -> None:
        """Draw one left-side bud centred at the origin, head at the top."""
        variant = self._variant

        body = Gsk.PathBuilder.new()
        if variant == "pro":
            head = (0.0, -8.0, 13.0, 12.0)
            stem = (-5.4, -2.0, 10.8, 24.0, 5.2)
            bbox = Graphene.Rect().init(-14.0, -21.0, 28.0, 44.0)
        elif variant == "classic_long":
            head = (0.0, -12.0, 10.6, 10.0)
            stem = (-4.4, -6.0, 8.8, 34.0, 4.4)
            bbox = Graphene.Rect().init(-12.0, -23.0, 24.0, 52.0)
        else:  # classic_short
            head = (0.0, -10.0, 12.2, 11.2)
            stem = (-5.0, -4.0, 10.0, 26.0, 5.0)
            bbox = Graphene.Rect().init(-13.0, -22.0, 26.0, 46.0)

        # Build the union silhouette.
        hx, hy, hrx, hry = head
        k = 0.5522847
        body.move_to(hx + hrx, hy)
        body.cubic_to(hx + hrx, hy + k * hry, hx + k * hrx, hy + hry, hx, hy + hry)
        body.cubic_to(hx - k * hrx, hy + hry, hx - hrx, hy + k * hry, hx - hrx, hy)
        body.cubic_to(hx - hrx, hy - k * hry, hx - k * hrx, hy - hry, hx, hy - hry)
        body.cubic_to(hx + k * hrx, hy - hry, hx + hrx, hy - k * hry, hx + hrx, hy)
        body.close()
        sx, sy, sw, shh, sr = stem
        rect = Graphene.Rect().init(sx, sy, sw, shh)
        rounded = Gsk.RoundedRect()
        rounded.init_from_rect(rect, sr)
        body.add_rounded_rect(rounded)
        silhouette = body.to_path()

        # Materials: cast shadow, base plastic, occlusion, highlight, speculars.
        sh.cast_shadow(silhouette)
        sh.plastic(silhouette, bbox)
        sh.occlusion_bottom(silhouette, bbox,
                            0.12 if not sh.dark else 0.16)
        sh.s.push_fill(silhouette, Gsk.FillRule.WINDING)
        sh.s.append_radial_gradient(
            bbox, _point(hx - hrx * 0.35, hy - hry * 0.45),
            hrx * 1.15, hry * 1.15, 0.0, hrx * 1.15,
            _stops((0.0, _rgba(1, 1, 1, 0.85)), (1.0, _rgba(1, 1, 1, 0.0))))
        sh.s.pop()
        sh.specular(hx - hrx * 0.30, hy - hry * 0.52, hrx * 0.34,
                    hry * 0.22, 0.9, 2.2)
        # Stem edge light.
        sh.specular(sx + 2.2, sy + shh * 0.45, 1.1, shh * 0.32, 0.35, 1.6)

        # Ear tip (pro) / driver mesh (classic) on the ear-facing side.
        # Hidden while the bud sits in the case (tips point down into it).
        if not seated:
            if variant == "pro":
                tip_cx, tip_cy = hx - hrx * 0.74, hy - 2.2
                tip = _ellipse_path(tip_cx, tip_cy, 4.4, 5.6)
                tip_bounds = Graphene.Rect().init(tip_cx - 5, tip_cy - 6, 10, 12)
                sh.s.push_fill(tip, Gsk.FillRule.WINDING)
                sh.s.append_radial_gradient(
                    tip_bounds, _point(tip_cx - 1.2, tip_cy - 1.6),
                    5.0, 6.0, 0.0, 6.0,
                    _stops((0.0, _rgba(0.86, 0.86, 0.90, 1)),
                           (0.62, _rgba(0.72, 0.72, 0.78, 1)),
                           (1.0, _rgba(0.58, 0.58, 0.65, 1))))
                sh.s.pop()
                sh.blur_fill(_ellipse_path(tip_cx - 0.6, tip_cy - 0.4, 1.7, 2.3),
                             _rgba(0.28, 0.28, 0.33, 0.55), 1.0)
            else:
                mesh = _ellipse_path(hx - hrx * 0.62, hy - 1.2, 3.0, 3.9)
                sh.blur_fill(mesh, _rgba(0.55, 0.55, 0.62, 0.55), 1.0)

        # Stem foot (mic band).
        foot_y = sy + shh - 4.6
        foot = _rounded_rect_path(sx + 1.2, foot_y, sw - 2.4, 3.0, 1.5)
        sh.s.append_fill(foot, Gsk.FillRule.WINDING,
                         _rgba(0.60, 0.60, 0.66, 0.85))

    # -- case -------------------------------------------------------------------

    def _draw_case_back(self, sh: _Shader, cx: float, top: float) -> None:
        """Ground shadow, interior, and the (animated) lid."""
        x = cx - _CASE_W / 2
        sh.ground_shadow(cx, top + _CASE_H + 5.0, _CASE_W * 0.55)

        # Interior seen through the open top: dark well with an inner lip.
        inner = _rounded_rect_path(x + 5.0, top + 4.0, _CASE_W - 10.0,
                                   _CASE_H * 0.5, 10.0)
        inner_bounds = Graphene.Rect().init(x + 5.0, top + 4.0,
                                            _CASE_W - 10.0, _CASE_H * 0.5)
        sh.fill_v(inner, inner_bounds, _stops(
            (0.0, _rgba(0.24, 0.24, 0.28, 1)),
            (1.0, _rgba(0.45, 0.45, 0.51, 1))))
        for side in (-1, 1):
            slot = _ellipse_path(cx + side * _BUD_GAP * 0.62, top + 14.0,
                                 9.2, 5.2)
            sh.blur_fill(slot, _rgba(0.08, 0.08, 0.10, 0.85), 1.4)

        # Lid: rises and tips back as `lid` goes 0 → 1.
        lid = self._lid
        s = sh.s
        s.save()
        s.translate(_point(cx, top + _LID_H))
        s.translate(_point(0.0, -_mix(0.0, _LID_H + 15.0, lid)))
        s.rotate(-8.0 * lid)
        s.scale(1.0, _mix(1.0, 0.94, lid))
        lid_bounds = Graphene.Rect().init(-_CASE_W / 2, -_LID_H,
                                          _CASE_W, _LID_H + 8.0)
        lid_path = _rounded_rect_path(-_CASE_W / 2, -_LID_H, _CASE_W,
                                      _LID_H + 8.0, 16.0)
        sh.plastic(lid_path, lid_bounds)
        # Glossy sweep across the lid top.
        sweep = _rounded_rect_path(-_CASE_W / 2 + 8.0, -_LID_H + 3.0,
                                   _CASE_W - 16.0, 7.0, 3.5)
        sh.blur_fill(sweep, _rgba(1, 1, 1, 0.75), 2.4)
        # Underside edge (hinge shadow).
        under = _rounded_rect_path(-_CASE_W / 2 + 3.0, 3.4,
                                   _CASE_W - 6.0, 4.6, 2.3)
        under_bounds = Graphene.Rect().init(-_CASE_W / 2 + 3.0, 3.4,
                                            _CASE_W - 6.0, 4.6)
        sh.fill_v(under, under_bounds, _stops(
            (0.0, _rgba(0.55, 0.55, 0.60, 1)),
            (1.0, _rgba(0.36, 0.36, 0.41, 1))))
        s.restore()

    def _draw_case_front(self, sh: _Shader, cx: float, top: float) -> None:
        x = cx - _CASE_W / 2
        bounds = Graphene.Rect().init(x, top + 10.0, _CASE_W, _CASE_H - 10.0)
        body_path = _rounded_rect_path(x, top + 10.0, _CASE_W,
                                       _CASE_H - 10.0, 16.0)
        sh.plastic(body_path, bounds)
        sh.occlusion_bottom(body_path, bounds,
                            0.14 if not sh.dark else 0.18)
        # Opening lip: bright edge right under the rim.
        lip = _rounded_rect_path(x + 3.0, top + 10.5,
                                 _CASE_W - 6.0, 3.0, 1.5)
        sh.blur_fill(lip, _rgba(1, 1, 1, 0.7), 1.2)

        # Status LED with a soft glow while the case reports.
        led_y = top + _CASE_H * 0.62
        lit = self._lid > 0.5 and not self._dimmed
        if lit:
            accent = self.get_color()
            sh.blur_fill(_ellipse_path(cx, led_y, 4.6, 4.6),
                         _rgba(accent.red, accent.green, accent.blue, 0.55), 3.0)
            core = _rgba(accent.red, accent.green, accent.blue, 0.95)
        else:
            core = _rgba(0.62, 0.62, 0.68, 0.9)
        sh.s.append_fill(_ellipse_path(cx, led_y, 2.4, 2.4),
                         Gsk.FillRule.WINDING, core)

    # -- AirPods Max --------------------------------------------------------------

    def _draw_max(self, sh: _Shader) -> None:
        s = sh.s
        cx, cy = _SCENE_W / 2, _SCENE_H / 2 + 8.0
        sh.ground_shadow(cx, _SCENE_H - 11.0, 66.0)

        # Headband: gradient-shaded thick arc via a stroke mask.
        band = Gsk.PathBuilder.new()
        band.move_to(cx - 46.0, cy - 6.0)
        band.cubic_to(cx - 46.0, cy - 58.0, cx + 46.0, cy - 58.0,
                      cx + 46.0, cy - 6.0)
        band_path = band.to_path()
        band_bounds = Graphene.Rect().init(cx - 60.0, cy - 66.0, 120.0, 70.0)
        band_stroke = Gsk.Stroke.new(11.0)
        band_stroke.set_line_cap(Gsk.LineCap.ROUND)
        s.push_stroke(band_path, band_stroke)
        s.append_linear_gradient(
            band_bounds, _point(cx, cy - 66.0), _point(cx, cy - 4.0),
            _stops((0.0, sh.plastic_top),
                   (0.6, _rgba(0.90, 0.90, 0.925, 1)),
                   (1.0, sh.plastic_bot)))
        s.pop()
        # Band top sheen.
        sheen = Gsk.Stroke.new(3.4)
        sheen.set_line_cap(Gsk.LineCap.ROUND)
        s.push_blur(1.6)
        s.push_stroke(band_path, sheen)
        s.append_linear_gradient(
            band_bounds, _point(cx - 40, cy - 60), _point(cx + 40, cy - 60),
            _stops((0.0, _rgba(1, 1, 1, 0.0)), (0.4, _rgba(1, 1, 1, 0.9)),
                   (0.75, _rgba(1, 1, 1, 0.1)), (1.0, _rgba(1, 1, 1, 0.0))))
        s.pop()
        s.pop()

        # Cups: domed shells with cushion rings.
        for side in (-1, 1):
            x = cx + side * 46.0
            shell = _rounded_rect_path(x - 17.0, cy - 12.0, 34.0, 46.0, 15.0)
            shell_bounds = Graphene.Rect().init(x - 17.0, cy - 12.0, 34.0, 46.0)
            s.push_fill(shell, Gsk.FillRule.WINDING)
            s.append_radial_gradient(
                shell_bounds, _point(x - 6.0 * side, cy + 2.0),
                26.0, 32.0, 0.0, 30.0,
                _stops((0.0, sh.plastic_top),
                       (0.62, _rgba(0.90, 0.90, 0.925, 1)),
                       (1.0, sh.plastic_bot)))
            s.pop()
            sh.occlusion_bottom(shell, shell_bounds, 0.12)
            sh.specular(x - 5.0 * side, cy - 4.0, 5.0, 8.0, 0.55, 2.6)
            # Cushion: dark torus reading.
            cushion = _rounded_rect_path(x - 12.0, cy - 7.0, 24.0, 36.0, 11.0)
            cushion_bounds = Graphene.Rect().init(x - 12.0, cy - 7.0, 24.0, 36.0)
            sh.fill_v(cushion, cushion_bounds, _stops(
                (0.0, _rgba(0.60, 0.60, 0.66, 1)),
                (0.5, _rgba(0.48, 0.48, 0.54, 1)),
                (1.0, _rgba(0.36, 0.36, 0.42, 1))))
            hole = _rounded_rect_path(x - 7.0, cy - 1.0, 14.0, 24.0, 7.0)
            sh.blur_fill(hole, _rgba(0.22, 0.22, 0.27, 0.75), 2.0)
