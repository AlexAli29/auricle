"""Preferences dialog bound to daemon settings over IPC."""

from __future__ import annotations

import logging

import gi

gi.require_version("Gtk", "4.0")
gi.require_version("Adw", "1")

from gi.repository import Adw, GLib

from .client import AuricleClient

log = logging.getLogger(__name__)

_SPIN_DEBOUNCE_MS = 400


class AuriclePreferences(Adw.PreferencesDialog):
    """Preferences dialog whose rows mirror the daemon's Settings object.

    Local edits are pushed with ``set_settings`` (one key at a time,
    SpinRow debounced); responses reconcile every row except keys with an
    edit still in flight, so the user's changes are never fought.
    """

    def __init__(self, client: AuricleClient) -> None:
        super().__init__(title="Preferences")
        self._client = client
        self._updating = False
        self._pending: dict[str, int] = {}
        client.connect("settings-updated",
                       lambda _c, settings: self._apply(settings or {}))
        self._spin_source = 0

        page = Adw.PreferencesPage()
        self.add(page)

        behavior = Adw.PreferencesGroup(title="Behavior")
        page.add(behavior)
        self._auto_pause = self._switch_row(
            behavior, "auto_pause", "Pause on removal",
            "Pause media when a bud leaves the ear")
        self._auto_resume = self._switch_row(
            behavior, "auto_resume", "Resume on insert",
            "Resume playback when the bud returns")
        self._single_ear = self._switch_row(
            behavior, "pause_on_single_ear", "Pause when one bud is removed",
            "When off, playback only pauses when both buds are removed")

        notifications = Adw.PreferencesGroup(title="Notifications")
        page.add(notifications)
        self._notify_connect = self._switch_row(
            notifications, "notify_connect", "Connection notifications",
            "Show battery levels when earbuds connect")
        self._notify_low = self._switch_row(
            notifications, "notify_low_battery", "Low battery warnings", None)
        self._threshold = Adw.SpinRow.new_with_range(5, 50, 5)
        self._threshold.set_title("Low battery threshold")
        self._threshold.set_subtitle("Percent")
        self._threshold.connect("notify::value", self._on_spin_changed)
        notifications.add(self._threshold)

        system = Adw.PreferencesGroup(title="System")
        page.add(system)
        self._fast_updates = self._switch_row(
            system, "fast_updates", "Instant updates",
            "React to lid and wear changes the moment they happen, using "
            "nearby broadcasts. Requires a restart of the background service.")
        self._tray = self._switch_row(
            system, "tray_enabled", "Show tray icon", None)

        self._switch_rows = {
            "auto_pause": self._auto_pause,
            "auto_resume": self._auto_resume,
            "pause_on_single_ear": self._single_ear,
            "notify_connect": self._notify_connect,
            "notify_low_battery": self._notify_low,
            "fast_updates": self._fast_updates,
            "tray_enabled": self._tray,
        }

    def _switch_row(self, group: Adw.PreferencesGroup, key: str,
                    title: str, subtitle: str | None) -> Adw.SwitchRow:
        row = Adw.SwitchRow(title=title)
        if subtitle:
            row.set_subtitle(subtitle)
        row.connect("notify::active", self._on_switch_changed, key)
        group.add(row)
        return row

    # -- syncing ----------------------------------------------------------

    def refresh(self) -> None:
        """Fetch current settings from the daemon and apply them."""
        self._client.call("get_settings", None, self._on_settings)

    def _on_settings(self, result: object, error: dict | None) -> None:
        if error is not None:
            self.add_toast(Adw.Toast(title=error.get(
                "message", "Could not load settings")))
            return
        if isinstance(result, dict):
            self._apply(result)

    def _apply(self, settings: dict) -> None:
        """Apply daemon settings to rows, skipping in-flight edits."""
        self._updating = True
        try:
            for key, row in self._switch_rows.items():
                if key in settings and not self._pending.get(key):
                    row.set_active(bool(settings[key]))
            key = "low_battery_threshold"
            if key in settings and not self._pending.get(key) \
                    and not self._spin_source:
                self._threshold.set_value(float(settings[key]))
        finally:
            self._updating = False

    # -- edits ------------------------------------------------------------

    def _on_switch_changed(self, row: Adw.SwitchRow, _pspec: object,
                           key: str) -> None:
        if self._updating:
            return
        self._push(key, row.get_active())

    def _on_spin_changed(self, _row: Adw.SpinRow, _pspec: object) -> None:
        if self._updating:
            return
        if self._spin_source:
            GLib.source_remove(self._spin_source)
        self._spin_source = GLib.timeout_add(
            _SPIN_DEBOUNCE_MS, self._flush_spin)

    def _flush_spin(self) -> bool:
        self._spin_source = 0
        self._push("low_battery_threshold", int(self._threshold.get_value()))
        return GLib.SOURCE_REMOVE

    def _push(self, key: str, value: bool | int) -> None:
        # Per-key counter (not a set): with two overlapping pushes of the
        # same key, the first response must not overwrite the row while the
        # second is still in flight.
        self._pending[key] = self._pending.get(key, 0) + 1

        def done(result: object, error: dict | None) -> None:
            self._pending[key] = max(0, self._pending.get(key, 1) - 1)
            if error is not None:
                self.add_toast(Adw.Toast(title=error.get(
                    "message", "Could not save setting")))
                self.refresh()
            elif isinstance(result, dict):
                self._apply(result)

        self._client.call("set_settings", {key: value}, done)
