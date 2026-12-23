"""The hero device view: battery rings, wear status, noise control."""

from __future__ import annotations

import logging
import time
from typing import TYPE_CHECKING

import gi

gi.require_version("Gtk", "4.0")
gi.require_version("Adw", "1")
gi.require_version("Pango", "1.0")

from gi.repository import Adw, GLib, Gtk, Pango

from .client import AuricleClient
from .device_art import DeviceArt, _SpriteSet, profile_for, variant_for
from .widgets import BatteryCell, SegmentedControl

if TYPE_CHECKING:
    from .window import AuricleWindow

log = logging.getLogger(__name__)

_NOISE_MODES = (
    ("off", "Off", "action-unavailable-symbolic"),
    ("transparency", "Transparency", "audio-input-microphone-symbolic"),
    ("adaptive", "Adaptive", "emblem-synchronizing-symbolic"),
    ("anc", "Cancellation", "audio-volume-muted-symbolic"),
)

_EAR_KNOWN = {"in_ear", "out_of_ear", "in_case", "disconnected"}

# On/off accessory settings, in display order. A row is shown only when the
# device reports that setting (see docs/IPC.md, DeviceState.settings).
_DEVICE_SETTINGS = (
    ("conversation_awareness", "Conversation Awareness"),
    ("adaptive_volume", "Personalized Volume"),
    ("volume_swipe", "Volume Control"),
    ("one_bud_anc", "Noise Control With One Bud"),
    ("ear_detection", "Automatic Ear Detection"),
)

# 0–100 accessory settings, shown only when the device reports them.
_DEVICE_LEVELS = (
    ("tone_volume", "Tone Volume"),
)


def _wear_summary(ear: dict | None) -> str | None:
    """Summarize primary/secondary wear state, or None to hide the chip."""
    ear = ear or {}
    states = [ear.get("primary", "unknown"), ear.get("secondary", "unknown")]
    known = [s for s in states if s in _EAR_KNOWN]
    if not known:
        return None
    in_ear = known.count("in_ear")
    in_case = known.count("in_case")
    if in_ear == 2:
        return "Both in ear"
    if in_ear == 1:
        return "One bud out"
    if in_case == len(known):
        return "In case"
    if all(s == "disconnected" for s in known):
        return None
    return "Buds out"


class DevicePage(Gtk.Box):
    """Vertical, centred device view driven entirely by state events."""

    def __init__(self, client: AuricleClient, window: "AuricleWindow") -> None:
        super().__init__(orientation=Gtk.Orientation.VERTICAL, spacing=0)
        self._client = client
        self._window = window
        self._address: str | None = None
        self._badge_variant: tuple[str, str] | None = None
        self._device: dict = {}
        # One accessory write at a time. A successful IPC reply only
        # acknowledges delivery, so keep the last device report on screen.
        self._pending: tuple[str, str, str | int] | None = None
        self._accepted = False
        self._deadline = 0
        self._syncing_settings = False
        self._level_timers: dict[str, int] = {}

        self._banner = Adw.Banner(
            title="Limited info — control channel unavailable")
        self._banner.set_button_label("Diagnose")
        self._banner.connect("button-clicked", self._on_diagnose)
        self.append(self._banner)

        body = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=4,
                       margin_top=18, margin_bottom=18,
                       margin_start=20, margin_end=20, vexpand=True)
        self.append(body)

        self._name_label = Gtk.Label(wrap=False, justify=Gtk.Justification.CENTER)
        self._name_label.set_ellipsize(Pango.EllipsizeMode.END)
        self._name_label.add_css_class("title-2")
        self._name_label.add_css_class("device-name")
        body.append(self._name_label)

        self._model_label = Gtk.Label()
        self._model_label.add_css_class("caption")
        self._model_label.add_css_class("dim-label")
        body.append(self._model_label)

        self._art = DeviceArt(height=126)
        self._art.set_halign(Gtk.Align.CENTER)
        self._art.set_margin_top(10)
        body.append(self._art)

        self._stack = Gtk.Stack(
            transition_type=Gtk.StackTransitionType.CROSSFADE,
            transition_duration=200, vexpand=True,
            vhomogeneous=False, hhomogeneous=False)
        body.append(self._stack)
        self._stack.add_named(self._build_connected_view(), "connected")
        self._stack.add_named(self._build_disconnected_view(), "disconnected")

        body.append(self._build_footer())

    # -- construction -----------------------------------------------------

    def _build_connected_view(self) -> Gtk.Widget:
        box = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=18,
                      valign=Gtk.Align.CENTER, vexpand=True,
                      margin_top=18, margin_bottom=6)

        rings = Gtk.Box(orientation=Gtk.Orientation.HORIZONTAL, spacing=26,
                        halign=Gtk.Align.CENTER)
        self._left_cell = BatteryCell("Left earbud", diameter=100,
                                      line_width=7.0)
        self._case_cell = BatteryCell("Case", diameter=86, line_width=6.5,
                                      emphasis=False)
        self._right_cell = BatteryCell("Right earbud", diameter=100,
                                       line_width=7.0)
        for cell in (self._left_cell, self._case_cell, self._right_cell):
            rings.append(cell)
        box.append(rings)

        self._wear_chip = Gtk.Label(halign=Gtk.Align.CENTER, visible=False)
        self._wear_chip.add_css_class("caption")
        self._wear_chip.add_css_class("wear-chip")
        box.append(self._wear_chip)

        self._noise_group = Gtk.Box(orientation=Gtk.Orientation.VERTICAL,
                                    spacing=10, margin_top=10, visible=False)
        noise_heading = Gtk.Label(label="Noise Control",
                                  halign=Gtk.Align.CENTER)
        noise_heading.add_css_class("caption-heading")
        noise_heading.add_css_class("dim-label")
        self._noise_group.append(noise_heading)

        self._noise_control = SegmentedControl(
            [(mode, icon, label) for mode, label, icon in _NOISE_MODES],
            on_changed=self._on_noise_selected)
        self._noise_control.set_halign(Gtk.Align.CENTER)
        self._noise_group.append(self._noise_control)
        box.append(self._noise_group)

        # Accessory settings. Rows appear only for settings this device
        # actually reports, so a model that lacks one never shows a control
        # that would do nothing.
        self._settings_group = Gtk.Box(orientation=Gtk.Orientation.VERTICAL,
                                       spacing=0, margin_top=16,
                                       visible=False)
        self._settings_group.add_css_class("settings-card")
        self._setting_rows: dict[str, Gtk.Switch] = {}
        for key, title in _DEVICE_SETTINGS:
            # Vertical space comes from CSS padding, not margins: a margin
            # sits OUTSIDE the border box, which would leave the row's
            # separator line touching the label and switch.
            row = Gtk.Box(orientation=Gtk.Orientation.HORIZONTAL, spacing=12,
                          margin_start=16, margin_end=16, visible=False)
            row.add_css_class("setting-row")
            label = Gtk.Label(label=title, xalign=0.0, hexpand=True)
            label.add_css_class("setting-label")
            label.set_ellipsize(Pango.EllipsizeMode.END)
            row.append(label)
            switch = Gtk.Switch(valign=Gtk.Align.CENTER)
            switch.connect("state-set", self._on_setting_toggled, key)
            row.append(switch)
            self._setting_rows[key] = switch
            self._settings_group.append(row)

        # Spatial audio is a property of the renderer rather than the
        # accessory, so it does not come from _DEVICE_SETTINGS. It carries a
        # subtitle because the feature can be genuinely unavailable (no
        # ffmpeg, no HRTF data) and a dead switch with no explanation is
        # worse than no switch.
        self._spatial_row = Gtk.Box(orientation=Gtk.Orientation.HORIZONTAL,
                                    spacing=12, margin_start=16,
                                    margin_end=16, visible=False)
        self._spatial_row.add_css_class("setting-row")
        spatial_text = Gtk.Box(orientation=Gtk.Orientation.VERTICAL,
                               spacing=1, hexpand=True)
        spatial_label = Gtk.Label(label="Spatial Audio", xalign=0.0)
        spatial_label.add_css_class("setting-label")
        spatial_label.set_ellipsize(Pango.EllipsizeMode.END)
        spatial_text.append(spatial_label)
        self._spatial_hint = Gtk.Label(xalign=0.0, visible=False, wrap=True)
        self._spatial_hint.add_css_class("setting-hint")
        self._spatial_hint.set_ellipsize(Pango.EllipsizeMode.END)
        spatial_text.append(self._spatial_hint)
        self._spatial_row.append(spatial_text)
        self._spatial_switch = Gtk.Switch(valign=Gtk.Align.CENTER)
        self._spatial_switch.connect("state-set", self._on_spatial_toggled)
        self._spatial_row.append(self._spatial_switch)
        self._settings_group.append(self._spatial_row)
        self._spatial_pending: float = 0.0

        # 0–100 settings render as sliders, again only when reported.
        self._level_rows: dict[str, Gtk.Scale] = {}
        for key, title in _DEVICE_LEVELS:
            row = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=2,
                          margin_start=16, margin_end=16, visible=False)
            row.add_css_class("setting-row")
            label = Gtk.Label(label=title, xalign=0.0)
            label.add_css_class("setting-label")
            row.append(label)
            scale = Gtk.Scale.new_with_range(
                Gtk.Orientation.HORIZONTAL, 0, 100, 5)
            scale.set_draw_value(False)
            scale.set_hexpand(True)
            scale.connect("value-changed", self._on_level_changed, key)
            row.append(scale)
            self._level_rows[key] = scale
            self._settings_group.append(row)
        box.append(self._settings_group)

        self._disconnect_button = Gtk.Button(label="Disconnect",
                                             halign=Gtk.Align.CENTER,
                                             margin_top=10)
        self._disconnect_button.add_css_class("flat")
        self._disconnect_button.add_css_class("dim-label")
        self._disconnect_button.add_css_class("quiet-action")
        self._disconnect_button.connect("clicked", self._on_disconnect)
        box.append(self._disconnect_button)
        return box

    def _build_disconnected_view(self) -> Gtk.Widget:
        box = Gtk.Box(orientation=Gtk.Orientation.VERTICAL, spacing=12,
                      valign=Gtk.Align.CENTER, vexpand=True,
                      margin_top=24, margin_bottom=24)
        hint = Gtk.Label(label="Paired but not connected")
        hint.add_css_class("dim-label")
        box.append(hint)

        self._connect_button = Gtk.Button(halign=Gtk.Align.CENTER,
                                          margin_top=8)
        self._connect_button.add_css_class("pill")
        self._connect_button.add_css_class("suggested-action")
        inner = Gtk.Box(orientation=Gtk.Orientation.HORIZONTAL, spacing=8,
                        halign=Gtk.Align.CENTER)
        self._connect_spinner = Gtk.Spinner(visible=False)
        self._connect_label = Gtk.Label(label="Connect")
        inner.append(self._connect_spinner)
        inner.append(self._connect_label)
        self._connect_button.set_child(inner)
        self._connect_button.connect("clicked", self._on_connect)
        box.append(self._connect_button)
        return box

    def _build_footer(self) -> Gtk.Widget:
        footer = Gtk.Box(orientation=Gtk.Orientation.HORIZONTAL, spacing=12,
                         halign=Gtk.Align.CENTER, margin_top=12)
        for label, action in (("Preferences", "app.preferences"),
                              ("Diagnostics", "app.diagnostics")):
            button = Gtk.Button(label=label)
            button.add_css_class("flat")
            button.set_action_name(action)
            footer.append(button)
        return footer

    # -- state ------------------------------------------------------------

    def clear_device(self) -> None:
        """Discard deferred writes before a disconnect or device change."""
        for source in self._level_timers.values():
            GLib.source_remove(source)
        self._level_timers.clear()
        if self._pending:
            self._finish_change("Connection changed before AirPods confirmed.")
        self._address = None
        self._device = {}

    def _finish_change(self, error: str = "") -> None:
        if self._deadline:
            GLib.source_remove(self._deadline)
            self._deadline = 0
        self._pending = None
        self._accepted = False
        if error:
            self._window.show_toast(error)

    def _request_change(self, method: str, params: dict, group: str,
                        key: str, value: str | int) -> None:
        if not self._address or self._pending or not self._device.get("aap_connected"):
            return
        change = (group, key, value)
        self._pending = change

        def expired() -> bool:
            self._deadline = 0
            if key == "noise_mode":
                title = next(label for mode, label, _ in _NOISE_MODES if mode == value)
                message = f"AirPods did not confirm {title}. Showing the last reported mode."
            else:
                message = "AirPods did not confirm the change. Showing the last reported value."
            self._finish_change(message)
            self.update(self._device)
            return GLib.SOURCE_REMOVE

        def done(_result: object, error: dict | None) -> None:
            if self._pending is not change:
                return
            if error is not None:
                self._finish_change(error.get("message") or "Could not change setting")
            else:
                self._accepted = True
            self.update(self._device)

        self._deadline = GLib.timeout_add(3000 if key == "noise_mode" else 5000, expired)
        self.update(self._device)
        self._client.call(method, {"address": self._address, **params}, done)

    def update(self, device: dict) -> None:
        """Refresh every widget from a device dict (single source of truth)."""
        connected = bool(device.get("connected"))
        aap = bool(device.get("aap_connected"))
        if self._address != device.get("address") or not connected or not aap:
            self.clear_device()
        self._address = device.get("address")
        self._device = device
        if self._pending and self._accepted:
            group, key, target = self._pending
            report = (device.get(group) or {}) if group else device
            if report.get(key) == target:
                self._finish_change()
        self._name_label.set_label(device.get("name") or "AirPods")
        self._art.update_state(device)

        connecting = bool(device.get("connecting"))
        if self._pending:
            status = "Waiting for AirPods…"
        elif connected:
            status = "Connected"
        elif connecting:
            status = "Connecting…"
        else:
            status = "Not connected"
        model = device.get("model") or "Unknown model"
        self._model_label.set_label(f"{model} · {status}")

        self._banner.set_revealed(connected and not aap)
        self._stack.set_visible_child_name(
            "connected" if connected else "disconnected")

        if connected:
            enabled = aap and not self._pending
            self._noise_control.set_sensitive(enabled)
            for control in (*self._setting_rows.values(), *self._level_rows.values()):
                control.set_sensitive(enabled)
            battery = device.get("battery") or {}
            single = device.get("model_kind") == "airpods_max"
            self._left_cell.set_tooltip_text("Headphones" if single else "Left earbud")
            self._case_cell.set_visible(not single)
            self._right_cell.set_visible(not single)
            self._update_ring_badges(device)
            self._left_cell.set_battery(battery.get("left"))
            self._case_cell.set_battery(battery.get("case"))
            self._right_cell.set_battery(battery.get("right"))
            self._update_wear(device)
            self._update_noise(device)
            self._update_conversation(device)
        else:
            self._connect_spinner.set_visible(connecting)
            if connecting:
                self._connect_spinner.start()
            else:
                self._connect_spinner.stop()
            self._connect_label.set_label(
                "Connecting…" if connecting else "Connect")
            self._connect_button.set_sensitive(not connecting)

    def _update_ring_badges(self, device: dict) -> None:
        """Place the device photos inside the battery rings."""
        variant = variant_for(device.get("model_kind", ""),
                              device.get("model", ""))
        profile = profile_for(device)
        if (variant, profile) == self._badge_variant:
            return
        self._badge_variant = (variant, profile)
        sprites = _SpriteSet.load(variant, profile)
        if sprites is None or sprites.device is not None:
            # No photo set (or a single-image device like headphones):
            # keep the rings clean.
            for cell in (self._left_cell, self._case_cell, self._right_cell):
                cell.set_texture(None)
            return
        tex, mirror = sprites.bud_for(-1)
        self._left_cell.set_texture(tex, mirror)
        tex, mirror = sprites.bud_for(1)
        self._right_cell.set_texture(tex, mirror)
        self._case_cell.set_texture(sprites.case_closed)

    def _update_wear(self, device: dict) -> None:
        capabilities = device.get("capabilities") or {}
        summary = None
        if capabilities.get("ear_detection"):
            summary = _wear_summary(device.get("ear"))
        self._wear_chip.set_visible(summary is not None)
        if summary is not None:
            self._wear_chip.set_label(summary)

    def _update_noise(self, device: dict) -> None:
        capabilities = device.get("capabilities") or {}
        supported = bool(capabilities.get("noise_control"))
        self._noise_group.set_visible(supported)
        if not supported:
            return
        self._noise_control.set_item_visible(
            "adaptive", bool(capabilities.get("adaptive_mode")))
        allow_off = (bool(device.get("aap_connected"))
                     and (device.get("settings") or {}).get("allow_off") == "on")
        self._noise_control.set_item_visible("off", allow_off)
        mode = device.get("noise_mode", "unknown")
        if mode == "off" and not allow_off:
            mode = None
        self._noise_control.set_active_id(
            mode if mode in ("off", "transparency", "adaptive", "anc")
            else None)

    def _update_conversation(self, device: dict) -> None:
        """Show a switch for each on/off setting the device reports."""
        reported = device.get("settings") or {}
        any_shown = False
        for key, switch in self._setting_rows.items():
            state = reported.get(key)
            row = switch.get_parent()
            row.set_visible(state in ("on", "off"))
            if state not in ("on", "off"):
                continue
            any_shown = True
            self._syncing_settings = True
            try:
                switch.set_state(state == "on")
                switch.set_active(state == "on")
            finally:
                self._syncing_settings = False

        levels = device.get("levels") or {}
        for key, scale in self._level_rows.items():
            value = levels.get(key)
            scale.get_parent().set_visible(isinstance(value, int))
            if not isinstance(value, int):
                continue
            any_shown = True
            if key in self._level_timers or (self._pending and self._pending[:2] == ("levels", key)):
                continue
            self._syncing_settings = True
            try:
                scale.set_value(value)
            finally:
                self._syncing_settings = False
        self._settings_group.set_visible(any_shown)

    # -- interaction ------------------------------------------------------

    def _on_setting_toggled(self, _switch: Gtk.Switch, active: bool,
                            key: str) -> bool:
        if self._syncing_settings or self._address is None:
            return False
        self._request_change("set_device_setting", {"key": key, "enabled": active},
                             "settings", key, "on" if active else "off")
        return True

    def _on_spatial_toggled(self, _switch: Gtk.Switch, active: bool) -> bool:
        if self._syncing_settings or self._address is None:
            return False
        # Enabling derives the impulse responses the first time, which takes a
        # few seconds; hold the switch where the user put it until the daemon
        # confirms rather than letting it snap back mid-generation.
        self._spatial_pending = time.monotonic() + 30.0

        def done(_result: object, error: dict | None) -> None:
            self._spatial_pending = 0.0
            if error is not None:
                self._window.show_toast(
                    error.get("message", "Could not change Spatial Audio"))

        self._client.call("set_spatial_audio",
                          {"address": self._address, "enabled": active, "auto_route": active}, done)
        return False

    def update_spatial(self, spatial: dict | None, capabilities: dict | None = None) -> None:
        """Reflect renderer state, which is global rather than per-device."""
        spatial = spatial or {}

        # Hidden entirely on models with no motion sensors. The renderer would
        # still produce a binaural mix there, but the point of the feature is a
        # stage that holds still while your head moves -- offering it on the
        # first two AirPods generations promises something the hardware cannot
        # do. Matches how unsupported noise-control modes are hidden rather
        # than shown greyed out.
        if not (capabilities or {}).get("head_tracking"):
            self._spatial_row.set_visible(False)
            return

        available = bool(spatial.get("available"))
        self._spatial_row.set_visible(True)

        reason = spatial.get("reason") or ""
        fix = spatial.get("fix") or ""
        hint = ""
        if not available and reason:
            hint = f"{reason} — {fix}" if fix else reason
        elif spatial.get("enabled") and not spatial.get("active"):
            # Intent and reality disagree: say so instead of showing a switch
            # that claims to be on while nothing is being spatialised.
            hint = "Starting…"
        elif spatial.get("active") and not spatial.get("default_output"):
            hint = "Select Auricle Spatial Audio in sound settings."
        self._spatial_hint.set_text(hint)
        self._spatial_hint.set_visible(bool(hint))

        self._spatial_switch.set_sensitive(available)
        if time.monotonic() < self._spatial_pending:
            return  # the user just acted; do not fight them
        self._syncing_settings = True
        try:
            self._spatial_switch.set_active(bool(spatial.get("enabled")))
        finally:
            self._syncing_settings = False

    def _on_level_changed(self, scale: Gtk.Scale, key: str) -> None:
        if self._syncing_settings or self._address is None:
            return
        # Debounce: dragging a slider emits continuously, and each write is
        # a frame on the accessory's control channel.
        if source := self._level_timers.pop(key, 0):
            GLib.source_remove(source)

        def flush() -> bool:
            self._level_timers.pop(key, None)
            value = int(round(scale.get_value()))

            self._request_change("set_device_level", {"key": key, "value": value},
                                 "levels", key, value)
            return GLib.SOURCE_REMOVE

        self._level_timers[key] = GLib.timeout_add(250, flush)

    def _on_noise_selected(self, mode: str) -> None:
        self._request_change("set_noise_mode", {"mode": mode}, "", "noise_mode", mode)

    def _on_connect(self, _button: Gtk.Button) -> None:
        if self._address is not None:
            self._client.call("connect_device", {"address": self._address},
                              self._on_call_done)

    def _on_disconnect(self, _button: Gtk.Button) -> None:
        if self._address is not None:
            self._client.call("disconnect_device", {"address": self._address},
                              self._on_call_done)

    def _on_diagnose(self, _banner: Adw.Banner) -> None:
        self._window.push_diagnostics()

    def _on_call_done(self, _result: object, error: dict | None) -> None:
        if error is not None:
            self._window.show_toast(error.get("message", "Request failed"))
