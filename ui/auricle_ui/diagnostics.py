"""Diagnostics view: daemon health checks as a boxed list."""

from __future__ import annotations

import logging
from typing import TYPE_CHECKING

import gi

gi.require_version("Gtk", "4.0")
gi.require_version("Adw", "1")

from gi.repository import Adw, Gdk, GLib, Gtk

from .client import AuricleClient

if TYPE_CHECKING:
    from .window import AuricleWindow

log = logging.getLogger(__name__)

_STATUS_ICONS = {
    "ok": ("emblem-ok-symbolic", "success"),
    "warn": ("dialog-warning-symbolic", "warning"),
    "fail": ("process-stop-symbolic", "error"),
}


class DiagnosticsPage(Adw.NavigationPage):
    """Navigation page listing the daemon's diagnostic checks."""

    def __init__(self, client: AuricleClient, window: "AuricleWindow") -> None:
        super().__init__(title="Diagnostics", tag="diagnostics")
        self._client = client
        self._window = window
        self._checks: list[dict] = []
        self._loading = False

        header = Adw.HeaderBar()
        self._refresh_button = Gtk.Button(
            icon_name="view-refresh-symbolic", tooltip_text="Refresh")
        self._refresh_button.connect("clicked", self._on_refresh)
        header.pack_start(self._refresh_button)
        self._copy_button = Gtk.Button(
            icon_name="edit-copy-symbolic", tooltip_text="Copy Report")
        self._copy_button.connect("clicked", self._on_copy)
        header.pack_end(self._copy_button)

        self._listbox = Gtk.ListBox(selection_mode=Gtk.SelectionMode.NONE,
                                    valign=Gtk.Align.START)
        self._listbox.add_css_class("boxed-list")
        clamp = Adw.Clamp(child=self._listbox, maximum_size=520,
                          margin_top=18, margin_bottom=24,
                          margin_start=16, margin_end=16)
        scrolled = Gtk.ScrolledWindow(
            child=clamp, hscrollbar_policy=Gtk.PolicyType.NEVER)

        toolbar_view = Adw.ToolbarView(content=scrolled)
        toolbar_view.add_top_bar(header)
        self.set_child(toolbar_view)

        self.refresh()

    def refresh(self) -> None:
        """Re-run the daemon's diagnostic checks (no-op while one runs)."""
        if self._loading:
            return
        self._loading = True
        self._refresh_button.set_sensitive(False)
        self._client.call("get_diagnostics", None, self._on_checks)

    def _on_refresh(self, _button: Gtk.Button) -> None:
        self.refresh()

    def _on_checks(self, result: object, error: dict | None) -> None:
        self._loading = False
        self._refresh_button.set_sensitive(True)
        if error is not None:
            self._window.show_toast(
                error.get("message", "Could not run diagnostics"))
            return
        checks = result.get("checks", []) if isinstance(result, dict) else []
        self._checks = checks
        self._listbox.remove_all()
        for check in checks:
            self._listbox.append(self._make_row(check))

    def _make_row(self, check: dict) -> Adw.ActionRow:
        row = Adw.ActionRow(title=check.get("title", check.get("id", "Check")),
                            subtitle=check.get("detail", ""))
        icon_name, css = _STATUS_ICONS.get(check.get("status", "warn"),
                                           _STATUS_ICONS["warn"])
        icon = Gtk.Image.new_from_icon_name(icon_name)
        icon.add_css_class(css)
        row.add_prefix(icon)
        return row

    def _on_copy(self, _button: Gtk.Button) -> None:
        lines = [f"Auricle diagnostics report — "
                 f"{GLib.DateTime.new_now_local().format('%Y-%m-%d %H:%M')}"]
        for check in self._checks:
            status = check.get("status", "?").upper()
            lines.append(f"[{status:4}] {check.get('title', '?')}: "
                         f"{check.get('detail', '')}")
        text = "\n".join(lines) + "\n"
        provider = Gdk.ContentProvider.new_for_bytes(
            "text/plain;charset=utf-8", GLib.Bytes.new(text.encode()))
        display = self.get_display()
        if display is not None and display.get_clipboard().set_content(provider):
            self._window.show_toast("Report copied to clipboard")
        else:
            self._window.show_toast("Could not copy report")
